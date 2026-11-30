package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

// Managed quota-lending API. The routes sit behind the console session and the
// same-origin guard; they add no identity of their own. The DTOs below are the
// hand-written allowlist for the domain projection, so a field added to the state
// machine cannot reach the wire by being added to its struct.

const managedLendingRequestLimit = 64 << 10

type managedReasonValuesDTO struct {
	CardName        string `json:"card_name,omitempty"`
	AuthIndex       string `json:"auth_index,omitempty"`
	CurrentPriority *int   `json:"current_priority,omitempty"`
	LastSetPriority *int   `json:"last_set_priority,omitempty"`
	TargetPriority  *int   `json:"target_priority,omitempty"`
	DailyCount      int    `json:"daily_count,omitempty"`
	DailyLimit      int    `json:"daily_limit,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`
}

type managedAdjustmentCardDTO struct {
	AuthIndex   string `json:"auth_index"`
	Name        string `json:"name"`
	OldPriority *int   `json:"old_priority"`
	NewPriority int    `json:"new_priority"`
}

type managedAdjustmentDTO struct {
	OccurredAtMS int64                      `json:"occurred_at_ms"`
	BatchID      string                     `json:"batch_id"`
	Source       string                     `json:"source"`
	Reason       string                     `json:"reason"`
	Cards        []managedAdjustmentCardDTO `json:"cards"`
}

type managedStatusDTO struct {
	Provider          string                 `json:"provider"`
	State             string                 `json:"state"`
	ReasonCode        string                 `json:"reason_code"`
	Reason            string                 `json:"reason"`
	ReasonValues      managedReasonValuesDTO `json:"reason_values"`
	SinceMS           int64                  `json:"since_ms"`
	LastAdjustment    *managedAdjustmentDTO  `json:"last_adjustment"`
	NextEarliestMS    *int64                 `json:"next_earliest_ms"`
	DailyLimitReached bool                   `json:"daily_limit_reached"`
}

type managedProvidersResponse struct {
	Providers []managedStatusDTO `json:"providers"`
}

type managedWriteCountsDTO struct {
	Requested    int `json:"requested"`
	Applied      int `json:"applied"`
	Failed       int `json:"failed"`
	Skipped      int `json:"skipped"`
	NotAttempted int `json:"not_attempted"`
}

type managedApplyCardDTO struct {
	AuthIndex      string `json:"auth_index"`
	Name           string `json:"name"`
	DisplayName    string `json:"display_name,omitempty"`
	Status         string `json:"status"`
	OldPriority    *int   `json:"old_priority"`
	TargetPriority int    `json:"target_priority"`
	NewPriority    *int   `json:"new_priority"`
	ErrorCode      string `json:"error_code,omitempty"`
	Message        string `json:"message,omitempty"`
}

// managedApplyDTO is one pool batch. A provider with more than one plan returns one
// entry per pool, so the response is always a list even when it carries a single row.
type managedApplyDTO struct {
	PoolID     string                `json:"pool_id"`
	Provider   string                `json:"provider"`
	Source     string                `json:"source"`
	BatchID    string                `json:"batch_id"`
	Result     string                `json:"result"`
	ReasonCode string                `json:"reason_code,omitempty"`
	Counts     managedWriteCountsDTO `json:"counts"`
	Cards      []managedApplyCardDTO `json:"cards"`
	Revert     *lendingRevertInfoDTO `json:"revert,omitempty"`
}

type managedJoinResponse struct {
	Managed managedStatusDTO  `json:"managed"`
	Applies []managedApplyDTO `json:"applies"`
}

type lendingSettingsDTO struct {
	Enabled           bool   `json:"enabled"`
	EnabledSource     string `json:"enabled_source"`
	WebEnabled        bool   `json:"web_enabled"`
	NotificationLevel string `json:"notification_level"`
}

type managedJoinRequest struct {
	Cards []managedJoinCardDTO `json:"cards"`
}

type managedJoinCardDTO struct {
	PoolID          string `json:"pool_id"`
	AuthIndex       string `json:"auth_index"`
	Name            string `json:"name"`
	CurrentPriority *int   `json:"current_priority"`
	TargetPriority  int    `json:"target_priority"`
}

