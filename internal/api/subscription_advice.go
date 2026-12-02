package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

/**
 * The subscription advice section's four read endpoints, and the assembly that
 * turns OMC's own stored material into their responses.
 *
 * Every response is recomputed on the request from data the deployment already
 * holds - the discovered credential roster, the operator's subscriptions and
 * links, the stored quota observations, the recorded usage and the settings.
 * Nothing here opens a gateway connection, triggers a refresh, or writes
 * anything (AC-29, AC-22). The daily task is deferred (P7), so there is no
 * stored daily result to read: each page load recomputes the verdict, which is
 * why two loads minutes apart can disagree as readings come in.
 *
 * The DTOs are hand-written allowlists carrying the §2.2 wire fields and
 * nothing else: no credential file name, e-mail or key, and no target URL. A
 * field the data cannot answer is null, never a zero dressed as a measurement.
 *
 * Cross-class subscriptions are the one arithmetic subtlety the write side does
 * not guard (S53 R-1): when a subscription's cards split across planning and
 * labour, both classes go into one Share so Allocate counts the grant once and
 * splits it. Building one Share per class would count the same quota twice and
 * would let each class look covered off a grant neither fully owns (AC-45,
 * AC-60).
 */

const (
	// adviceWindowDays is the vacuum horizon the page opens on (AC-32). The
	// console may ask for up to adviceMaxWindowDays.
	adviceWindowDays    = 7
	adviceMaxWindowDays = 30
	// adviceUsageWindowDays is how far back the demand cycles and the throughput
	// read. Six peak cycles plus slack so a weekly card still has complete
	// periods to average.
	adviceUsageWindowDays = 90
	// adviceObservationLookbackDays bounds the observation read.
	adviceObservationLookbackDays = 30
	// adviceBucket is the cycle width the demand and the readiness count use.
	adviceBucketMS = int64(24 * 60 * 60 * 1000)
	// adviceObservationLimit caps one observation read; five-hour windows write
	// several rows a day per card.
	adviceObservationLimit = 20000
	// adviceCoverageLookbackDays bounds how far back the page header's "data
	// covers N days" figure reads for the earliest usable quota reading (AC-2).
	// Observations are kept for a year, but a header figure is a claim about the
	// data actually behind the page, so it reads the same recent span the rest of
	// the assembly reasons over rather than an unbounded lifetime.
	adviceCoverageLookbackDays = 90
)

// ---- wire DTOs (§2.2) ----------------------------------------------------

type adviceMainResponse struct {
	GeneratedAtMS   int64              `json:"generated_at_ms"`
	CoverageDays    *int               `json:"coverage_days"`
	WindowDays      int                `json:"window_days"`
	Classes         []adviceClassDTO   `json:"classes"`
	Unclassified    adviceUnclassified `json:"unclassified"`
	NotInAdvice     []adviceNotInDTO   `json:"not_in_advice"`
	Alerts          []adviceAlertDTO   `json:"alerts"`
	SettingsSummary adviceSettingsDTO  `json:"settings_summary"`
}

type adviceClassDTO struct {
	Class      string             `json:"class"`
	Providers  []string           `json:"providers"`
	CardCount  int                `json:"card_count"`
	State      string             `json:"state"`
	Closed     *bool              `json:"closed"`
	Readiness  adviceReadinessDTO `json:"readiness"`
	Coverage   []adviceSpanDTO    `json:"coverage"`
	Topped     adviceToppedDTO    `json:"topped"`
	Suggestion *adviceSuggestDTO  `json:"suggestion"`
	Downgrade  adviceDowngradeDTO `json:"downgrade"`
	Evidence   adviceEvidenceDTO  `json:"evidence"`
}

type adviceReadinessDTO struct {
	SlowestCycles int             `json:"slowest_cycles"`
	DaysToNext    int             `json:"days_to_next"`
	Stale         adviceStaleStat `json:"stale"`
}

type adviceStaleStat struct {
	All   bool `json:"all"`
	Count int  `json:"count"`
	Days  int  `json:"days"`
}

type adviceSpanDTO struct {
	FromMS   int64  `json:"from_ms"`
	ToMS     int64  `json:"to_ms"`
	Kind     string `json:"kind"`
	Evidence string `json:"evidence"`
}

type adviceCountDTO struct {
	N int `json:"n"`
	M int `json:"m"`
}

type adviceToppedDTO struct {
	Measured  adviceCountDTO `json:"measured"`
	Estimated adviceCountDTO `json:"estimated"`
}

type adviceSuggestDTO struct {
	Side           string   `json:"side"`
	Card           string   `json:"card"`
	Subscription   string   `json:"subscription"`
	Quantity       int      `json:"quantity"`
	CostUSD        *float64 `json:"cost_usd"`
	GainWeighted   *float64 `json:"gain_weighted"`
	GainRaw        *float64 `json:"gain_raw"`
	BudgetExceeded bool     `json:"budget_exceeded"`
}

type adviceDowngradeDTO struct {
	Reasons    []string `json:"reasons"`
	NeedsPrice bool     `json:"needs_price"`
	NeedsFresh bool     `json:"needs_refresh"`
}

type adviceEvidenceDTO struct {
	Cycles       []adviceCycleDTO    `json:"cycles"`
	Capacity     []adviceCapacityDTO `json:"capacity"`
	Demand       adviceDemandDTO     `json:"demand"`
	Economics    []adviceEconDTO     `json:"economics"`
	TPS          []adviceTPSDTO      `json:"tps"`
	Underused    []adviceUnderuseDTO `json:"underused"`
	UpdatedAtMS  int64               `json:"updated_at_ms"`
	ValidUntilMS int64               `json:"valid_until_ms"`
}

type adviceCycleDTO struct {
	Period      string         `json:"period"`
	EndsAtMS    int64          `json:"ends_at_ms"`
	UsedPercent float64        `json:"used_percent"`
	Topped      adviceCountDTO `json:"topped"`
}

type adviceCapacityDTO struct {
	AuthIndex    string   `json:"auth_index"`
	Window       string   `json:"window"`
	Tokens       *float64 `json:"tokens"`
	ErrorPercent float64  `json:"error_percent"`
	Reason       string   `json:"reason"`
}

type adviceDemandDTO struct {
	NeedWeighted  float64 `json:"need_weighted"`
	HeldWeighted  float64 `json:"held_weighted"`
	Borrowed      float64 `json:"borrowed"`
	Gap           float64 `json:"gap"`
	MissingModels bool    `json:"missing_models"`
}

type adviceEconDTO struct {
	AuthIndex   string   `json:"auth_index"`
	PriceUSD    *float64 `json:"price_usd"`
	Grant       *float64 `json:"grant"`
	GrantUnit   string   `json:"grant_unit"`
	GrantPeriod string   `json:"grant_period"`
	Quality     float64  `json:"quality"`
	Ratio       float64  `json:"ratio"`
	Effective   float64  `json:"effective"`
	Selected    bool     `json:"selected"`
}

type adviceTPSDTO struct {
	AuthIndex string  `json:"auth_index"`
	Model     string  `json:"model"`
	TPS       float64 `json:"tps"`
	Samples   int     `json:"samples"`
}

type adviceUnderuseDTO struct {
	AuthIndex   string `json:"auth_index"`
	Uses        []int  `json:"uses"`
	Reason      string `json:"reason"`
	Detail      string `json:"detail"`
	LendingLink bool   `json:"lending_link"`
}

type adviceUnclassified struct {
	Providers []string `json:"providers"`
	CardCount int      `json:"card_count"`
}

type adviceNotInDTO struct {
	AuthIndex string `json:"auth_index"`
	Reason    string `json:"reason"`
}

