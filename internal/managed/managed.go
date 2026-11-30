// Package managed runs the console's "join managed hosting" feature: it keeps the
// priority of every credential under a provider at the value the lending projection
// recommends, and stops on its own when anything about the stored state disagrees
// with what it last wrote.
//
// The loop never decides the numbers. It reads the same quota.ProjectLendingAdvice
// projection the lending page reads, and hands the pool to the write engine, which
// re-checks the target against a fresh projection inside the write window. This
// package owns only the decision to write, the safety rails around it, and the
// persisted state the console shows.
package managed

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

// Provider states. stateExecuting is persisted only while one write is in flight;
// it is never reported, and startup turns a leftover one into paused because the
// kernel cannot know how far the interrupted batch got.
const (
	StateNotManaged = "not_managed"
	StateRunning    = "running"
	StateIdle       = "idle"
	StatePaused     = "paused"
	StateFailed     = "failed"
	stateExecuting  = "executing"
)

// Reason codes are stable: the console translates them and never parses Reason.
const (
	ReasonNone                = ""
	ReasonNoAdvice            = "no_advice"
	ReasonReadingStale        = "reading_stale"
	ReasonPoolTooSmall        = "pool_too_small"
	ReasonAwaitingNextReading = "awaiting_next_reading"
	ReasonPoolInterval        = "pool_interval"
	ReasonWriteBusy           = "write_busy"
	ReasonManualChange        = "manual_priority_change"
	ReasonOperatorPaused      = "operator_paused"
	ReasonOperatorPauseAll    = "operator_pause_all"
	ReasonMasterSwitchOff     = "master_switch_off"
	ReasonWriteFailed         = "write_failed"
	ReasonDailyLimit          = "daily_limit"
	ReasonRestartUnverified   = "restart_unverified"
	ReasonJoined              = "joined"
	ReasonAdjusted            = "adjusted"
)

// Batch reasons the write engine reports that the loop must classify. They mirror
// the engine's contract values; the adapter passes them through unchanged.
const (
	ReasonGatewayUnavailable = "gateway_unavailable"
	ReasonRecordUnavailable  = "record_unavailable"
	ReasonAdviceUnavailable  = "advice_unavailable"
)

// The closed set of error codes the status bar and Feishu events word. The engine's
// per-card codes are an internal vocabulary (cpa_rejected, write_unknown,
// identity_changed, interrupted); cardFailureCode folds every one of them onto these
// names, so a surface never receives a code it has no sentence for.
const (
	ErrorCodeRefused            = lending.CardRefused
	ErrorCodeReadbackMismatch   = lending.CardReadbackMismatch
	ErrorCodeUnknown            = lending.CardUnknown
	ErrorCodeRecordUnavailable  = lending.ErrorRecordUnavailable
	ErrorCodeGatewayUnavailable = lending.ReasonGatewayUnavailable
	ErrorCodeNeedsReview        = lending.BatchNeedsReview
	// ErrorCodeInternalError is the loop's own panic, which is a stopped loop rather
	// than an uncertain write result.
	ErrorCodeInternalError = "internal_error"
)

// Errors the HTTP layer maps onto the contract's stable codes.
var (
	ErrDisabled              = errors.New("lending_disabled")
	ErrEnvForced             = errors.New("lending_env_forced")
	ErrNotManaged            = errors.New("lending_not_managed")
	ErrAlreadyManaged        = errors.New("lending_already_managed")
	ErrProviderNotManageable = errors.New("lending_provider_not_manageable")
	ErrEngineUnavailable     = errors.New("lending_engine_unavailable")
	ErrAdviceUnavailable     = errors.New("lending_advice_unavailable")
	ErrInvalidSettings       = errors.New("invalid_request")
	// ErrWriteBusy is what a writer returns when another management write holds the
	// global gate. It is a "try later", never a failure of this feature.
	ErrWriteBusy = errors.New("write_busy")
)

// Options are the guard rails. Defaults match the contract; every one is injectable
// so a test can compress days into milliseconds.
type Options struct {
	// PoolInterval is the minimum time between two automatic writes of one pool.
	PoolInterval time.Duration
	// CardDailyLimit caps how often one card may be adjusted per calendar day; 0
	// means no cap.
	CardDailyLimit int
	// WriteRetry is how many extra attempts follow a failed write in the same pass.
	WriteRetry int
	// LoopInterval is the background pass cadence.
	LoopInterval time.Duration
	// ReadingInterval is how often a quota reading is expected to refresh. The
	// status bar's "next earliest" is never sooner than one of these from now.
	ReadingInterval time.Duration
}

// DefaultOptions returns the documented defaults.
func DefaultOptions() Options {
	return Options{
		PoolInterval:    time.Hour,
		CardDailyLimit:  3,
		WriteRetry:      1,
		LoopInterval:    30 * time.Second,
		ReadingInterval: 30 * time.Minute,
	}
}

