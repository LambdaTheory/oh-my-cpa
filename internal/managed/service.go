package managed

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

// Service owns the managed-hosting state machine and the background pass. Every
// state mutation - a console action and a loop pass alike - runs under one mutex,
// so a pause that returned cannot be followed by a write that started before it.
type Service struct {
	store         Store
	writer        Writer
	notifier      lending.Notifier
	audit         AuditFunc
	advice        AdviceFunc
	now           func() time.Time
	location      func() *time.Location
	enabled       func(bool) bool
	enabledSource func(bool) string
	loopAllowed   bool
	options       Options
	logger        *slog.Logger

	mu sync.Mutex
	// dailyLimitNoticeDay remembers the last calendar day a provider's daily cap
	// was announced. A resume clears the pause, not the day: the same provider
	// hitting the cap again today must not send a second notification. The map is
	// process-local; after a restart the paused row still suppresses repeats until
	// the next resume, which is the only window this guard covers.
	dailyLimitNoticeDay map[string]string
	// writeFailureRetry marks a provider that already lost one write since the last
	// success. The second consecutive failure pauses it. The map is process-local:
	// after a restart the provider simply gets one more attempt, which is the
	// conservative side of "retry once, then stop".
	writeFailureRetry map[string]bool
}

// New builds the service from its dependencies. The application wires the write
// engine; a missing writer keeps reads and control actions working, but joins
// answer "engine unavailable", which is what a handler test without one sees.
func New(deps Deps) *Service {
	options := deps.Options.normalized()
	service := &Service{
		store:         deps.Store,
		writer:        deps.Writer,
		notifier:      deps.Notifier,
		audit:         deps.Audit,
		advice:        deps.Advice,
		now:           deps.Now,
		location:      deps.Location,
		enabled:       deps.Enabled,
		enabledSource: deps.EnabledSource,
		loopAllowed:   deps.LoopAllowed,
		options:       options,
		logger:        deps.Logger,
	}
	if service.now == nil {
		service.now = time.Now
	}
	if service.location == nil {
		service.location = func() *time.Location { return time.UTC }
	}
	if service.enabled == nil {
		service.enabled = func(webEnabled bool) bool { return webEnabled }
	}
	if service.enabledSource == nil {
		service.enabledSource = func(bool) string { return "web" }
	}
	if service.notifier == nil {
		service.notifier = lending.NopNotifier{}
	}
	if service.logger == nil {
		service.logger = slog.Default()
	}
	return service
}

// Configured reports whether the service has a store. A handler without one answers
// an empty managed state rather than failing.
func (s *Service) Configured() bool { return s != nil && s.store != nil }

// Writable reports whether the loop can read advice and write through the engine.
// A handler without a writer still serves reads and control actions and answers
// "engine unavailable" to a join, which is the same test.
func (s *Service) Writable() bool {
	return s != nil && s.writer != nil && s.advice != nil
}

// Options returns the effective options, for the wiring and tests.
func (s *Service) Options() Options { return s.options }

// SetNotifier attaches the delivery side after construction: the bot is built
// after this service, whose events it receives. It must run before the loop
// starts, because notify reads the field without the service lock.
func (s *Service) SetNotifier(notifier lending.Notifier) {
	if s == nil {
		return
	}
	if notifier == nil {
		notifier = lending.NopNotifier{}
	}
	s.notifier = notifier
}

func (s *Service) loggerOrDefault() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
}

func (s *Service) nowTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Service) effective(webEnabled bool) bool {
	if s == nil || s.enabled == nil {
		return false
	}
	return s.enabled(webEnabled)
}

func (s *Service) source(webEnabled bool) string {
	if s == nil || s.enabledSource == nil {
		return "web"
	}
	return s.enabledSource(webEnabled)
}

func (s *Service) dayKey(at time.Time) string {
	location := time.UTC
	if s.location != nil {
		if resolved := s.location(); resolved != nil {
			location = resolved
		}
	}
	return at.In(location).Format("2006-01-02")
}

func (s *Service) recordAudit(ctx context.Context, action, result, targetID string, details map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	s.audit(ctx, action, result, targetID, details)
}