type adviceAlertDTO struct {
	Kind  string         `json:"kind"`
	Group string         `json:"group"`
	Data  map[string]any `json:"data"`
}

type adviceSettingsDTO struct {
	BudgetUSD  *float64            `json:"budget_usd"`
	NextPeriod string              `json:"next_period"`
	Alerts     adviceAlertSwitches `json:"alerts"`
}

type adviceAlertSwitches struct {
	Expiring  bool `json:"expiring"`
	Exhausted bool `json:"exhausted"`
	Stale     bool `json:"stale"`
}

type adviceVacuumResponse struct {
	GeneratedAtMS int64               `json:"generated_at_ms"`
	WindowDays    int                 `json:"window_days"`
	TodayMS       int64               `json:"today_ms"`
	Classes       []adviceVacuumClass `json:"classes"`
}

type adviceVacuumClass struct {
	Class     string            `json:"class"`
	CardCount int               `json:"card_count"`
	Lanes     []adviceLaneDTO   `json:"lanes"`
	Usable    []adviceUsableDTO `json:"usable"`
	Gaps      []adviceSpanDTO   `json:"gaps"`
	LaborCov  []adviceSpanDTO   `json:"labor_covers"`
	Actions   []string          `json:"actions"`
}

type adviceLaneDTO struct {
	AuthIndex string         `json:"auth_index"`
	State     string         `json:"state"`
	Segments  []adviceSegDTO `json:"segments"`
}

