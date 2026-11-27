// Package lending owns the cross-credential priority writes: the batch that
// applies one pool's recommendation, the snapshot that makes it revertible, and
// the value-level record that proves what changed.
//
// The package is deliberately outside the HTTP layer. A console request and the
// managed background loop share one engine, so the write lock, the pre-write
// check, the record-before-write rule and the readback have one implementation
// rather than two that drift.
package lending

import (
	"context"
	"errors"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

// Source is who triggered a write. The console has no operators beyond the
// session, so this is the only "who" the contract records.
type Source string

const (
	SourceManual Source = "manual"
	SourceAuto   Source = "auto"
)

// ManagedState is one provider's managed-loop state. S8 itself never enters the
// loop; S10 supplies the state and the engine uses it only to refuse a revert
// that would race a running loop.
type ManagedState string

const (
	ManagedNotManaged ManagedState = "not_managed"
	ManagedRunning    ManagedState = "running"
	ManagedIdle       ManagedState = "idle"
	ManagedPaused     ManagedState = "paused"
	ManagedFailed     ManagedState = "failed"
)

const (
	ActionWrite  = "write"
	ActionRevert = "revert"
)

// Batch results.
const (
	BatchRunning        = "running"
	BatchSuccess        = "success"
	BatchPartial        = "partial"
	BatchNothingWritten = "nothing_written"
)

// Per-card results. They are stable wire values; the console maps them to its
// own copy.
const (
	CardApplied              = "applied"
	CardSkippedChanged       = "skipped_changed"
	CardSkippedAdviceChanged = "skipped_advice_changed"
	CardSkippedNotEligible   = "skipped_not_eligible"
	CardRefused              = "refused"
	CardReadbackMismatch     = "readback_mismatch"
	CardRecordFailed         = "record_failed"
	CardNotAttempted         = "not_attempted"
)

// Revert preview results.
const (
	RevertRestore           = "restore"
	RevertSkippedChanged    = "skipped_changed"
	RevertAlreadyRestored   = "already_restored"
	RevertSkippedMissing    = "skipped_missing"
	RevertSkippedNotWritten = "skipped_not_written"
	RevertSkippedExpired    = "skipped_expired"
)

// Batch-level reasons a nothing-written batch reports.
const (
	ReasonAllChanged         = "all_changed"
	ReasonAdviceChanged      = "advice_changed"
	ReasonNoneEligible       = "none_eligible"
	ReasonAdviceUnavailable  = "advice_unavailable"
	ReasonGatewayUnavailable = "gateway_unavailable"
	ReasonRefused            = "refused"
	ReasonReadbackMismatch   = "readback_mismatch"
	ReasonRecordUnavailable  = "record_unavailable"
)

// Per-card error codes.
const (
	ErrorCPARejected       = "cpa_rejected"
	ErrorReadbackMismatch  = "readback_mismatch"
	ErrorRecordUnavailable = "record_unavailable"
	ErrorIdentityChanged   = "identity_changed"
	ErrorInterrupted       = "interrupted"
)

// Options are the PRD's illustrative numbers. The engine never reads the
// environment; internal/config parses the variables and passes this struct so a
// test can shrink every window to milliseconds.
type Options struct {
	RevertRetention   time.Duration
	SnapshotRetention time.Duration
	PoolInterval      time.Duration
	CardDailyLimit    int
	WriteRetry        int
	LoopInterval      time.Duration

	// Enabled reports whether lending may write at all right now. S10 implements
	// it from the settings table (web switch plus OMCPA_LENDING_ENABLED); a nil
	// func means enabled, so the write path stays usable before S10 lands.
	Enabled EnabledFunc
}

const (
	DefaultRevertRetention   = 168 * time.Hour
	DefaultSnapshotRetention = 720 * time.Hour
	DefaultPoolInterval      = time.Hour
	DefaultCardDailyLimit    = 3
	DefaultWriteRetry        = 1
	DefaultLoopInterval      = 30 * time.Second
)

func (o Options) withDefaults() Options {
	if o.RevertRetention <= 0 {
		o.RevertRetention = DefaultRevertRetention
	}
	if o.SnapshotRetention <= 0 {
		o.SnapshotRetention = DefaultSnapshotRetention
	}
	if o.PoolInterval <= 0 {
		o.PoolInterval = DefaultPoolInterval
	}
	if o.CardDailyLimit < 0 {
		o.CardDailyLimit = 0
	}
	if o.WriteRetry < 0 {
		o.WriteRetry = 0
	}
	if o.LoopInterval <= 0 {
		o.LoopInterval = DefaultLoopInterval
	}
	return o
}

// Gateway is the slice of the CPA client the engine may use. Restricting it here
// is what keeps the write path from growing a second field: the engine can read
// the roster and patch priority, and nothing else.
type Gateway interface {
	AuthFiles(context.Context) (management.AuthFilesResponse, error)
	PatchAuthFileFields(context.Context, string, map[string]any) (map[string]any, error)
}

// AdviceFunc returns the current advice from the same pure projection the page
// reads. The engine calls it inside the write window, so the number it writes is
// server-computed rather than the client's.
type AdviceFunc func(context.Context) (quota.LendingResult, error)

// EnabledFunc reports whether the feature may write at all right now, and the
// stable reason code when it may not. The engine checks it before taking the
// write lock, so a closed switch costs no lock and writes nothing.
// S10 supplies it from the settings table (web switch plus OMCPA_LENDING_ENABLED).
type EnabledFunc func(context.Context) (bool, string)

// AuditMeta carries the HTTP-only parts of an audit row. A background caller
// leaves them empty; the record still gets its time, action and values.
type AuditMeta struct {
	RequestID       string
	SourceSummary   string
	ClientRequestID string
}

// Session binds one engine call to a gateway, the advice computed from the same
// live roster, and (when a managed loop is wired) that loop's state.
type Session struct {
	Gateway Gateway
	Advice  AdviceFunc
	Audit   AuditMeta
	// ManagedState is nil when no managed loop is wired (S8). S10 supplies it;
	// Revert and PreviewRevert refuse running/idle before taking the write lock.
	ManagedState func(context.Context, string) (ManagedState, error)
}

// Gate is the global management write window. The engine takes it once for the
// whole batch; a caller that cannot enter gets ErrWriteBusy and nothing is read
// or written.
type Gate interface {
	Acquire(context.Context) error
	Release()
}

// ApplyCard is one row from the confirmation sheet.
type ApplyCard struct {
	AuthIndex       string
	Name            string
	CurrentPriority *int
	TargetPriority  int
}

type ApplyRequest struct {
	PoolID string
	Cards  []ApplyCard
	Source Source
	Reason string
}

type Counts struct {
	Requested    int `json:"requested"`
	Applied      int `json:"applied"`
	Failed       int `json:"failed"`
	Skipped      int `json:"skipped"`
	NotAttempted int `json:"not_attempted"`
}

type ApplyCardResult struct {
	AuthIndex      string
	Name           string
	DisplayName    string
	Status         string
	OldPriority    *int
	TargetPriority int
	NewPriority    *int
	ErrorCode      string
	Message        string
}

type RevertInfo struct {
	Available   bool
	BatchID     string
	ExpiresAtMS int64
}

type ApplyResult struct {
	BatchID         string
	RevertOfBatchID string
	PoolID          string
	Provider        string
	Source          Source
	Result          string
	ReasonCode      string
	Counts          Counts
	Cards           []ApplyCardResult
	Revert          *RevertInfo
	Warnings        []string
}

type RevertPreviewCard struct {
	AuthIndex       string
	Name            string
	DisplayName     string
	Status          string
	CurrentPriority *int
	RestorePriority int
	Message         string
}

type RevertPreview struct {
	BatchID         string
	PoolID          string
	Provider        string
	ExpiresAtMS     int64
	Expired         bool
	RestorableCount int
	Cards           []RevertPreviewCard
}

// Batch, Snapshot, Adjustment and Baseline are the persisted shapes. The
// repository converts them to and from its own rows, so the engine never sees
// SQL and the repository never imports this package's behaviour.
type Batch struct {
	ID                string
	PoolID            string
	Provider          string
	PlanType          string
	Source            Source
	Action            string
	Reason            string
	Result            string
	ReasonCode        string
	RevertOfBatchID   string
	RequestedCount    int
	AppliedCount      int
	FailedCount       int
	SkippedCount      int
	NotAttemptedCount int
	CreatedAtMS       int64
	CompletedAtMS     *int64
	RevertExpiresAtMS int64
}

type BatchSummary struct {
	Result       string
	ReasonCode   string
	Applied      int
	Failed       int
	Skipped      int
	NotAttempted int
}

type Snapshot struct {
	BatchID     string
	AuthIndex   string
	Name        string
	DisplayName string
	OldPriority *int
	NewPriority int
	Written     bool
}

type Adjustment struct {
	ID            int64
	BatchID       string
	OccurredAtMS  int64
	CompletedAtMS *int64
	Source        Source
	Action        string
	PoolID        string
	Provider      string
	AuthIndex     string
	Name          string
	DisplayName   string
	OldPriority   *int
	NewPriority   int
	Reason        string
	Result        string
	ErrorCode     string
}

type AdjustmentQuery struct {
	Limit    int
	Cursor   string
	Source   Source
	Provider string
	PoolID   string
}

type AdjustmentPage struct {
	Items      []Adjustment
	NextCursor string
}

type Baseline struct {
	AuthIndex   string
	Name        string
	Provider    string
	Priority    int
	Source      Source
	BatchID     string
	UpdatedAtMS int64
}

// Store is the persistence the engine needs. Implemented by
// *repository.Repository through the adapter in internal/api.
type Store interface {
	CreateBatch(context.Context, Batch, []Snapshot) error
	CompleteBatch(context.Context, string, BatchSummary, int64) error
	Batch(context.Context, string) (Batch, error)
	Snapshots(context.Context, string) ([]Snapshot, error)
	MarkSnapshotWritten(context.Context, string, string) error
	BeginAdjustment(context.Context, Adjustment, AuditMeta) (int64, error)
	CompleteAdjustment(context.Context, int64, string, string, AuditMeta, int64) error
	LatestRevertableBatch(context.Context, string, int64) (*Batch, error)
	Adjustments(context.Context, AdjustmentQuery) (AdjustmentPage, error)
	UpsertBaseline(context.Context, Baseline) error
	Baseline(context.Context, string) (Baseline, bool, error)
	LastAdjustmentAt(context.Context, string) (*int64, error)
	AdjustmentCounts(context.Context, []string, int64) (map[string]int, error)
	DeleteBatchesBefore(context.Context, int64) (int64, error)
}

var (
	ErrNotImplemented    = errors.New("lending: not implemented")
	ErrInvalidRequest    = errors.New("lending: invalid request")
	ErrWriteBusy         = errors.New("lending write busy")
	ErrPoolBusy          = errors.New("lending batch already running for this pool")
	ErrBatchNotFound     = errors.New("lending batch not found")
	ErrRevertExpired     = errors.New("lending revert expired")
	ErrRevertNotAllowed  = errors.New("lending batch cannot be reverted")
	ErrRecordUnavailable = errors.New("lending record unavailable")
	ErrLendingDisabled   = errors.New("lending is disabled")
	ErrManagedActive     = errors.New("lending managed loop is active; pause it before reverting")
)

// PoolBusyError names the batch that already holds the pool.
type PoolBusyError struct {
	PoolID        string
	ActiveBatchID string
}

func (e *PoolBusyError) Error() string { return "lending batch already running for pool " + e.PoolID }
func (e *PoolBusyError) Unwrap() error { return ErrPoolBusy }

// ManagedActiveError names the provider and state that blocked a revert, so the
// console can point at the loop to pause.
type ManagedActiveError struct {
	Provider string
	State    ManagedState
}

func (e *ManagedActiveError) Error() string {
	return "lending managed loop is active for " + e.Provider
}
func (e *ManagedActiveError) Unwrap() error { return ErrManagedActive }