// notify hands one event to the configured notifier. The call happens after the
// engine returned, so it is outside the CPA write window; the notifier is required
// to enqueue and return rather than send inline.
func (s *Service) notify(ctx context.Context, event lending.NotifyEvent) {
	if s == nil || s.notifier == nil {
		return
	}
	if err := s.notifier.Notify(ctx, event); err != nil {
		s.loggerOrDefault().Warn("managed lending notification failed", "kind", event.Kind, "provider", event.Provider, "error", err)
	}
}

func (s *Service) level(settings Settings) lending.NotifyLevel {
	switch settings.NotificationLevel {
	case string(lending.NotifyLevelPauseFailure):
		return lending.NotifyLevelPauseFailure
	default:
		return lending.NotifyLevelAll
	}
}

// NotifyLevel is the receiver's filter setting. S11 injects this read rather than
// reaching into the settings table itself.
func (s *Service) NotifyLevel(ctx context.Context) (lending.NotifyLevel, error) {
	view, err := s.Settings(ctx)
	if err != nil {
		return lending.NotifyLevelAll, err
	}
	return lending.NotifyLevel(view.NotificationLevel), nil
}

// ManagedState is the lending engine's view of one provider. Revert refuses a
// provider whose loop is running or idle, because a revert would race the next pass.
func (s *Service) ManagedState(ctx context.Context, provider string) (lending.ManagedState, error) {
	status, err := s.Status(ctx, provider)
	if err != nil {
		return lending.ManagedNotManaged, err
	}
	switch status.State {
	case StateRunning:
		return lending.ManagedRunning, nil
	case StateIdle:
		return lending.ManagedIdle, nil
	case StatePaused:
		return lending.ManagedPaused, nil
	case StateFailed:
		return lending.ManagedFailed, nil
	default:
		return lending.ManagedNotManaged, nil
	}
}

