package lending

import "context"

// NotifyKind says why a message is worth sending.
type NotifyKind string

const (
	NotifyAdjusted NotifyKind = "adjusted" // the managed loop wrote a batch
	NotifyPaused   NotifyKind = "paused"   // a provider entered paused, whatever the cause
	NotifyFailed   NotifyKind = "failed"   // a provider entered failed: a write kept failing after the retries
)

// NotifyLevel is the operator's setting. The emitter always emits; the receiver filters.
type NotifyLevel string

const (
	NotifyLevelAll          NotifyLevel = "all"           // adjustments, pauses, failures
	NotifyLevelPauseFailure NotifyLevel = "pause_failure" // pauses and failures only
)

// NotifyCard is one credential in an event. Priorities are nil when unset (shown as 0).
type NotifyCard struct {
	Name        string // the primary display name the page shows
	OldPriority *int
	NewPriority *int
}

// NotifyEvent is one transition or one written batch of a managed provider.
type NotifyEvent struct {
	ID             string // unique and stable per transition or batch; the receiver dedupes on it
	Kind           NotifyKind
	Provider       string   // normalized provider, e.g. "codex"
	PoolLabels     []string // human labels of the pools involved, e.g. "codex · Plus"
	OccurredAtMS   int64
	Source         Source       // SourceAuto: the loop did it; SourceManual: an operator click did it
	ReasonCode     string       // stable code from contract §5.2 (paused, failed); "joined"-style codes for adjusted
	Cards          []NotifyCard // see the contract's card table
	NextEarliestMS *int64       // adjusted only
	ErrorCode      string       // failed only: the stable per-card result code of the final failure
	Retried        int          // failed only: how many automatic retries were made
	BatchID        string       // adjusted and failed: the batch involved
	DailyCount     int          // paused daily_limit only: adjustments that card already has today
	DailyLimit     int          // paused daily_limit only: the configured cap that stopped it
}

// Notifier receives events. Notify must return quickly (enqueue, do not send inline) and
// must never block or fail the managed loop: the caller logs the error and moves on.
type Notifier interface {
	Notify(ctx context.Context, event NotifyEvent) error
}

// NopNotifier is the default, so the loop runs without a receiver wired.
type NopNotifier struct{}

func (NopNotifier) Notify(context.Context, NotifyEvent) error { return nil }
