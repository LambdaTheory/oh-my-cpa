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

// NotifyCard is one credential in an event. Priorities are nil when unset.
type NotifyCard struct {
	Name        string
	OldPriority *int
	NewPriority *int
}

// NotifyEvent is one transition or one written batch of a managed provider.
type NotifyEvent struct {
	// ID is unique and stable per transition or batch; the receiver dedupes on it.
	ID           string
	Kind         NotifyKind
	Provider     string
	PoolLabels   []string
	OccurredAtMS int64
	Source       Source
	ReasonCode   string
	Cards        []NotifyCard
	// NextEarliestMS is set on adjusted events only.
	NextEarliestMS *int64
	// ErrorCode and Retried are set on failed events only.
	ErrorCode string
	Retried   int
	// BatchID is set on adjusted and failed events.
	BatchID string
}

// Notifier receives events. Notify must return quickly (enqueue, do not send
// inline) and must never block or fail the managed loop: the caller logs an error
// and moves on.
type Notifier interface {
	Notify(ctx context.Context, event NotifyEvent) error
}

// NopNotifier is the default, so the loop runs without a receiver wired.
type NopNotifier struct{}

// Notify discards the event.
func (NopNotifier) Notify(context.Context, NotifyEvent) error { return nil }