func (h *Handler) getManagedLending(writer http.ResponseWriter, request *http.Request) {
	states, err := h.managed.States(request.Context())
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	providers := make([]managedStatusDTO, 0, len(states))
	for _, state := range states {
		providers = append(providers, projectManagedStatus(state))
	}
	writeJSON(writer, http.StatusOK, managedProvidersResponse{Providers: providers})
}

func (h *Handler) postManagedLendingJoin(writer http.ResponseWriter, request *http.Request) {
	h.extendLendingWriteDeadline(writer)
	var payload managedJoinRequest
	if err := decodeManagedLendingJSON(writer, request, &payload); err != nil {
		return
	}
	if len(payload.Cards) > 100 {
		writeLendingError(writer, http.StatusBadRequest, "invalid_request", "at most 100 cards may be configured at once")
		return
	}
	seen := make(map[string]bool, len(payload.Cards))
	cards := make([]managed.JoinCard, 0, len(payload.Cards))
	for _, card := range payload.Cards {
		authIndex := strings.TrimSpace(card.AuthIndex)
		if authIndex == "" {
			writeLendingError(writer, http.StatusBadRequest, "invalid_request", "auth_index is required")
			return
		}
		if seen[authIndex] {
			writeLendingError(writer, http.StatusBadRequest, "invalid_request", "duplicate auth_index")
			return
		}
		seen[authIndex] = true
		cards = append(cards, managed.JoinCard{
			PoolID:          strings.TrimSpace(card.PoolID),
			AuthIndex:       authIndex,
			Name:            strings.TrimSpace(card.Name),
			CurrentPriority: card.CurrentPriority,
			TargetPriority:  card.TargetPriority,
		})
	}
	result, err := h.managed.Join(request.Context(), chi.URLParam(request, "provider"), managed.JoinRequest{
		Cards: cards,
	})
	if err != nil {
		writeManagedLendingError(writer, err)
		return
	}
	applies := make([]managedApplyDTO, 0, len(result.Applies))
	for _, apply := range result.Applies {
		applies = append(applies, projectManagedApply(apply))
	}
	writeJSON(writer, http.StatusOK, managedJoinResponse{
		Managed: projectManagedStatus(result.Managed),
		Applies: applies,
	})
}

func (h *Handler) deleteManagedLendingProvider(writer http.ResponseWriter, request *http.Request) {
	status, err := h.managed.Exit(request.Context(), chi.URLParam(request, "provider"))
	if err != nil {
		writeManagedLendingError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"managed": projectManagedStatus(status)})
}

func (h *Handler) postManagedLendingPause(writer http.ResponseWriter, request *http.Request) {
	status, err := h.managed.Pause(request.Context(), chi.URLParam(request, "provider"))
	if err != nil {
		writeManagedLendingError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"managed": projectManagedStatus(status)})
}

func (h *Handler) postManagedLendingResume(writer http.ResponseWriter, request *http.Request) {
	status, err := h.managed.Resume(request.Context(), chi.URLParam(request, "provider"))
	if err != nil {
		writeManagedLendingError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"managed": projectManagedStatus(status)})
}

func (h *Handler) postManagedLendingPauseAll(writer http.ResponseWriter, request *http.Request) {
	states, err := h.managed.PauseAll(request.Context())
	if err != nil {
		writeManagedLendingError(writer, err)
		return
	}
	providers := make([]managedStatusDTO, 0, len(states))
	for _, state := range states {
		providers = append(providers, projectManagedStatus(state))
	}
	writeJSON(writer, http.StatusOK, managedProvidersResponse{Providers: providers})
}

func (h *Handler) getLendingSettings(writer http.ResponseWriter, request *http.Request) {
	view, err := h.managed.Settings(request.Context())
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, projectLendingSettings(view))
}

func (h *Handler) putLendingSettings(writer http.ResponseWriter, request *http.Request) {
	var payload struct {
		Enabled           *bool   `json:"enabled"`
		NotificationLevel *string `json:"notification_level"`
	}
	if err := decodeManagedLendingJSON(writer, request, &payload); err != nil {
		return
	}
	if payload.Enabled == nil && payload.NotificationLevel == nil {
		writeLendingError(writer, http.StatusBadRequest, "invalid_request", "enabled or notification_level is required")
		return
	}
	view, err := h.managed.UpdateSettings(request.Context(), managed.SettingsUpdate{
		Enabled:           payload.Enabled,
		NotificationLevel: payload.NotificationLevel,
	})
	if err != nil {
		writeManagedLendingError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, projectLendingSettings(view))
}