func (o Options) normalized() Options {
	defaults := DefaultOptions()
	if o.PoolInterval <= 0 {
		o.PoolInterval = defaults.PoolInterval
	}
	if o.CardDailyLimit < 0 {
		o.CardDailyLimit = 0
	}
	if o.WriteRetry < 0 {
		o.WriteRetry = 0
	}
	if o.LoopInterval <= 0 {
		o.LoopInterval = defaults.LoopInterval
	}
	if o.ReadingInterval <= 0 {
		o.ReadingInterval = defaults.ReadingInterval
	}
	return o
}

// ReasonValues carries the numbers a translated reason needs. Keeping them separate
// from Reason lets the console compose the sentence in the viewer's language.
type ReasonValues struct {
	CardName        string `json:"card_name,omitempty"`
	AuthIndex       string `json:"auth_index,omitempty"`
	CurrentPriority *int   `json:"current_priority,omitempty"`
	LastSetPriority *int   `json:"last_set_priority,omitempty"`
	TargetPriority  *int   `json:"target_priority,omitempty"`
	DailyCount      int    `json:"daily_count,omitempty"`
	// DailyLimit is the cap that stopped the card, as configured when the pause
	// happened. The console and Feishu print it with the count so the sentence
	// names the limit the operator actually has, not this build's default.
	DailyLimit int    `json:"daily_limit,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`
}

// AdjustmentCard is one card's old -> new in the last adjustment summary.
type AdjustmentCard struct {
	AuthIndex   string `json:"auth_index"`
	Name        string `json:"name"`
	OldPriority *int   `json:"old_priority"`
	NewPriority int    `json:"new_priority"`
}

// Adjustment is the last automatic or join-time write, as the status bar shows it.
type Adjustment struct {
	OccurredAtMS int64            `json:"occurred_at_ms"`
	BatchID      string           `json:"batch_id"`
	Source       lending.Source   `json:"source"`
	Reason       string           `json:"reason"`
	Cards        []AdjustmentCard `json:"cards"`
}

// ProviderState is the persisted row for one managed provider.
type ProviderState struct {
	Provider          string
	State             string
	ReasonCode        string
	Reason            string
	ReasonValues      ReasonValues
	SinceMS           int64
	LastAdjustment    *Adjustment
	NextEarliestMS    *int64
	DailyLimitReached bool
	// Rebaseline is set by resume: the next pass adopts the current values as the
	// starting point instead of treating them as someone else's edit.
	Rebaseline  bool
	UpdatedAtMS int64
}

// ProviderStatus is the projection the console reads. State has stateExecuting
// folded into running.
type ProviderStatus struct {
	Provider          string       `json:"provider"`
	State             string       `json:"state"`
	ReasonCode        string       `json:"reason_code"`
	Reason            string       `json:"reason"`
	ReasonValues      ReasonValues `json:"reason_values"`
	SinceMS           int64        `json:"since_ms"`
	LastAdjustment    *Adjustment  `json:"last_adjustment"`
	NextEarliestMS    *int64       `json:"next_earliest_ms"`
	DailyLimitReached bool         `json:"daily_limit_reached"`
}

// PoolState is the per-pool write history the guard rails need.
type PoolState struct {
	PoolID             string
	Provider           string
	LastAdjustmentAtMS *int64
	LastBatchID        string
	UpdatedAtMS        int64
}

// ProposalCard is one card as first observed in a change, plus the reading instant
// that observation came from.
type ProposalCard struct {
	AuthIndex    string `json:"auth_index"`
	Name         string `json:"name"`
	Current      *int   `json:"current"`
	Target       int    `json:"target"`
	ObservedAtMS int64  `json:"observed_at_ms"`
}

// Proposal is the pending "changed once; wait for the next reading" decision.
type Proposal struct {
	PoolID   string
	Provider string
	Cards    []ProposalCard
	// Confirmed records that a newer reading already agreed with this target. A
	// transient write-busy answer then retries on the next pass instead of waiting
	// for yet another reading that may be half an hour away.
	Confirmed   bool
	CreatedAtMS int64
	UpdatedAtMS int64
}

// Settings is the single stored settings row.
type Settings struct {
	WebEnabled        bool
	NotificationLevel string
	UpdatedAtMS       int64
}

// SettingsUpdate carries only the fields the caller named.
type SettingsUpdate struct {
	Enabled           *bool
	NotificationLevel *string
}

// SettingsView is the resolved settings read.
type SettingsView struct {
	Enabled           bool   `json:"enabled"`
	EnabledSource     string `json:"enabled_source"`
	WebEnabled        bool   `json:"web_enabled"`
	NotificationLevel string `json:"notification_level"`
}