// Settings reads the stored switches and resolves the deployment-side override.
func (s *Service) Settings(ctx context.Context) (SettingsView, error) {
	if !s.Configured() {
		return SettingsView{NotificationLevel: string(lending.NotifyLevelAll), EnabledSource: "web"}, nil
	}
	settings, err := s.store.GetManagedSettings(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	return s.view(settings), nil
}

func (s *Service) view(settings Settings) SettingsView {
	return SettingsView{
		Enabled:           s.effective(settings.WebEnabled),
		EnabledSource:     s.source(settings.WebEnabled),
		WebEnabled:        settings.WebEnabled,
		NotificationLevel: string(s.level(settings)),
	}
}

// WriteEnabled reports whether this feature may write at all. The write engine and
// the background loop both gate on it; it is the one definition of the master switch.
func (s *Service) WriteEnabled(ctx context.Context) (bool, string, error) {
	view, err := s.Settings(ctx)
	if err != nil {
		return false, "", err
	}
	return view.Enabled, view.EnabledSource, nil
}

// UpdateSettings writes the web switch and the notification level. A deployment-side
// force-off is out of band and refuses the write; a force-on leaves the stored web
// choice inert but accepted.
func (s *Service) UpdateSettings(ctx context.Context, update SettingsUpdate) (SettingsView, error) {
	if !s.Configured() {
		return SettingsView{}, fmt.Errorf("managed lending is not configured")
	}
	if s.source(false) == "env_force_off" {
		return SettingsView{}, ErrEnvForced
	}
	level := ""
	if update.NotificationLevel != nil {
		level = strings.TrimSpace(*update.NotificationLevel)
		if level != string(lending.NotifyLevelAll) && level != string(lending.NotifyLevelPauseFailure) {
			return SettingsView{}, ErrInvalidSettings
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	settings, err := s.store.GetManagedSettings(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	if update.Enabled != nil {
		settings.WebEnabled = *update.Enabled
	}
	if update.NotificationLevel != nil {
		settings.NotificationLevel = level
	}
	nowMS := s.nowTime().UnixMilli()
	settings.UpdatedAtMS = nowMS
	if err := s.store.SaveManagedSettings(ctx, settings); err != nil {
		return SettingsView{}, err
	}
	if !s.effective(settings.WebEnabled) {
		if err := s.pauseAllLocked(ctx, ReasonMasterSwitchOff, "The master switch is off", ReasonValues{}, lending.SourceManual, nil, nowMS); err != nil {
			return SettingsView{}, err
		}
	}
	s.recordAudit(ctx, "lending.managed.settings", "success", "settings", map[string]any{
		"web_enabled":        settings.WebEnabled,
		"notification_level": string(s.level(settings)),
		"source":             s.source(settings.WebEnabled),
	})
	return s.view(settings), nil
}

// States lists every managed provider, oldest changes first by provider name.
func (s *Service) States(ctx context.Context) ([]ProviderStatus, error) {
	if !s.Configured() {
		return []ProviderStatus{}, nil
	}
	states, err := s.store.ListManagedProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ProviderStatus, 0, len(states))
	for _, state := range states {
		out = append(out, projectStatus(state))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Provider < out[j].Provider })
	return out, nil
}

// StatusByProvider is the overview's map view of the same read.
func (s *Service) StatusByProvider(ctx context.Context) (map[string]ProviderStatus, error) {
	states, err := s.States(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ProviderStatus, len(states))
	for _, state := range states {
		out[state.Provider] = state
	}
	return out, nil
}

// Status reads one provider; not managed answers not_managed rather than an error.
func (s *Service) Status(ctx context.Context, provider string) (ProviderStatus, error) {
	if !s.Configured() {
		return ProviderStatus{Provider: normalizeProvider(provider), State: StateNotManaged}, nil
	}
	state, found, err := s.store.GetManagedProvider(ctx, normalizeProvider(provider))
	if err != nil {
		return ProviderStatus{}, err
	}
	if !found {
		return ProviderStatus{Provider: normalizeProvider(provider), State: StateNotManaged}, nil
	}
	return projectStatus(state), nil
}

func projectStatus(state ProviderState) ProviderStatus {
	display := state.State
	if display == stateExecuting {
		display = StateRunning
	}
	return ProviderStatus{
		Provider:          state.Provider,
		State:             display,
		ReasonCode:        state.ReasonCode,
		Reason:            state.Reason,
		ReasonValues:      state.ReasonValues,
		SinceMS:           state.SinceMS,
		LastAdjustment:    state.LastAdjustment,
		NextEarliestMS:    state.NextEarliestMS,
		DailyLimitReached: state.DailyLimitReached,
	}
}

// Pause stops one provider. The numbers already written are left alone.
func (s *Service) Pause(ctx context.Context, provider string) (ProviderStatus, error) {
	if !s.Configured() {
		return ProviderStatus{}, ErrNotManaged
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state, found, err := s.store.GetManagedProvider(ctx, normalizeProvider(provider))
	if err != nil {
		return ProviderStatus{}, err
	}
	if !found {
		return ProviderStatus{}, ErrNotManaged
	}
	nowMS := s.nowTime().UnixMilli()
	if err := s.pauseLocked(ctx, &state, ReasonOperatorPaused, "Paused by the operator", ReasonValues{}, lending.SourceManual, nil, nowMS); err != nil {
		return ProviderStatus{}, err
	}
	s.recordAudit(ctx, "lending.managed.pause", "success", state.Provider, map[string]any{
		"source":      string(lending.SourceManual),
		"reason_code": ReasonOperatorPaused,
	})
	return projectStatus(state), nil
}

// Resume clears a pause and makes the next pass adopt the current numbers as the
// baseline, so a manual edit that caused the pause is not immediately re-detected.
func (s *Service) Resume(ctx context.Context, provider string) (ProviderStatus, error) {
	if !s.Configured() {
		return ProviderStatus{}, ErrNotManaged
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized := normalizeProvider(provider)
	state, found, err := s.store.GetManagedProvider(ctx, normalized)
	if err != nil {
		return ProviderStatus{}, err
	}
	if !found {
		return ProviderStatus{}, ErrNotManaged
	}
	settings, err := s.store.GetManagedSettings(ctx)
	if err != nil {
		return ProviderStatus{}, err
	}
	if !s.effective(settings.WebEnabled) {
		return ProviderStatus{}, ErrDisabled
	}
	nowMS := s.nowTime().UnixMilli()
	// S1: waiting for a reading is hosting. Resume hands the provider back to the
	// loop, which adopts the current numbers on its next pass.
	state.State = StateRunning
	state.ReasonCode = ReasonAwaitingNextReading
	state.Reason = "Waiting for the next reading"
	state.ReasonValues = ReasonValues{}
	state.SinceMS = nowMS
	state.NextEarliestMS = nil
	state.DailyLimitReached = false
	state.Rebaseline = true
	state.UpdatedAtMS = nowMS
	if err := s.store.SaveManagedProvider(ctx, state); err != nil {
		return ProviderStatus{}, err
	}
	if err := s.store.DeleteManagedProposals(ctx, normalized); err != nil {
		return ProviderStatus{}, err
	}
	s.recordAudit(ctx, "lending.managed.resume", "success", normalized, map[string]any{
		"source":      string(lending.SourceManual),
		"reason_code": ReasonAwaitingNextReading,
		"rebaseline":  true,
	})
	return projectStatus(state), nil
}

// Exit removes the provider from management. It writes nothing and leaves both the
// written numbers and the write engine's revertable batch untouched.
func (s *Service) Exit(ctx context.Context, provider string) (ProviderStatus, error) {
	if !s.Configured() {
		return ProviderStatus{Provider: normalizeProvider(provider), State: StateNotManaged}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized := normalizeProvider(provider)
	state, found, err := s.store.GetManagedProvider(ctx, normalized)
	if err != nil {
		return ProviderStatus{}, err
	}
	if !found {
		return ProviderStatus{Provider: normalized, State: StateNotManaged}, nil
	}
	if err := s.store.RemoveManagedProvider(ctx, normalized); err != nil {
		return ProviderStatus{}, err
	}
	s.recordAudit(ctx, "lending.managed.exit", "success", normalized, map[string]any{
		"source":      string(lending.SourceManual),
		"last_state":  state.State,
		"reason_code": state.ReasonCode,
	})
	return ProviderStatus{Provider: normalized, State: StateNotManaged}, nil
}

// PauseAll is the page header's emergency stop: every managed provider becomes
// paused with one reason, and nothing is written.
func (s *Service) PauseAll(ctx context.Context) ([]ProviderStatus, error) {
	if !s.Configured() {
		return []ProviderStatus{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMS := s.nowTime().UnixMilli()
	states, err := s.store.ListManagedProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ProviderStatus, 0, len(states))
	for i := range states {
		state := &states[i]
		// Q-5: the emergency stop only stops hosting and waiting. A paused or
		// failed provider keeps its own reason - the error state's retry and
		// revert pointers are more useful to the operator than "paused all".
		if !isManagedActive(state.State) {
			out = append(out, projectStatus(*state))
			continue
		}
		if err := s.pauseLocked(ctx, state, ReasonOperatorPauseAll, "All managed providers were paused", ReasonValues{}, lending.SourceManual, nil, nowMS); err != nil {
			return nil, err
		}
		s.recordAudit(ctx, "lending.managed.pause_all", "success", state.Provider, map[string]any{
			"source":      string(lending.SourceManual),
			"reason_code": ReasonOperatorPauseAll,
		})
		out = append(out, projectStatus(*state))
	}
	return out, nil
}

// isManagedActive reports the states a control action may still move: hosting
// (running, or its in-flight form) and waiting with usable advice (idle).
func isManagedActive(state string) bool {
	return state == StateRunning || state == StateIdle || state == stateExecuting
}

func (s *Service) pauseAllLocked(ctx context.Context, code, reason string, values ReasonValues, source lending.Source, poolLabels []string, nowMS int64) error {
	states, err := s.store.ListManagedProviders(ctx)
	if err != nil {
		return err
	}
	for i := range states {
		// S3: turning the switch off stops hosting and waiting, exactly like the
		// page's emergency stop. A paused or failed provider keeps its own state and
		// reason: the error's retry and revert pointers are more useful than
		// "the master switch is off".
		if !isManagedActive(states[i].State) {
			continue
		}
		if err := s.pauseLocked(ctx, &states[i], code, reason, values, source, poolLabels, nowMS); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) pauseLocked(ctx context.Context, state *ProviderState, code, reason string, values ReasonValues, source lending.Source, poolLabels []string, nowMS int64) error {
	isNewTransition := state.State != StatePaused || state.ReasonCode != code
	if isNewTransition {
		state.SinceMS = nowMS
	}
	state.State = StatePaused
	state.ReasonCode = code
	state.Reason = reason
	state.ReasonValues = values
	state.NextEarliestMS = nil
	state.Rebaseline = false
	state.UpdatedAtMS = nowMS
	s.clearWriteFailureRetry(state.Provider)
	if err := s.store.SaveManagedProvider(ctx, *state); err != nil {
		return err
	}
	if err := s.store.DeleteManagedProposals(ctx, state.Provider); err != nil {
		return err
	}
	// R4: an automatic pause is the only record that hosting stopped on its own.
	// Manual actions write their own row under a distinct action name.
	if isNewTransition && source == lending.SourceAuto {
		details := map[string]any{"source": string(source), "reason_code": code}
		if values.ErrorCode != "" {
			details["error_code"] = values.ErrorCode
		}
		s.recordAudit(ctx, "lending.managed.pause", "success", state.Provider, details)
	}
	notify := isNewTransition
	if notify && code == ReasonDailyLimit {
		// Q-8: resuming clears the pause but not today's count, so the same cap
		// must not be announced twice in one calendar day.
		notify = s.claimDailyLimitNotice(state.Provider, s.dayKey(time.UnixMilli(nowMS)))
	}
	if notify {
		s.notify(ctx, lending.NotifyEvent{
			ID:           notificationID(lending.NotifyPaused, state.Provider, nowMS),
			Kind:         lending.NotifyPaused,
			Provider:     state.Provider,
			PoolLabels:   poolLabels,
			OccurredAtMS: nowMS,
			Source:       source,
			ReasonCode:   code,
			Cards:        pauseEventCards(code, values),
			DailyCount:   values.DailyCount,
			DailyLimit:   values.DailyLimit,
		})
	}
	return nil
}

// failInterruptedPass fails a provider whose write was in flight when a pass
// panicked. The batch outcome is unknown, so hosting stops and says so instead of
// writing on top of an unreconciled batch. The panic's deferred unlock has already
// released the service lock.
func (s *Service) failInterruptedPass(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	states, err := s.store.ListManagedProviders(ctx)
	if err != nil {
		return err
	}
	nowMS := s.nowTime().UnixMilli()
	for i := range states {
		if states[i].State != stateExecuting {
			continue
		}
		values := ReasonValues{ErrorCode: ErrorCodeInternalError}
		if err := s.failLocked(ctx, &states[i], "The managed pass stopped unexpectedly", values, nil, "", 0, nowMS); err != nil {
			return err
		}
	}
	return nil
}

// claimWriteFailureRetry returns true the first time a provider's write could not
// be delivered. The caller holds s.mu.
func (s *Service) claimWriteFailureRetry(provider string) bool {
	if s.writeFailureRetry == nil {
		s.writeFailureRetry = make(map[string]bool)
	}
	if s.writeFailureRetry[provider] {
		return false
	}
	s.writeFailureRetry[provider] = true
	return true
}

// clearWriteFailureRetry forgets the pending retry once a write succeeded or the
// provider stopped hosting.
func (s *Service) clearWriteFailureRetry(provider string) {
	delete(s.writeFailureRetry, provider)
}

// claimDailyLimitNotice returns true the first time a provider is announced for
// the cap on that day. The caller holds s.mu.
func (s *Service) claimDailyLimitNotice(provider, day string) bool {
	if s.dailyLimitNoticeDay == nil {
		s.dailyLimitNoticeDay = make(map[string]string)
	}
	if s.dailyLimitNoticeDay[provider] == day {
		return false
	}
	s.dailyLimitNoticeDay[provider] = day
	return true
}

func (s *Service) failLocked(ctx context.Context, state *ProviderState, reason string, values ReasonValues, poolLabels []string, batchID string, retried int, nowMS int64) error {
	isNewTransition := state.State != StateFailed
	if isNewTransition {
		state.SinceMS = nowMS
	}
	state.State = StateFailed
	state.ReasonCode = ReasonWriteFailed
	state.Reason = reason
	state.ReasonValues = values
	state.NextEarliestMS = nil
	state.Rebaseline = false
	state.UpdatedAtMS = nowMS
	if err := s.store.SaveManagedProvider(ctx, *state); err != nil {
		return err
	}
	if err := s.store.DeleteManagedProposals(ctx, state.Provider); err != nil {
		return err
	}
	s.recordAudit(ctx, "lending.managed.failed", "failure", state.Provider, map[string]any{"reason_code": ReasonWriteFailed, "error_code": values.ErrorCode})
	if isNewTransition {
		s.notify(ctx, lending.NotifyEvent{
			ID:           notificationID(lending.NotifyFailed, state.Provider, nowMS),
			Kind:         lending.NotifyFailed,
			Provider:     state.Provider,
			PoolLabels:   poolLabels,
			OccurredAtMS: nowMS,
			Source:       lending.SourceAuto,
			ReasonCode:   ReasonWriteFailed,
			Cards:        failedEventCards(values),
			ErrorCode:    values.ErrorCode,
			Retried:      retried,
			BatchID:      batchID,
		})
	}
	return nil
}

// pauseEventCards follows the notifier contract: only a manual priority change
// carries a card, and its old value is what OMC last set, not the current number.
func pauseEventCards(code string, values ReasonValues) []lending.NotifyCard {
	if code != ReasonManualChange || values.CardName == "" {
		return nil
	}
	return []lending.NotifyCard{{
		Name:        values.CardName,
		OldPriority: values.LastSetPriority,
		NewPriority: values.CurrentPriority,
	}}
}

func failedEventCards(values ReasonValues) []lending.NotifyCard {
	if values.CardName == "" {
		return nil
	}
	return []lending.NotifyCard{{
		Name:        values.CardName,
		OldPriority: values.CurrentPriority,
		NewPriority: values.TargetPriority,
	}}
}

func notificationID(kind lending.NotifyKind, provider string, atMS int64) string {
	return fmt.Sprintf("%s:%s:%d", kind, provider, atMS)
}

func normalizeProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

func poolsForProvider(result quota.LendingResult, provider string) []quota.LendingPool {
	normalized := normalizeProvider(provider)
	pools := make([]quota.LendingPool, 0, len(result.Pools))
	for _, pool := range result.Pools {
		if normalizeProvider(pool.Provider) == normalized {
			pools = append(pools, pool)
		}
	}
	return pools
}

// ProviderEligibility is the one backend verdict behind AC-39: a provider can be
// managed when it has at least one lending pool, unless every card in every pool is
// held only because it has no long-window reading (which a refresh cannot fix).
func ProviderEligibility(result quota.LendingResult, provider string) (bool, string) {
	pools := poolsForProvider(result, provider)
	if len(pools) == 0 {
		return false, "no_pool"
	}
	hasCard := false
	allNoLongWindow := true
	for _, pool := range pools {
		for _, card := range pool.Cards {
			hasCard = true
			if card.Role == quota.LendingRoleSuggested {
				return true, ""
			}
			hasLongWindowReason := false
			for _, code := range card.ReasonCodes {
				if code == quota.LendingReasonNoLongWindow {
					hasLongWindowReason = true
				} else {
					allNoLongWindow = false
				}
			}
			if !hasLongWindowReason {
				allNoLongWindow = false
			}
		}
	}
	if !hasCard || allNoLongWindow {
		return false, quota.LendingReasonNoLongWindow
	}
	return true, ""
}