type adviceSegDTO struct {
	FromMS int64  `json:"from_ms"`
	ToMS   int64  `json:"to_ms"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
}

type adviceUsableDTO struct {
	AtMS  int64 `json:"at_ms"`
	Count int   `json:"count"`
}

type adviceSummaryResponse struct {
	NeedsTopUpClasses int  `json:"needs_topup_classes"`
	Unreadable        bool `json:"unreadable"`
}

type adviceCatalogResponse struct {
	GeneratedAtMS int64              `json:"generated_at_ms"`
	Entries       []adviceCatalogDTO `json:"entries"`
}

type adviceCatalogDTO struct {
	Provider          string   `json:"provider"`
	PlanID            string   `json:"plan_id"`
	PlanName          string   `json:"plan_name"`
	WindowKind        string   `json:"window_kind"`
	PeriodHours       *float64 `json:"period_hours"`
	OfficialPriceUSD  *float64 `json:"official_price_usd"`
	OfficialGrant     *float64 `json:"official_grant"`
	GrantUnit         string   `json:"grant_unit"`
	GrantPeriodHours  *float64 `json:"grant_period_hours"`
	OfficialSourceURL string   `json:"official_source_url"`
	OfficialCheckedOn string   `json:"official_checked_on"`
	LargerTier        string   `json:"larger_tier"`
	RenewalAtMS       *int64   `json:"renewal_at_ms"`
	Ownership         string   `json:"ownership"`
	PlanNameOverride  string   `json:"plan_name_override"`
	TierOverride      string   `json:"tier_override"`
	PriceStatus       string   `json:"price_status"`
	VerifiedAtMS      *int64   `json:"verified_at_ms"`
}

// ---- handlers ------------------------------------------------------------

func (h *Handler) getSubscriptionAdvice(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	state := h.adviceStateOrSnapshot(request.Context(), adviceWindowDays)
	var response any
	if state == nil {
		writeJSON(writer, http.StatusOK, map[string]any{"code": "unreadable"})
		return
	}
	if !state.hasAnyReading {
		// No usable reading: the page writes its empty state from this code
		// rather than rendering an invented verdict (AC-23).
		response = map[string]any{
			"code":            "readings_absent",
			"generated_at_ms": state.generatedAtMS,
		}
	} else {
		response = state.mainResponse()
	}
	writeJSON(writer, http.StatusOK, response)
}

func (h *Handler) getSubscriptionAdviceVacuum(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	rangeDays := adviceWindowDays
	if raw := strings.TrimSpace(request.URL.Query().Get("range_days")); raw != "" {
		if parsed, convErr := parseAdviceRangeDays(raw); convErr == nil {
			rangeDays = parsed
		}
	}
	// The vacuum read computes the timeline at the requested horizon; a failed
	// read falls back to the main read's seven-day snapshot, whose window_days is
	// reported as the seven days it actually covers.
	state := h.adviceStateOrSnapshot(request.Context(), rangeDays)
	if state == nil {
		writeJSON(writer, http.StatusOK, map[string]any{"code": "unreadable"})
		return
	}
	writeJSON(writer, http.StatusOK, state.vacuumResponse())
}

func (h *Handler) getSubscriptionAdviceSummary(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	// The snapshot is deliberately not used here: the header's one line reports a
	// count from the last good read, and showing a stale count beside "the advice
	// could not be read" would contradict it, so a failure answers "unreadable"
	// and the header falls back to the bare label (AC-53).
	state, err := h.buildAdviceState(request.Context(), adviceWindowDays)
	if err != nil {
		writeJSON(writer, http.StatusOK, adviceSummaryResponse{Unreadable: true})
		return
	}
	needs := 0
	if state.hasAnyReading {
		for _, class := range state.classes {
			if !class.verdict.IsClosed && class.verdict.State != advice.StateUnknown {
				needs++
			}
		}
	}
	writeJSON(writer, http.StatusOK, adviceSummaryResponse{NeedsTopUpClasses: needs})
}

func (h *Handler) getSubscriptionAdviceCatalog(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if !h.requireSubscriptionAdviceStore(writer) {
		return
	}
	stored, err := h.repo.ListCatalog(request.Context())
	if err != nil {
		writeInternalError(writer, fmt.Errorf("read subscription advice catalog: %w", err))
		return
	}
	writeJSON(writer, http.StatusOK, adviceCatalogResponse{
		GeneratedAtMS: h.now().UnixMilli(),
		Entries:       catalogView(stored),
	})
}

// ---- assembly ------------------------------------------------------------

// adviceState is the computed page state the four reads project from.
type adviceState struct {
	generatedAtMS int64
	// coverageDays is the days from the earliest usable reading to now, nil when
	// the page holds no reading to measure (AC-2).
	coverageDays *int
	// windowDays is the vacuum horizon this state was computed at.
	windowDays    int
	classes       []classState
	unclassified  adviceUnclassified
	notInAdvice   []adviceNotInCard
	settings      advice.Settings
	hasAnyReading bool
}

// adviceSnapshotState keeps the newest successful advice state under a lock so
// concurrent reads cannot see a torn snapshot. It is the in-process fallback a
// failed read answers with (AC-23, P8-6); persistence across restarts is P7's.
type adviceSnapshotState struct {
	mu    sync.Mutex
	state *adviceState
}

type classState struct {
	class         advice.Class
	providers     []string
	cardCount     int
	readiness     advice.Readiness
	verdict       advice.Verdict
	vacuum        advice.VacuumClass
	demand        advice.Demand
	economics     advice.ValueResult
	selected      string
	updatedAt     int64
	validUntil    int64
	needWeighted  float64
	heldWeighted  float64
	borrowed      float64
	missingModels bool
	coverage      []adviceSpanDTO
}

// rosterCard is the credential roster as the advice sees it: auth index, display
// name, provider and the models discovery reported. It carries no file name,
// e-mail or key.
type rosterCard struct {
	AuthIndex   string
	DisplayName string
	Provider    string
	Models      []string
	Disabled    bool
}

// adviceObservation is one stored whole-card quota reading, oldest first within
// a card. It carries no credential material: the card is named by auth index.
type adviceObservation struct {
	WindowKind    string
	WindowMinutes int
	UsedPercent   float64
	ResetAtMS     *int64
	ObservedAtMS  int64
}

// adviceNotInCard is one card outside both classes, with the reason.
type adviceNotInCard struct {
	AuthIndex string
	Reason    advice.NotInAdviceReason
}

// assemblyCard is one card's stored material for the assembly.
type assemblyCard struct {
	rosterCard
	class        advice.Class
	observations []adviceObservation
	cycles       []advice.CycleUsage
}

// buildAdviceState reads the stored material and computes both classes. Every
// read is local (AC-29). rangeDays is the vacuum horizon: the main read passes
// the page's fixed seven days and the vacuum read passes the operator's choice
// (7 or 30), so the timeline it returns is the one it is labelled with (AC-32).
func (h *Handler) buildAdviceState(ctx context.Context, rangeDays int) (*adviceState, error) {
	if h.repo == nil || h.repo.SQL() == nil {
		return nil, errors.New("database is unavailable")
	}
	nowMS := h.now().UnixMilli()
	state := &adviceState{generatedAtMS: nowMS}

	settings, err := h.repo.GetSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read advice settings: %w", err)
	}
	state.settings = settings
	nextFactor := settings.NextPeriodUsageFactor
	if nextFactor <= 0 {
		nextFactor = advice.DefaultNextPeriodUsageFactor
	}

	subscriptions, err := h.repo.ListSubscriptions(ctx)
	if err != nil {
		return nil, fmt.Errorf("read advice subscriptions: %w", err)
	}
	subByID := map[string]advice.SubscriptionRecord{}
	for _, sub := range subscriptions {
		subByID[sub.ID] = sub
	}

	roster, err := h.adviceRoster(ctx)
	if err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, card := range roster {
		subID, found, err := h.repo.CardSubscription(ctx, card.AuthIndex)
		if err != nil {
			return nil, fmt.Errorf("read card subscription %q: %w", card.AuthIndex, err)
		}
		if found {
			links[card.AuthIndex] = subID
		}
	}

	obsByCard, hasReading, err := h.adviceObservations(ctx, nowMS)
	if err != nil {
		return nil, err
	}
	state.hasAnyReading = hasReading
	if hasReading {
		coverageDays, err := h.adviceCoverageDays(ctx, nowMS)
		if err != nil {
			return nil, err
		}
		state.coverageDays = coverageDays
	}
	cycles, err := h.adviceCycles(ctx, roster, nowMS)
	if err != nil {
		return nil, err
	}
	tpsByClass, err := h.adviceTPS(ctx, roster, nowMS)
	if err != nil {
		return nil, err
	}

	cards := make([]assemblyCard, 0, len(roster))
	for _, card := range roster {
		cards = append(cards, assemblyCard{
			rosterCard:   card,
			class:        advice.ClassifyProvider(card.Provider),
			observations: obsByCard[card.AuthIndex],
			cycles:       cycles[card.AuthIndex],
		})
	}

	state.classes, state.unclassified, state.notInAdvice = assembleAdvice(nowMS, rangeDays, cards, subByID, links, nextFactor, tpsByClass)
	state.windowDays = rangeDays

	// Publish only the page's primary state as the fallback. A 30-day vacuum read
	// shares every computed value except the vacuum horizon, so re-publishing it
	// would make the page's fixed seven-day view answer a 30-day snapshot; the
	// main read always computes at adviceWindowDays and updates the snapshot.
	if rangeDays == adviceWindowDays {
		h.adviceSnapshot.mu.Lock()
		h.adviceSnapshot.state = state
		h.adviceSnapshot.mu.Unlock()
	}
	return state, nil
}

// adviceStateOrSnapshot computes the state at rangeDays and falls back to the
// last successful seven-day state when the read fails, so a transient failure
// answers the previous result with its own timestamp rather than a blank 500
// (AC-23, P8-6). It returns nil only when nothing has succeeded yet.
func (h *Handler) adviceStateOrSnapshot(ctx context.Context, rangeDays int) *adviceState {
	state, err := h.buildAdviceState(ctx, rangeDays)
	if err == nil {
		return state
	}
	h.adviceSnapshot.mu.Lock()
	snapshot := h.adviceSnapshot.state
	h.adviceSnapshot.mu.Unlock()
	return snapshot
}

// adviceRoster reads the credential roster from discovered resources - a local
// read of what the gateway last reported, never a request to it (AC-29).
func (h *Handler) adviceRoster(ctx context.Context) ([]rosterCard, error) {
	resources, err := h.repo.ListResources(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("read advice roster: %w", err)
	}
	seen := map[string]bool{}
	roster := make([]rosterCard, 0, len(resources))
	for _, resource := range resources {
		authIndex := strings.TrimSpace(resource.CPAAuthIndex)
		if authIndex == "" || resource.Status == domain.ResourceStatusMissing || seen[authIndex] {
			continue
		}
		seen[authIndex] = true
		roster = append(roster, rosterCard{
			AuthIndex:   authIndex,
			DisplayName: strings.TrimSpace(resource.DisplayName),
			Provider:    strings.TrimSpace(resource.CPADriver),
			Models:      append([]string(nil), resource.Details.Models...),
			Disabled:    resource.Details.Disabled,
		})
	}
	return roster, nil
}

// adviceObservations reads each card's whole-card standard readings into the
// advice shape, keyed by auth index. hasReading is true when any row exists.
func (h *Handler) adviceObservations(ctx context.Context, nowMS int64) (map[string][]adviceObservation, bool, error) {
	fromMS := nowMS - adviceObservationLookbackDays*adviceBucketMS
	rows, _, err := h.repo.ListQuotaObservations(ctx, repository.QuotaObservationFilter{
		Source: quota.ObservationSourcePassive,
		FromMS: fromMS,
		ToMS:   nowMS,
	}, adviceObservationLimit)
	if err != nil {
		return nil, false, fmt.Errorf("read advice observations: %w", err)
	}
	byCard := map[string][]adviceObservation{}
	hasReading := false
	for _, row := range rows {
		if row.Scope != quota.ObservationScopeStandard || strings.TrimSpace(row.Model) != "" {
			continue
		}
		hasReading = true
		byCard[row.AuthIndex] = append(byCard[row.AuthIndex], adviceObservation{
			WindowKind:    row.WindowKind,
			WindowMinutes: row.WindowMinutes,
			UsedPercent:   row.UsedPercent,
			ResetAtMS:     row.ResetAtMS,
			ObservedAtMS:  row.ObservedAtMS,
		})
	}
	return byCard, hasReading, nil
}

// adviceCoverageDays reports how many whole days separate the page's earliest
// usable reading from now (AC-2). It is nil when no usable reading exists, so
// the header can omit the figure rather than print a fabricated zero.
func (h *Handler) adviceCoverageDays(ctx context.Context, nowMS int64) (*int, error) {
	fromMS := nowMS - adviceCoverageLookbackDays*adviceBucketMS
	rows, _, err := h.repo.ListQuotaObservations(ctx, repository.QuotaObservationFilter{
		Source: quota.ObservationSourcePassive,
		FromMS: fromMS,
		ToMS:   nowMS,
	}, adviceObservationLimit)
	if err != nil {
		return nil, fmt.Errorf("read advice coverage span: %w", err)
	}
	earliest := int64(0)
	for _, row := range rows {
		if row.Scope != quota.ObservationScopeStandard || strings.TrimSpace(row.Model) != "" {
			continue
		}
		if row.ObservedAtMS <= 0 {
			continue
		}
		if earliest == 0 || row.ObservedAtMS < earliest {
			earliest = row.ObservedAtMS
		}
	}
	if earliest == 0 {
		return nil, nil
	}
	days := int((nowMS - earliest) / adviceBucketMS)
	if days < 0 {
		days = 0
	}
	return &days, nil
}

// adviceCycles reads each card's usage and folds it into complete daily cycles.
func (h *Handler) adviceCycles(ctx context.Context, roster []rosterCard, nowMS int64) (map[string][]advice.CycleUsage, error) {
	byClass := map[advice.Class][]string{}
	for _, card := range roster {
		class := advice.ClassifyProvider(card.Provider)
		if class == advice.ClassPrimary || class == advice.ClassLabor {
			byClass[class] = append(byClass[class], card.AuthIndex)
		}
	}
	fromMS := nowMS - adviceUsageWindowDays*adviceBucketMS
	result := map[string][]advice.CycleUsage{}
	for _, class := range []advice.Class{advice.ClassPrimary, advice.ClassLabor} {
		credentials := byClass[class]
		if len(credentials) == 0 {
			continue
		}
		points, err := h.repo.QueryAdviceUsage(ctx, repository.AdviceUsageQuery{
			InstanceID:  defaultInstanceID(),
			Class:       class,
			Credentials: credentials,
			FromMS:      fromMS,
			ToMS:        nowMS,
			BucketMS:    adviceBucketMS,
		})
		if err != nil {
			return nil, fmt.Errorf("read advice usage: %w", err)
		}
		byCard := map[string][]usageCyclePoint{}
		for _, point := range points {
			byCard[point.AuthIndex] = append(byCard[point.AuthIndex], usageCyclePoint{
				AuthIndex:   point.AuthIndex,
				StartMS:     point.StartMS,
				TotalTokens: point.TotalTokens,
			})
		}
		for authIndex, points := range byCard {
			result[authIndex] = cyclesFromUsage(points, adviceBucketMS, nowMS)
		}
	}
	return result, nil
}

// adviceTPS reads per-request throughput samples and summarizes them per class.
func (h *Handler) adviceTPS(ctx context.Context, roster []rosterCard, nowMS int64) (map[advice.Class][]advice.TPSRow, error) {
	byClass := map[advice.Class][]string{}
	for _, card := range roster {
		class := advice.ClassifyProvider(card.Provider)
		if class == advice.ClassPrimary || class == advice.ClassLabor {
			byClass[class] = append(byClass[class], card.AuthIndex)
		}
	}
	fromMS := nowMS - adviceUsageWindowDays*adviceBucketMS
	result := map[advice.Class][]advice.TPSRow{}
	for _, class := range []advice.Class{advice.ClassPrimary, advice.ClassLabor} {
		credentials := byClass[class]
		if len(credentials) == 0 {
			continue
		}
		samples, err := h.repo.QueryAdviceTPSSamples(ctx, repository.AdviceTPSSampleQuery{
			Class:       class,
			Credentials: credentials,
			FromMS:      fromMS,
			ToMS:        nowMS,
		})
		if err != nil {
			return nil, fmt.Errorf("read advice throughput: %w", err)
		}
		candidates := make([]advice.TPSCandidate, 0, len(samples))
		for _, sample := range samples {
			candidates = append(candidates, advice.TPSCandidate{
				TPSKey: advice.TPSKey{AuthIndex: sample.AuthIndex, Model: sample.Model},
				RequestSample: advice.RequestSample{
					OutputTokens: sample.OutputTokens,
					DurationMS:   sample.DurationMS,
					IsFailed:     sample.IsFailed,
					IsWarmup:     sample.IsWarmup,
				},
			})
		}
		result[class] = advice.SummarizeTPS(candidates)
	}
	return result, nil
}

// assembleAdvice computes both classes' verdicts and the vacuum timeline from
// the already-read material. It is the whole arithmetic the page shows.
// rangeDays is the vacuum horizon (7 for the page, up to 30 for the vacuum read).
func assembleAdvice(nowMS int64, rangeDays int, cards []assemblyCard,
	subByID map[string]advice.SubscriptionRecord, links map[string]string, nextFactor float64,
	tpsByClass map[advice.Class][]advice.TPSRow) ([]classState, adviceUnclassified, []adviceNotInCard) {

	byClass := map[advice.Class][]assemblyCard{}
	for _, card := range cards {
		if card.class == advice.ClassPrimary || card.class == advice.ClassLabor {
			byClass[card.class] = append(byClass[card.class], card)
		}
	}

	shares := subscriptionShares(byClass, subByID, links)
	demands := map[advice.Class]advice.ClassDemand{}
	classDemand := map[advice.Class]advice.Demand{}
	classClassCycles := map[advice.Class][]advice.CycleUsage{}
	for _, class := range []advice.Class{advice.ClassPrimary, advice.ClassLabor} {
		period := classPeriodHours(byClass[class], subByID, links)
		// The class's usage is the sum across its cards per cycle, folded once to
		// the class period. Pooling each card's daily cycles separately would let
		// ComputeDemand average per-card peaks, so a class of two 100/day cards
		// reads 100/day instead of 200 (PRD 5.14, AC-54).
		classCycles := classCyclesOf(byClass[class])
		classClassCycles[class] = classCycles
		demand := advice.ComputeDemand(advice.DemandInput{
			Cycles:           classCycles,
			ClassPeriodHours: period,
			NextPeriodFactor: nextFactor,
		})
		classDemand[class] = demand
		demands[class] = advice.ClassDemand{NeedRaw: demand.Need, Factor: classQualityFactor(byClass[class], subByID, links)}
	}
	allocation := advice.Allocate(advice.AllocateInput{
		Subscriptions: shares,
		Demand:        demands,
		LaborCanCover: true,
	})

	vacuum := advice.ComputeVacuum(advice.VacuumInput{NowMS: nowMS, RangeDays: rangeDays, Cards: vacuumCardsOf(byClass)})
	vacuumByClass := map[advice.Class]advice.VacuumClass{}
	for _, block := range vacuum {
		vacuumByClass[block.Class] = block
	}

	// Both classes are always built, so a class with no card still renders its
	// cell in the fixed planning-then-labour order (AC-8, AC-43).
	states := make([]classState, 0, 2)
	for _, class := range []advice.Class{advice.ClassPrimary, advice.ClassLabor} {
		cards := byClass[class]
		classAllocation := allocation.Labor
		if class == advice.ClassPrimary {
			classAllocation = allocation.Primary
		}
		evaluated := evaluateClassClass(class, cards, len(classClassCycles[class]), nowMS, subByID, links, demands[class], classAllocation, vacuumByClass[class], classDemand[class])
		evaluated.vacuum = vacuumByClass[class]
		evaluated.providers = classProviders(cards)
		evaluated.cardCount = len(cards)
		evaluated.coverage = coverageSpans(vacuumByClass[class], class == advice.ClassPrimary)
		states = append(states, evaluated)
	}

	unclassifiedCards := 0
	unclassifiedProviders := map[string]bool{}
	for _, card := range cards {
		if card.class == advice.ClassUnclassified {
			unclassifiedCards++
			if provider := strings.TrimSpace(card.Provider); provider != "" {
				unclassifiedProviders[provider] = true
			}
		}
	}
	providers := make([]string, 0, len(unclassifiedProviders))
	for provider := range unclassifiedProviders {
		providers = append(providers, provider)
	}
	sort.Strings(providers)

	notInAdvice := notInAdviceOf(byClass)
	return states, adviceUnclassified{Providers: providers, CardCount: unclassifiedCards}, notInAdvice
}

func evaluateClassClass(class advice.Class, cards []assemblyCard, completeCycles int, nowMS int64,
	subByID map[string]advice.SubscriptionRecord, links map[string]string, demandEntry advice.ClassDemand,
	classAllocation advice.ClassAllocation, vacuum advice.VacuumClass, demand advice.Demand) classState {

	gates := advice.Gates{ModelsKnown: true, GrantFilled: true, PriceFilled: true, SubscriptionKnown: true, UnitsComparable: true}
	units := map[advice.UnitKey]bool{}
	readings := make([]advice.CardReading, 0, len(cards))
	valueCards := make([]advice.ValueCard, 0, len(cards))
	for index, card := range cards {
		periodMS := judgementPeriodMS(card, subByID, links)
		readings = append(readings, advice.CardReading{
			AuthIndex:          card.AuthIndex,
			NewestObservedAtMS: newestObservationMS(card.observations),
			HasFixedWindow:     periodMS > 0,
			// Complete cycles are counted on the class timeline, not on one card's
			// own buckets, so every card reports the class's count.
			CompleteCycles: completeCycles,
			PeriodMS:       periodMS,
		})
		if len(card.Models) == 0 {
			gates.ModelsKnown = false
		}
		sub, linked := subscriptionFor(card.AuthIndex, subByID, links)
		if !linked {
			gates.SubscriptionKnown = false
		} else {
			if sub.GrantAmount == nil || sub.GrantPeriodHours <= 0 {
				gates.GrantFilled = false
			}
			if sub.PriceUSD == nil {
				gates.PriceFilled = false
			}
			if sub.GrantAmount != nil {
				units[advice.UnitKey{Unit: normalizeGrantUnit(sub.GrantUnit), PeriodHours: sub.GrantPeriodHours}] = true
			}
		}
		valueCards = append(valueCards, valueCardOf(index, card, subByID, links))
	}
	if len(units) > 1 {
		gates.UnitsComparable = false
	}

	readiness := advice.AssessClass(readings, nowMS)
	economics := advice.ComputeValue(valueCards)
	verdict := advice.Evaluate(advice.ClassInput{
		Class:      class,
		Readiness:  readiness,
		Gates:      gates,
		Coverage:   advice.Coverage{HasUncoverableGap: len(vacuum.Gaps) > 0},
		Allocation: classAllocation,
		// Demand is folded by the class quality factor, the same one Allocate used
		// for the shares, so need, held and gap stay on one scale (AC-61).
		Demand: advice.Fold(demand.Need, demandEntry.Factor),
		Value:  economics,
	})

	selected := ""
	if verdict.TopUp != nil {
		selected = verdict.TopUp.AuthIndex
	}
	state := classState{
		class:         class,
		readiness:     readiness,
		verdict:       verdict,
		demand:        demand,
		economics:     economics,
		selected:      selected,
		updatedAt:     newestObservationAll(cards),
		validUntil:    soonestReset(cards),
		needWeighted:  advice.Fold(demand.Need, demandEntry.Factor).Weighted,
		heldWeighted:  classAllocation.Share.Weighted,
		borrowed:      classAllocation.Allowance.Weighted,
		missingModels: !gates.ModelsKnown,
	}
	return state
}

// subscriptionShares builds one Share per subscription, listing every class that
// owns a card on it. A subscription used by both classes lands in the shared
// pool exactly once (AC-60).
func subscriptionShares(byClass map[advice.Class][]assemblyCard, subByID map[string]advice.SubscriptionRecord, links map[string]string) []advice.SubscriptionShare {
	classesBySub := map[string][]advice.Class{}
	for _, class := range []advice.Class{advice.ClassPrimary, advice.ClassLabor} {
		for _, card := range byClass[class] {
			subID := links[card.AuthIndex]
			if subID == "" {
				continue
			}
			classesBySub[subID] = appendUniqueClass(classesBySub[subID], class)
		}
	}
	shares := make([]advice.SubscriptionShare, 0, len(classesBySub))
	for subID, classes := range classesBySub {
		sub, ok := subByID[subID]
		if !ok || sub.GrantAmount == nil {
			continue
		}
		shares = append(shares, advice.SubscriptionShare{
			SubscriptionID: subID,
			GrantRaw:       *sub.GrantAmount,
			Classes:        classes,
		})
	}
	return shares
}

func appendUniqueClass(classes []advice.Class, class advice.Class) []advice.Class {
	for _, existing := range classes {
		if existing == class {
			return classes
		}
	}
	return append(classes, class)
}

func vacuumCardsOf(byClass map[advice.Class][]assemblyCard) []advice.VacuumCard {
	cards := make([]advice.VacuumCard, 0)
	for _, class := range []advice.Class{advice.ClassPrimary, advice.ClassLabor} {
		for _, card := range byClass[class] {
			cards = append(cards, vacuumCardOf(card))
		}
	}
	return cards
}

// vacuumCardOf picks the whole-card window that binds a card: the longest
// standard window with a reading. Its newest observation gives the freshness and
// the measured top.
func vacuumCardOf(card assemblyCard) advice.VacuumCard {
	result := advice.VacuumCard{
		AuthIndex:  card.AuthIndex,
		Class:      card.class,
		IsDisabled: card.Disabled,
	}
	var chosen *adviceObservation
	chosenPeriod := int64(0)
	for index := range card.observations {
		observation := &card.observations[index]
		periodMS := int64(observation.WindowMinutes) * 60 * 1000
		if periodMS <= 0 {
			continue
		}
		if observation.ObservedAtMS > result.ObservedAtMS {
			result.ObservedAtMS = observation.ObservedAtMS
		}
		if periodMS > chosenPeriod {
			chosenPeriod = periodMS
			chosen = observation
		}
	}
	if chosen == nil {
		return result
	}
	used := chosen.UsedPercent
	result.Window = &advice.VacuumWindow{
		Name:        chosen.WindowKind,
		UsedPercent: &used,
		ResetAtMS:   chosen.ResetAtMS,
		PeriodMS:    chosenPeriod,
		HasReading:  true,
		IsAtCap:     used >= 100,
	}
	if result.ObservedAtMS == 0 {
		result.ObservedAtMS = chosen.ObservedAtMS
	}
	return result
}

// ---- projection ----------------------------------------------------------

// mainResponse projects the page's main read. The main page always opens on the
// fixed seven-day window; the vacuum read's 30-day horizon is not carried here.
func (s *adviceState) mainResponse() adviceMainResponse {
	response := adviceMainResponse{
		GeneratedAtMS: s.generatedAtMS,
		CoverageDays:  s.coverageDays,
		WindowDays:    adviceWindowDays,
		Classes:       make([]adviceClassDTO, 0, len(s.classes)),
		Unclassified:  s.unclassified,
		NotInAdvice:   make([]adviceNotInDTO, 0, len(s.notInAdvice)),
		Alerts:        []adviceAlertDTO{},
		SettingsSummary: adviceSettingsDTO{
			BudgetUSD:  s.settings.MonthlyBudgetUSD,
			NextPeriod: nextPeriodName(s.settings.NextPeriodUsageFactor),
			Alerts: adviceAlertSwitches{
				Expiring:  s.settings.Alerts.Expiring,
				Exhausted: s.settings.Alerts.Exhausted,
				Stale:     s.settings.Alerts.Stale,
			},
		},
	}
	if response.Unclassified.Providers == nil {
		response.Unclassified.Providers = []string{}
	}
	for _, class := range s.classes {
		response.Classes = append(response.Classes, class.dto())
		response.Alerts = append(response.Alerts, class.alerts()...)
	}
	for _, card := range s.notInAdvice {
		response.NotInAdvice = append(response.NotInAdvice, adviceNotInDTO{AuthIndex: card.AuthIndex, Reason: string(card.Reason)})
	}
	return response
}

// vacuumResponse projects the state's vacuum timeline, which was computed at
// s.windowDays, so window_days always names the horizon the instants describe.
func (s *adviceState) vacuumResponse() adviceVacuumResponse {
	today := s.generatedAtMS - ((s.generatedAtMS%dayMS())+dayMS())%dayMS()
	response := adviceVacuumResponse{
		GeneratedAtMS: s.generatedAtMS,
		WindowDays:    s.windowDays,
		TodayMS:       today,
		Classes:       make([]adviceVacuumClass, 0, len(s.classes)),
	}
	for _, class := range s.classes {
		response.Classes = append(response.Classes, adviceVacuumClass{
			Class:     string(class.class),
			CardCount: class.cardCount,
			Lanes:     lanesOf(class.vacuum),
			Usable:    usableOf(class.vacuum),
			Gaps:      spansOf(class.vacuum.Gaps),
			LaborCov:  spansOf(class.vacuum.LaborCovers),
			Actions:   append([]string{}, class.vacuum.Actions...),
		})
	}
	return response
}

func (c classState) dto() adviceClassDTO {
	dto := adviceClassDTO{
		Class:     string(c.class),
		Providers: append([]string{}, c.providers...),
		CardCount: c.cardCount,
		State:     string(c.verdict.State),
		Readiness: adviceReadinessDTO{
			SlowestCycles: c.readiness.SlowestCycles,
			DaysToNext:    c.readiness.DaysToNext,
			Stale: adviceStaleStat{
				All:   c.readiness.AllStale,
				Count: c.readiness.StaleCount,
				Days:  c.readiness.StaleDays,
			},
		},
		Coverage:  c.coverage,
		Topped:    toppedOf(c.vacuum),
		Downgrade: downgradeOf(c.verdict),
		Evidence:  c.evidence(),
	}
	if c.verdict.State != advice.StateUnknown {
		closed := c.verdict.IsClosed
		dto.Closed = &closed
	}
	dto.Suggestion = suggestionOf(c.verdict)
	if dto.Coverage == nil {
		dto.Coverage = []adviceSpanDTO{}
	}
	return dto
}

func (c classState) evidence() adviceEvidenceDTO {
	evidence := adviceEvidenceDTO{
		Cycles:    []adviceCycleDTO{},
		Capacity:  []adviceCapacityDTO{},
		Economics: []adviceEconDTO{},
		TPS:       []adviceTPSDTO{},
		Underused: []adviceUnderuseDTO{},
		Demand: adviceDemandDTO{
			NeedWeighted:  c.needWeighted,
			HeldWeighted:  c.heldWeighted,
			Borrowed:      c.borrowed,
			Gap:           c.verdict.Gap.Weighted,
			MissingModels: c.missingModels,
		},
		UpdatedAtMS:  c.updatedAt,
		ValidUntilMS: c.validUntil,
	}
	for _, row := range c.economics.Rows {
		evidence.Economics = append(evidence.Economics, adviceEconDTO{
			AuthIndex:   row.AuthIndex,
			PriceUSD:    row.PriceUSD,
			Grant:       row.Grant,
			GrantUnit:   row.GrantUnit,
			GrantPeriod: grantPeriodLabel(row.GrantPeriodHours),
			Quality:     rowFactor(row.Factor),
			Ratio:       row.PurchaseRatio,
			Effective:   row.EffectiveRatio,
			Selected:    row.AuthIndex == c.selected,
		})
	}
	return evidence
}

func (c classState) alerts() []adviceAlertDTO {
	alerts := make([]adviceAlertDTO, 0, 2)
	if c.readiness.StaleCount > 0 {
		alerts = append(alerts, adviceAlertDTO{
			Kind:  string(advice.AlertStale),
			Group: string(c.class),
			Data:  map[string]any{"days": c.readiness.StaleDays, "n": c.cardCount, "m": c.readiness.StaleCount},
		})
	}
	if c.vacuum.Topped.Measured.M > 0 {
		alerts = append(alerts, adviceAlertDTO{
			Kind:  string(advice.AlertExhausted),
			Group: string(c.class),
			Data:  map[string]any{"n": c.vacuum.Topped.Measured.N, "m": c.vacuum.Topped.Measured.M},
		})
	}
	return alerts
}

// ---- small helpers -------------------------------------------------------

func dayMS() int64 { return adviceBucketMS }

// clamp64 keeps an instant inside a range.
func clamp64(at, minMS, maxMS int64) int64 {
	if at < minMS {
		return minMS
	}
	if at > maxMS {
		return maxMS
	}
	return at
}

func parseAdviceRangeDays(raw string) (int, error) {
	var value int
	if _, err := fmt.Sscanf(strings.TrimSpace(raw), "%d", &value); err != nil {
		return 0, err
	}
	if value <= 0 {
		return 0, errors.New("range_days must be positive")
	}
	if value > adviceMaxWindowDays {
		value = adviceMaxWindowDays
	}
	return value, nil
}

func nextPeriodName(factor float64) string {
	switch {
	case factor >= 2:
		return "double"
	case factor > 1:
		return "more"
	default:
		return "same"
	}
}

func grantPeriodLabel(hours float64) string {
	switch {
	case hours <= 0:
		return ""
	case hours >= 720:
		return "month"
	case hours >= 168:
		return "week"
	case hours >= 24:
		return "day"
	default:
		return "hour"
	}
}

func rowFactor(factor float64) float64 {
	if factor <= 0 || math.IsNaN(factor) {
		return 1
	}
	return factor
}

func normalizeGrantUnit(unit string) string {
	normalized := strings.ToLower(strings.TrimSpace(unit))
	normalized = strings.ReplaceAll(normalized, "-", "_")
	normalized = strings.ReplaceAll(normalized, " ", "_")
	return normalized
}

func toppedOf(vacuum advice.VacuumClass) adviceToppedDTO {
	return adviceToppedDTO{
		Measured:  adviceCountDTO{N: vacuum.Topped.Measured.N, M: vacuum.Topped.Measured.M},
		Estimated: adviceCountDTO{N: vacuum.Topped.Estimated.N, M: vacuum.Topped.Estimated.M},
	}
}

func spansOf(spans []advice.VacuumSpan) []adviceSpanDTO {
	result := make([]adviceSpanDTO, 0, len(spans))
	for _, span := range spans {
		result = append(result, adviceSpanDTO{
			FromMS:   span.FromMS,
			ToMS:     span.ToMS,
			Kind:     string(span.Kind),
			Evidence: string(span.Evidence),
		})
	}
	return result
}

// coverageSpans turns a class's vacuum timeline into the coverage bar's full
// partition: covered time, uncoverable gaps, and - for planning only - the
// stretches labour stands in for. The vacuum supplies the gap and labor-cover
// stretches with their evidence; everything between them is covered, so a
// closed class still draws a covered band rather than an empty bar (§2.2, AC-43).
func coverageSpans(vacuum advice.VacuumClass, isPrimary bool) []adviceSpanDTO {
	spans := make([]adviceSpanDTO, 0)
	if len(vacuum.Lanes) == 0 {
		return spans
	}
	startMS, endMS := vacuumAxis(vacuum)
	if endMS <= startMS {
		return spans
	}

	// Each stretch the class cannot serve is typed: an uncoverable gap, or (for
	// planning) a stretch labour covers. Both keep the vacuum's own evidence.
	type typedSpan struct {
		advice.VacuumSpan
		kind string
	}
	typed := make([]typedSpan, 0, len(vacuum.Gaps)+len(vacuum.LaborCovers))
	for _, gap := range vacuum.Gaps {
		typed = append(typed, typedSpan{VacuumSpan: gap, kind: "gap"})
	}
	if isPrimary {
		for _, cover := range vacuum.LaborCovers {
			typed = append(typed, typedSpan{VacuumSpan: cover, kind: "labor_covers"})
		}
	}
	sort.SliceStable(typed, func(i, j int) bool {
		if typed[i].FromMS != typed[j].FromMS {
			return typed[i].FromMS < typed[j].FromMS
		}
		return typed[i].ToMS < typed[j].ToMS
	})

	cursor := startMS
	for _, item := range typed {
		from := clamp64(item.FromMS, startMS, endMS)
		to := clamp64(item.ToMS, startMS, endMS)
		if to <= from || to <= cursor {
			continue
		}
		if from > cursor {
			spans = append(spans, adviceSpanDTO{FromMS: cursor, ToMS: from, Kind: "covered", Evidence: string(advice.EvidenceMeasured)})
		}
		if from < cursor {
			from = cursor
		}
		spans = append(spans, adviceSpanDTO{FromMS: from, ToMS: to, Kind: item.kind, Evidence: string(item.Evidence)})
		cursor = to
	}
	if cursor < endMS {
		spans = append(spans, adviceSpanDTO{FromMS: cursor, ToMS: endMS, Kind: "covered", Evidence: string(advice.EvidenceMeasured)})
	}
	return spans
}

// vacuumAxis recovers the drawn range from a class's lane segments: each lane
// that has quota is drawn as a full partition of the same axis, so their union
// bounds it. A class with no lane segments (every card stale, expired or without
// a window) has no axis to draw, which is why coverageSpans returns empty.
func vacuumAxis(vacuum advice.VacuumClass) (int64, int64) {
	var startMS, endMS int64
	for _, lane := range vacuum.Lanes {
		for _, segment := range lane.Segments {
			if startMS == 0 || segment.FromMS < startMS {
				startMS = segment.FromMS
			}
			if segment.ToMS > endMS {
				endMS = segment.ToMS
			}
		}
	}
	return startMS, endMS
}

func lanesOf(vacuum advice.VacuumClass) []adviceLaneDTO {
	result := make([]adviceLaneDTO, 0, len(vacuum.Lanes))
	for _, lane := range vacuum.Lanes {
		segments := make([]adviceSegDTO, 0, len(lane.Segments))
		for _, segment := range lane.Segments {
			segments = append(segments, adviceSegDTO{
				FromMS: segment.FromMS,
				ToMS:   segment.ToMS,
				Kind:   string(segment.Kind),
				Label:  segment.Label,
			})
		}
		result = append(result, adviceLaneDTO{AuthIndex: lane.AuthIndex, State: string(lane.State), Segments: segments})
	}
	return result
}

func usableOf(vacuum advice.VacuumClass) []adviceUsableDTO {
	result := make([]adviceUsableDTO, 0, len(vacuum.Usable))
	for _, sample := range vacuum.Usable {
		result = append(result, adviceUsableDTO{AtMS: sample.AtMS, Count: sample.Count})
	}
	return result
}

func suggestionOf(verdict advice.Verdict) *adviceSuggestDTO {
	if verdict.TopUp == nil {
		return nil
	}
	topUp := verdict.TopUp
	return &adviceSuggestDTO{
		Side:           string(topUp.Side),
		Card:           topUp.AuthIndex,
		Subscription:   topUp.SubscriptionID,
		Quantity:       topUp.Shares,
		CostUSD:        topUp.CostUSD,
		GainWeighted:   topUp.GainWeighted,
		GainRaw:        topUp.GainRaw,
		BudgetExceeded: topUp.IsBudgetExceeded,
	}
}

func downgradeOf(verdict advice.Verdict) adviceDowngradeDTO {
	reasons := append([]string{}, verdict.Reasons...)
	needsPrice := false
	needsRefresh := false
	for _, reason := range reasons {
		switch reason {
		case advice.ReasonPriceMissing, advice.ReasonGrantMissing:
			needsPrice = true
		case advice.ReasonReadingsStaleAll, advice.ReasonReadingsStaleSome, advice.ReasonCapacityUnknown, advice.ReasonPredictionUnknown:
			needsRefresh = true
		}
	}
	return adviceDowngradeDTO{Reasons: reasons, NeedsPrice: needsPrice, NeedsFresh: needsRefresh}
}

// ---- roster/derivation helpers -------------------------------------------

func subscriptionFor(authIndex string, subByID map[string]advice.SubscriptionRecord, links map[string]string) (advice.SubscriptionRecord, bool) {
	subID := links[authIndex]
	if subID == "" {
		return advice.SubscriptionRecord{}, false
	}
	sub, ok := subByID[subID]
	return sub, ok
}

func valueCardOf(index int, card assemblyCard, subByID map[string]advice.SubscriptionRecord, links map[string]string) advice.ValueCard {
	sub, linked := subscriptionFor(card.AuthIndex, subByID, links)
	return advice.ValueCard{
		AuthIndex:           card.AuthIndex,
		SubscriptionID:      links[card.AuthIndex],
		IsSubscriptionKnown: linked,
		IsPersonal:          false,
		PriceUSD:            sub.PriceUSD,
		Grant:               sub.GrantAmount,
		GrantUnit:           sub.GrantUnit,
		GrantPeriodHours:    sub.GrantPeriodHours,
		Factor:              sub.QualityFactor,
		InputOrder:          index,
	}
}

// classCyclesOf sums a class's usage across its cards per cycle, then hands the
// class its own cycle series. A card's daily amounts are added to the class's
// same-day cycle, so two cards using 100 a day together read 200, and a later
// demand conversion folds that class total once to the class period (PRD 5.14,
// AC-54). Pooling per-card cycles separately would make ComputeDemand average
// each card's peak and understate a multi-card class.
func classCyclesOf(cards []assemblyCard) []advice.CycleUsage {
	if len(cards) == 0 {
		return nil
	}
	type window struct{ from, to int64 }
	amounts := map[window]float64{}
	order := make([]window, 0)
	for _, card := range cards {
		for _, cycle := range card.cycles {
			key := window{from: cycle.FromMS, to: cycle.ToMS}
			if _, seen := amounts[key]; !seen {
				order = append(order, key)
			}
			amounts[key] += cycle.Amount
		}
	}
	cycles := make([]advice.CycleUsage, 0, len(order))
	for _, key := range order {
		if amounts[key] <= 0 {
			continue
		}
		cycles = append(cycles, advice.CycleUsage{FromMS: key.from, ToMS: key.to, Amount: amounts[key]})
	}
	sort.Slice(cycles, func(i, j int) bool { return cycles[i].FromMS < cycles[j].FromMS })
	return cycles
}

// classQualityFactor is the quality factor a class's demand and shares are
// compared on. PRD 5.17/D10=B defines the factor per subscription and the
// reference says "this class's cards share one factor"; when the operator's
// subscriptions disagree, the class uses the first linked card's factor in
// roster order so need and held stay folded by the same number and the verdict
// never mixes a raw side with a weighted one (AC-61). A subscription left unset
// carries the default 1.
func classQualityFactor(cards []assemblyCard, subByID map[string]advice.SubscriptionRecord, links map[string]string) float64 {
	for _, card := range cards {
		if sub, ok := subscriptionFor(card.AuthIndex, subByID, links); ok {
			if sub.QualityFactor > 0 {
				return sub.QualityFactor
			}
			return 1
		}
	}
	return 1
}

func classProviders(cards []assemblyCard) []string {
	seen := map[string]bool{}
	providers := make([]string, 0, len(cards))
	for _, card := range cards {
		provider := strings.TrimSpace(card.Provider)
		if provider == "" || seen[provider] {
			continue
		}
		seen[provider] = true
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	return providers
}

func classPeriodHours(cards []assemblyCard, subByID map[string]advice.SubscriptionRecord, links map[string]string) float64 {
	smallest := 0.0
	for _, card := range cards {
		sub, ok := subscriptionFor(card.AuthIndex, subByID, links)
		if ok && sub.GrantPeriodHours > 0 && (smallest == 0 || sub.GrantPeriodHours < smallest) {
			smallest = sub.GrantPeriodHours
		}
	}
	if smallest > 0 {
		return smallest
	}
	for _, card := range cards {
		if periodMS := longestStandardWindowMS(card.observations); periodMS > 0 {
			return float64(periodMS) / float64(int64(60*60*1000))
		}
	}
	return advice.DaysPerWeek * 24
}

func judgementPeriodMS(card assemblyCard, subByID map[string]advice.SubscriptionRecord, links map[string]string) int64 {
	if sub, ok := subscriptionFor(card.AuthIndex, subByID, links); ok && sub.GrantPeriodHours > 0 {
		return int64(sub.GrantPeriodHours) * int64(60*60*1000)
	}
	return longestStandardWindowMS(card.observations)
}

func longestStandardWindowMS(observations []adviceObservation) int64 {
	var longest int64
	for _, observation := range observations {
		if observation.WindowMinutes <= 0 {
			continue
		}
		periodMS := int64(observation.WindowMinutes) * 60 * 1000
		if periodMS < advice.MinimumStandardCycle.Milliseconds() {
			continue
		}
		if periodMS > longest {
			longest = periodMS
		}
	}
	return longest
}

func newestObservationMS(observations []adviceObservation) int64 {
	var newest int64
	for _, observation := range observations {
		if observation.ObservedAtMS > newest {
			newest = observation.ObservedAtMS
		}
	}
	return newest
}

func newestObservationAll(cards []assemblyCard) int64 {
	var newest int64
	for _, card := range cards {
		if observed := newestObservationMS(card.observations); observed > newest {
			newest = observed
		}
	}
	return newest
}

func soonestReset(cards []assemblyCard) int64 {
	var soonest int64
	for _, card := range cards {
		for _, observation := range card.observations {
			if observation.ResetAtMS == nil {
				continue
			}
			reset := *observation.ResetAtMS
			if soonest == 0 || reset < soonest {
				soonest = reset
			}
		}
	}
	return soonest
}

func notInAdviceOf(byClass map[advice.Class][]assemblyCard) []adviceNotInCard {
	cards := make([]adviceNotInCard, 0)
	for _, class := range []advice.Class{advice.ClassPrimary, advice.ClassLabor} {
		for _, card := range byClass[class] {
			if len(card.observations) == 0 {
				cards = append(cards, adviceNotInCard{AuthIndex: card.AuthIndex, Reason: advice.NotInAdviceNoReading})
			}
		}
	}
	return cards
}

// ---- catalog view --------------------------------------------------------

func catalogView(stored []advice.CatalogEntry) []adviceCatalogDTO {
	byKey := map[string]advice.CatalogEntry{}
	for _, entry := range stored {
		byKey[entry.Provider+"/"+entry.PlanID] = entry
	}
	entries := make([]adviceCatalogDTO, 0)
	seen := map[string]bool{}
	for _, def := range advice.CatalogDefaults() {
		key := def.Provider + "/" + def.PlanID
		seen[key] = true
		row := byKey[key]
		entries = append(entries, adviceCatalogDTO{
			Provider:          def.Provider,
			PlanID:            def.PlanID,
			PlanName:          firstNonEmpty(row.PlanNameOverride, row.PlanName, def.PlanName),
			WindowKind:        firstNonEmpty(row.WindowKind, def.WindowKind),
			PeriodHours:       firstFloatPtr(row.PeriodHours, def.PeriodHours),
			OfficialPriceUSD:  firstFloatPtr(row.OfficialPriceUSD, def.OfficialPriceUSD),
			OfficialGrant:     firstFloatPtr(row.OfficialGrant, def.OfficialGrant),
			GrantUnit:         firstNonEmpty(row.GrantUnit, def.GrantUnit),
			GrantPeriodHours:  firstFloatPtr(row.GrantPeriodHours, def.GrantPeriodHours),
			OfficialSourceURL: firstNonEmpty(row.OfficialSourceURL, def.OfficialSourceURL),
			OfficialCheckedOn: firstNonEmpty(row.OfficialCheckedOn, def.OfficialCheckedOn),
			LargerTier:        row.LargerTier,
			RenewalAtMS:       row.RenewalAtMS,
			Ownership:         ownershipValue(row.Ownership),
			PlanNameOverride:  row.PlanNameOverride,
			TierOverride:      row.TierOverride,
			PriceStatus:       priceStatusValue(row.PriceStatus),
			VerifiedAtMS:      row.VerifiedAtMS,
		})
	}
	// A type the operator entered that the default table does not carry is still
	// listed: it is real, and hiding it would lose it.
	for key, row := range byKey {
		if seen[key] {
			continue
		}
		entries = append(entries, adviceCatalogDTO{
			Provider:          row.Provider,
			PlanID:            row.PlanID,
			PlanName:          firstNonEmpty(row.PlanNameOverride, row.PlanName),
			WindowKind:        row.WindowKind,
			PeriodHours:       row.PeriodHours,
			OfficialPriceUSD:  row.OfficialPriceUSD,
			OfficialGrant:     row.OfficialGrant,
			GrantUnit:         row.GrantUnit,
			GrantPeriodHours:  row.GrantPeriodHours,
			OfficialSourceURL: row.OfficialSourceURL,
			OfficialCheckedOn: row.OfficialCheckedOn,
			LargerTier:        row.LargerTier,
			RenewalAtMS:       row.RenewalAtMS,
			Ownership:         ownershipValue(row.Ownership),
			PlanNameOverride:  row.PlanNameOverride,
			TierOverride:      row.TierOverride,
			PriceStatus:       priceStatusValue(row.PriceStatus),
			VerifiedAtMS:      row.VerifiedAtMS,
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Provider != entries[j].Provider {
			return entries[i].Provider < entries[j].Provider
		}
		return entries[i].PlanID < entries[j].PlanID
	})
	return entries
}

func firstFloatPtr(values ...*float64) *float64 {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func ownershipValue(value advice.Ownership) string {
	if value == advice.OwnershipPersonal {
		return string(advice.OwnershipPersonal)
	}
	return string(advice.OwnershipCompany)
}

func priceStatusValue(value advice.PriceStatus) string {
	switch value {
	case advice.PriceManual, advice.PriceVerified:
		return string(value)
	default:
		return string(advice.PriceUnset)
	}
}

// usageCyclePoint is one recorded bucket of a card's usage, keyed by the bucket
// start instant. TotalTokens is the additive measure the demand compares.
type usageCyclePoint struct {
	AuthIndex   string
	StartMS     int64
	TotalTokens int64
}

// cyclesFromUsage folds one card's recorded buckets into complete cycles.
//
// A cycle is one whole bucket that has fully elapsed by now; buckets still
// running are dropped so a partial period is never counted as a complete one,
// which the readiness gate and the demand peak both depend on. Buckets are
// summed per start instant because a card can serve several models in one hour.
func cyclesFromUsage(points []usageCyclePoint, bucketMS, nowMS int64) []advice.CycleUsage {
	if bucketMS <= 0 {
		return nil
	}
	byBucket := map[int64]float64{}
	for _, point := range points {
		if point.StartMS < 0 || point.TotalTokens <= 0 {
			continue
		}
		byBucket[point.StartMS] += float64(point.TotalTokens)
	}
	cycles := make([]advice.CycleUsage, 0, len(byBucket))
	for start, amount := range byBucket {
		end := start + bucketMS
		if end > nowMS || amount <= 0 {
			continue
		}
		cycles = append(cycles, advice.CycleUsage{FromMS: start, ToMS: end, Amount: amount})
	}
	sort.Slice(cycles, func(i, j int) bool { return cycles[i].FromMS < cycles[j].FromMS })
	return cycles
}