// Baseline is OMC's last successful value for one card. The write engine owns the
// rows; this package reads them to detect an edit it did not make.
type Baseline struct {
	AuthIndex   string
	Name        string
	Provider    string
	Priority    int
	Source      lending.Source
	BatchID     string
	UpdatedAtMS int64
}

// WriteCard is one card handed to the write engine.
type WriteCard struct {
	AuthIndex       string `json:"auth_index"`
	Name            string `json:"name"`
	CurrentPriority *int   `json:"current_priority"`
	TargetPriority  int    `json:"target_priority"`
}

// WriteRequest is one pool's write, already reduced to the cards that need a change.
type WriteRequest struct {
	PoolID   string         `json:"pool_id"`
	Provider string         `json:"provider"`
	Source   lending.Source `json:"source"`
	Reason   string         `json:"reason"`
	Cards    []WriteCard    `json:"cards"`
}

// Card status values are the write engine's own vocabulary. The loop aliases the
// lending constants rather than repeating the strings, so the two cannot drift.
const (
	CardApplied            = lending.CardApplied
	CardAlreadyApplied     = lending.CardAlreadyApplied
	CardSkippedChanged     = lending.CardSkippedChanged
	CardSkippedAdvice      = lending.CardSkippedAdviceChanged
	CardSkippedNotEligible = lending.CardSkippedNotEligible
	CardRefused            = lending.CardRefused
	CardReadbackMismatch   = lending.CardReadbackMismatch
	CardRecordFailed       = lending.CardRecordFailed
	CardUnknown            = lending.CardUnknown
	CardNotAttempted       = lending.CardNotAttempted
)

// Batch result values, likewise owned by the engine.
const (
	WriteSuccess        = lending.BatchSuccess
	WritePartial        = lending.BatchPartial
	WriteNothingWritten = lending.BatchNothingWritten
	WriteNeedsReview    = lending.BatchNeedsReview
)

// WriteCardResult is one card's outcome from the engine.
type WriteCardResult struct {
	AuthIndex string `json:"auth_index"`
	Name      string `json:"name"`
	// DisplayName is the card's page name. Events and the status bar show it, so a
	// notification and the console never name the same card differently.
	DisplayName    string `json:"display_name,omitempty"`
	Status         string `json:"status"`
	OldPriority    *int   `json:"old_priority"`
	TargetPriority int    `json:"target_priority"`
	NewPriority    *int   `json:"new_priority"`
	ErrorCode      string `json:"error_code"`
	Message        string `json:"message"`
}

// WriteResult is one pool batch as the engine reports it.
type WriteResult struct {
	BatchID    string            `json:"batch_id"`
	Result     string            `json:"result"`
	ReasonCode string            `json:"reason_code"`
	Busy       bool              `json:"busy"`
	Cards      []WriteCardResult `json:"cards"`
	// Revert is where the batch can still be undone, when it can.
	Revert *RevertInfo `json:"revert,omitempty"`
}

// WriteCounts is the batch's counts, derived from the cards so the two cannot drift.
type WriteCounts struct {
	Requested    int `json:"requested"`
	Applied      int `json:"applied"`
	Failed       int `json:"failed"`
	Skipped      int `json:"skipped"`
	NotAttempted int `json:"not_attempted"`
}

// Counts derives the batch counts from the card statuses and folds them the way
// the engine does, so the join response and a single-batch response agree:
// already_applied is effective, unknown is a failure, and only the three skip
// statuses count as skipped.
func (r WriteResult) Counts() WriteCounts {
	counts := WriteCounts{Requested: len(r.Cards)}
	for _, card := range r.Cards {
		switch card.Status {
		case CardApplied, CardAlreadyApplied:
			counts.Applied++
		case CardRefused, CardReadbackMismatch, CardRecordFailed, CardUnknown:
			counts.Failed++
		case CardSkippedChanged, CardSkippedAdvice, CardSkippedNotEligible:
			counts.Skipped++
		case CardNotAttempted:
			counts.NotAttempted++
		}
	}
	return counts
}

// PoolApply is the join response's per-pool write result.
type PoolApply struct {
	PoolID     string            `json:"pool_id"`
	Provider   string            `json:"provider"`
	Source     lending.Source    `json:"source"`
	BatchID    string            `json:"batch_id"`
	Result     string            `json:"result"`
	ReasonCode string            `json:"reason_code,omitempty"`
	Counts     WriteCounts       `json:"counts"`
	Cards      []WriteCardResult `json:"cards"`
	// Revert points at the batch just written, when it can still be undone. It is
	// the same shape the single-pool batch response carries.
	Revert *RevertInfo `json:"revert,omitempty"`
}

// RevertInfo is the batch a revert would restore.
type RevertInfo struct {
	Available   bool   `json:"available"`
	BatchID     string `json:"batch_id"`
	ExpiresAtMS int64  `json:"expires_at_ms"`
}