// lendingAdvice builds the same projection the lending page reads, from the same
// roster and the same pure computation. The managed loop calls it with no request,
// so page and loop cannot disagree about who should move where.
func (h *Handler) lendingAdvice(ctx context.Context) (quota.LendingResult, error) {
	client, err := h.capabilityClient(ctx)
	if err != nil {
		return quota.LendingResult{}, err
	}
	files, err := h.quotaRosterFiles(ctx, client)
	if err != nil {
		return quota.LendingResult{}, err
	}
	nowMS := h.now().UnixMilli()
	states, complete, err := h.quotaCardStates(ctx, files, nowMS)
	if err != nil {
		return quota.LendingResult{}, err
	}
	// F1: an incomplete read hides the lending page's data, so the loop and the
	// engine's re-check must not act on it either. A failed snapshot or cooldown
	// read is "no usable advice", never a normal roster.
	if !complete {
		return quota.LendingResult{}, errLendingAdviceIncomplete
	}
	// Only the fields the projection reads are built: the advice uses the normalized
	// card and its last refresh outcome, never the quota or model breakdowns.
	items := make([]QuotaItemDTO, 0, len(states))
	for _, state := range states {
		items = append(items, QuotaItemDTO{
			NormalizedQuota: h.buildQuotaCard(ctx, state, nowMS),
			LastRefresh:     projectQuotaRefreshAttempt(state.attempt),
		})
	}
	return quota.ProjectLendingAdvice(lendingCardInputs(items, files), nowMS), nil
}

// LendingAdvice exposes the shared projection to the application wiring, which
// hands it to the background managed loop.
func (h *Handler) LendingAdvice(ctx context.Context) (quota.LendingResult, error) {
	return h.lendingAdvice(ctx)
}

// ManagedAudit is the managed loop's audit sink. It has no HTTP request, so the
// row still records its action, target and values with an empty request identity.
func (h *Handler) ManagedAudit() managed.AuditFunc {
	return func(ctx context.Context, action, result, targetID string, details map[string]any) {
		h.recordAuditWithoutRequest(action, "quota_lending", targetID, result, details)
	}
}

func projectManagedStatus(status managed.ProviderStatus) managedStatusDTO {
	dto := managedStatusDTO{
		Provider:          status.Provider,
		State:             status.State,
		ReasonCode:        status.ReasonCode,
		Reason:            status.Reason,
		ReasonValues:      projectManagedReasonValues(status.ReasonValues),
		SinceMS:           status.SinceMS,
		NextEarliestMS:    status.NextEarliestMS,
		DailyLimitReached: status.DailyLimitReached,
	}
	if status.LastAdjustment != nil {
		dto.LastAdjustment = projectManagedAdjustment(*status.LastAdjustment)
	}
	return dto
}

func projectManagedReasonValues(values managed.ReasonValues) managedReasonValuesDTO {
	return managedReasonValuesDTO{
		CardName:        values.CardName,
		AuthIndex:       values.AuthIndex,
		CurrentPriority: values.CurrentPriority,
		LastSetPriority: values.LastSetPriority,
		TargetPriority:  values.TargetPriority,
		DailyCount:      values.DailyCount,
		DailyLimit:      values.DailyLimit,
		ErrorCode:       values.ErrorCode,
	}
}

func projectManagedAdjustment(adjustment managed.Adjustment) *managedAdjustmentDTO {
	cards := make([]managedAdjustmentCardDTO, 0, len(adjustment.Cards))
	for _, card := range adjustment.Cards {
		cards = append(cards, managedAdjustmentCardDTO{
			AuthIndex:   card.AuthIndex,
			Name:        card.Name,
			OldPriority: card.OldPriority,
			NewPriority: card.NewPriority,
		})
	}
	return &managedAdjustmentDTO{
		OccurredAtMS: adjustment.OccurredAtMS,
		BatchID:      adjustment.BatchID,
		Source:       string(adjustment.Source),
		Reason:       adjustment.Reason,
		Cards:        cards,
	}
}