// JoinCard is the confirmation sheet's per-card line. The values are advisory: the
// server re-derives every target from its own projection, and the engine re-checks
// them again inside the write window.
type JoinCard struct {
	PoolID          string `json:"pool_id"`
	AuthIndex       string `json:"auth_index"`
	Name            string `json:"name"`
	CurrentPriority *int   `json:"current_priority"`
	TargetPriority  int    `json:"target_priority"`
}

// JoinRequest is the join confirmation body: the cards the operator confirmed.
type JoinRequest struct {
	Cards []JoinCard `json:"cards"`
}

// JoinResult is the join response.
type JoinResult struct {
	Managed ProviderStatus `json:"managed"`
	Applies []PoolApply    `json:"applies"`
}

// Writer is the seam to the write engine (S1's internal/lending). This package
// never builds a PATCH itself: it decides which pool to write and hands over the
// cards, and the engine owns the write window, the read-back and the ledger.
type Writer interface {
	ApplyPool(ctx context.Context, request WriteRequest) (WriteResult, error)
	// LastSet is the "value OMC set last" baseline the engine owns; absent means
	// OMC never wrote that card.
	LastSet(ctx context.Context, authIndex string) (int, bool, error)
	// RecoverInterrupted closes a batch the previous process left running, so its
	// written cards stay revertible and the record says interrupted.
	RecoverInterrupted(ctx context.Context) (int, error)
}

// AdviceFunc is the same quota.ProjectLendingAdvice projection the page reads.
type AdviceFunc func(ctx context.Context) (quota.LendingResult, error)

// AuditFunc records a state transition on the operator audit trail.
type AuditFunc func(ctx context.Context, action, result, targetID string, details map[string]any)

// Store is the persistence seam. The repository implements it; tests use an
// in-memory fake, so every guard rail is exercised without a database.
type Store interface {
	ListManagedProviders(ctx context.Context) ([]ProviderState, error)
	GetManagedProvider(ctx context.Context, provider string) (ProviderState, bool, error)
	SaveManagedProvider(ctx context.Context, state ProviderState) error
	RemoveManagedProvider(ctx context.Context, provider string) error

	GetManagedPool(ctx context.Context, poolID string) (PoolState, bool, error)
	SaveManagedPool(ctx context.Context, state PoolState) error

	GetManagedProposal(ctx context.Context, poolID string) (Proposal, bool, error)
	SaveManagedProposal(ctx context.Context, proposal Proposal) error
	DeleteManagedProposal(ctx context.Context, poolID string) error
	DeleteManagedProposals(ctx context.Context, provider string) error

	GetManagedSettings(ctx context.Context) (Settings, error)
	SaveManagedSettings(ctx context.Context, settings Settings) error

	ListPriorityBaselines(ctx context.Context, authIndexes []string) (map[string]Baseline, error)
	UpsertPriorityBaseline(ctx context.Context, baseline Baseline) error

	CardDailyCounts(ctx context.Context, authIndexes []string, day string) (map[string]int, error)
	IncrementCardDailyCount(ctx context.Context, authIndex, day string, nowMS int64) (int, error)

	// LastLendingAdjustmentAt is the pool's most recent successful write, from
	// any source. The pool interval reads it so a manual adjustment or a revert
	// also spaces out the loop's next write.
	LastLendingAdjustmentAt(ctx context.Context, poolID string) (*int64, error)
}

// Deps builds a Service. Clock, location and writer are all injectable.
type Deps struct {
	Store    Store
	Writer   Writer
	Notifier lending.Notifier
	Audit    AuditFunc
	Advice   AdviceFunc
	Now      func() time.Time
	// Location resolves the calendar day used by the per-card daily cap.
	Location func() *time.Location
	// Enabled resolves the deployment-side switch against the stored web switch.
	Enabled func(webEnabled bool) bool
	// EnabledSource names where the effective switch came from.
	EnabledSource func(webEnabled bool) string
	// LoopAllowed is false when the deployment forces the feature off.
	LoopAllowed bool
	Options     Options
	Logger      *slog.Logger
}

// DeploymentSwitch folds the deployment-side tristate into the effective master
// switch: an unset OMCPA_LENDING_ENABLED leaves the stored web switch in charge,
// and a set value overrides it. The application wiring and the assembly test call
// this one function, so the default and the wiring cannot drift apart.
func DeploymentSwitch(deployment *bool) func(bool) bool {
	return func(webEnabled bool) bool {
		if deployment != nil {
			return *deployment
		}
		return webEnabled
	}
}

// DeploymentSource names where the effective switch came from.
func DeploymentSource(deployment *bool) func(bool) string {
	return func(bool) string {
		if deployment == nil {
			return "web"
		}
		if *deployment {
			return "env_force_on"
		}
		return "env_force_off"
	}
}