func projectManagedApply(apply managed.PoolApply) managedApplyDTO {
	cards := make([]managedApplyCardDTO, 0, len(apply.Cards))
	for _, card := range apply.Cards {
		cards = append(cards, managedApplyCardDTO{
			AuthIndex:      card.AuthIndex,
			Name:           card.Name,
			DisplayName:    card.DisplayName,
			Status:         card.Status,
			OldPriority:    card.OldPriority,
			TargetPriority: card.TargetPriority,
			NewPriority:    card.NewPriority,
			ErrorCode:      card.ErrorCode,
			Message:        card.Message,
		})
	}
	return managedApplyDTO{
		PoolID:     apply.PoolID,
		Provider:   apply.Provider,
		Source:     string(apply.Source),
		BatchID:    apply.BatchID,
		Result:     apply.Result,
		ReasonCode: apply.ReasonCode,
		Counts: managedWriteCountsDTO{
			Requested:    apply.Counts.Requested,
			Applied:      apply.Counts.Applied,
			Failed:       apply.Counts.Failed,
			Skipped:      apply.Counts.Skipped,
			NotAttempted: apply.Counts.NotAttempted,
		},
		Cards:  cards,
		Revert: projectManagedRevert(apply.Revert),
	}
}

func projectManagedRevert(revert *managed.RevertInfo) *lendingRevertInfoDTO {
	if revert == nil {
		return nil
	}
	return &lendingRevertInfoDTO{
		Available:   revert.Available,
		BatchID:     revert.BatchID,
		ExpiresAtMS: revert.ExpiresAtMS,
	}
}

func projectLendingSettings(view managed.SettingsView) lendingSettingsDTO {
	return lendingSettingsDTO{
		Enabled:           view.Enabled,
		EnabledSource:     view.EnabledSource,
		WebEnabled:        view.WebEnabled,
		NotificationLevel: view.NotificationLevel,
	}
}

// writeLendingError maps the domain's stable errors onto the contract's shape.
func writeManagedLendingError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, managed.ErrDisabled):
		writeLendingError(writer, http.StatusConflict, "lending_disabled", "the lending master switch is off")
	case errors.Is(err, managed.ErrEnvForced):
		writeLendingError(writer, http.StatusConflict, "lending_env_forced", "the deployment forces this setting")
	case errors.Is(err, managed.ErrNotManaged):
		writeLendingError(writer, http.StatusConflict, "lending_not_managed", "the provider is not managed")
	case errors.Is(err, managed.ErrAlreadyManaged):
		writeLendingError(writer, http.StatusConflict, "lending_already_managed", "the provider is already managed")
	case errors.Is(err, managed.ErrProviderNotManageable):
		writeLendingError(writer, http.StatusBadRequest, "lending_provider_not_manageable", err.Error())
	case errors.Is(err, managed.ErrEngineUnavailable):
		writeLendingError(writer, http.StatusServiceUnavailable, "lending_engine_unavailable", "the write engine is not available")
	case errors.Is(err, managed.ErrAdviceUnavailable):
		writeLendingError(writer, http.StatusServiceUnavailable, "lending_advice_unavailable", "lending advice is not available")
	case errors.Is(err, managed.ErrInvalidSettings):
		writeLendingError(writer, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeInternalError(writer, err)
	}
}

func writeLendingError(writer http.ResponseWriter, status int, code, message string) {
	writeJSON(writer, status, map[string]string{"error": message, "code": code})
}

// decodeManagedLendingJSON is decodeManagementJSON with the contract's stable
// invalid_request code, so a rejected body is machine-distinguishable from any
// other 400 the console can produce.
func decodeManagedLendingJSON(writer http.ResponseWriter, request *http.Request, output any) error {
	request.Body = http.MaxBytesReader(writer, request.Body, managedLendingRequestLimit)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		writeLendingError(writer, http.StatusBadRequest, "invalid_request", "invalid request body")
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeLendingError(writer, http.StatusBadRequest, "invalid_request", "invalid request body")
		return errors.New("multiple JSON values")
	}
	return nil
}

// applyManagedOverview decorates the lending projection with the managed state and
// the AC-39 eligibility verdict. It is a read: no state is changed.
func (h *Handler) applyManagedOverview(ctx context.Context, dto *lendingOverviewDTO, result quota.LendingResult) {
	statuses := map[string]managed.ProviderStatus{}
	nowMS := h.now().UnixMilli()
	if h.managed != nil {
		if view, err := h.managed.Settings(ctx); err == nil {
			dto.WriteEnabled = view.Enabled
		}
		if states, err := h.managed.StatusByProvider(ctx); err == nil {
			statuses = states
		}
	}
	for index := range dto.Pools {
		pool := &dto.Pools[index]
		pool.ManagedState = managed.StateNotManaged
		if status, ok := statuses[pool.Provider]; ok {
			pool.ManagedState = status.State
			pool.ManagedReasonCode = status.ReasonCode
		}
		pool.ManagedEligible, pool.ManagedEligibilityReason = managed.ProviderEligibility(result, pool.Provider)
		h.applyPoolRevert(ctx, pool, nowMS)
	}
}

// applyManagedDetail is the detail route's version of the same decoration.
func (h *Handler) applyManagedDetail(ctx context.Context, dto *lendingDetailDTO, result quota.LendingResult) {
	statuses := map[string]managed.ProviderStatus{}
	nowMS := h.now().UnixMilli()
	if h.managed != nil {
		if view, err := h.managed.Settings(ctx); err == nil {
			dto.WriteEnabled = view.Enabled
		}
		if states, err := h.managed.StatusByProvider(ctx); err == nil {
			statuses = states
		}
	}
	if dto.Pool == nil {
		return
	}
	dto.Pool.ManagedState = managed.StateNotManaged
	if status, ok := statuses[dto.Pool.Provider]; ok {
		dto.Pool.ManagedState = status.State
		dto.Pool.ManagedReasonCode = status.ReasonCode
	}
	dto.Pool.ManagedEligible, dto.Pool.ManagedEligibilityReason = managed.ProviderEligibility(result, dto.Pool.Provider)
	h.applyPoolRevert(ctx, dto.Pool, nowMS)
}

// applyPoolRevert fills the one-click revert bar's pointers. The bar is offered
// only when hosting is not active: a running or idle provider refuses a revert
// with lending_managed_active, so the bar must not promise an action that would
// be rejected (Q-11). Manual and automatic batches both count, and revert_source
// tells the bar which label to use. The latest batch also needs at least one card
// that still holds the value OMC set - a card an operator has edited since then is
// not restorable and must not make the bar promise a revert it would skip.
func (h *Handler) applyPoolRevert(ctx context.Context, pool *lendingPoolDTO, nowMS int64) {
	if h.repo == nil {
		return
	}
	switch pool.ManagedState {
	case managed.StateRunning, managed.StateIdle:
		return
	}
	batch, err := h.repo.LatestRevertableLendingBatch(ctx, pool.ID, nowMS)
	if err != nil || batch == nil {
		return
	}
	snapshots, err := h.repo.LendingSnapshots(ctx, batch.ID)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("lending revert snapshots read failed", "batch", batch.ID, "error", err)
		}
		return
	}
	current := make(map[string]*int, len(pool.Cards))
	for _, card := range pool.Cards {
		current[card.AuthIndex] = card.Priority
	}
	restorable := 0
	for _, snapshot := range snapshots {
		// Only a card the engine wrote, or may have written, is a revert candidate;
		// the rest never had a value to restore. A needs_review batch keeps its
		// pending rows: that state is exactly the case where the snapshot write
		// failed after the card may already hold the new value, so the live value
		// below is what decides.
		possiblyWritten := snapshot.WriteState == lending.SnapshotWritten || snapshot.WriteState == lending.SnapshotUncertain
		if !possiblyWritten && !(snapshot.WriteState == lending.SnapshotPending && batch.Result == lending.BatchNeedsReview) {
			continue
		}
		priority, ok := current[snapshot.AuthIndex]
		if !ok || priority == nil || *priority != snapshot.NewPriority {
			continue
		}
		restorable++
	}
	if restorable == 0 {
		return
	}
	pool.RevertBatchID = batch.ID
	expiresAtMS := batch.RevertExpiresAtMS
	pool.RevertExpiresAtMS = &expiresAtMS
	// A needs_review batch can hold a written card with applied_count still 0
	// (the write could not read the value back). Sending 0 would make the bar
	// say it restored nothing, so the field is omitted and the frontend falls
	// back to its count-less label.
	if batch.AppliedCount > 0 {
		cardCount := batch.AppliedCount
		pool.RevertCardCount = &cardCount
	}
	pool.RevertSource = batch.Source
	pool.RevertAvailable = true
}
