package lending

import (
	"context"
	"sync"
	"time"
)

// Engine owns the batch guard and the shared write window. One instance is used
// by the console routes and by the managed loop, so a console batch and a
// background pass cannot run at the same time.
type Engine struct {
	store   Store
	gate    Gate
	now     func() time.Time
	options Options

	mu          sync.Mutex
	activePools map[string]string
}

func New(store Store, gate Gate, now func() time.Time, options Options) *Engine {
	if now == nil {
		now = time.Now
	}
	return &Engine{
		store:       store,
		gate:        gate,
		now:         now,
		options:     options.withDefaults(),
		activePools: make(map[string]string),
	}
}

// Options returns the effective options, including defaults filled in. A
// background loop reads its tick from here so tests can shrink it.
func (e *Engine) Options() Options { return e.options }

// Apply writes one pool's recommendation. See the package contract for the
// per-card statuses.
func (e *Engine) Apply(context.Context, Session, ApplyRequest) (ApplyResult, error) {
	return ApplyResult{}, ErrNotImplemented
}

// PreviewRevert reports what a revert would restore and what it would leave
// untouched.
func (e *Engine) PreviewRevert(context.Context, Session, string) (RevertPreview, error) {
	return RevertPreview{}, ErrNotImplemented
}

// Revert restores the cards a batch wrote, skipping any card changed since.
func (e *Engine) Revert(context.Context, Session, string) (ApplyResult, error) {
	return ApplyResult{}, ErrNotImplemented
}

// Adjustments pages the value-level records.
func (e *Engine) Adjustments(ctx context.Context, query AdjustmentQuery) (AdjustmentPage, error) {
	return e.store.Adjustments(ctx, query)
}

// LatestRevertableBatch returns the most recent manual batch for a pool whose
// revert window has not expired.
func (e *Engine) LatestRevertableBatch(ctx context.Context, poolID string) (*Batch, error) {
	return e.store.LatestRevertableBatch(ctx, poolID, e.now().UnixMilli())
}

// LastSet is the "last value OMC set" baseline S10 reads to detect a manual
// change.
func (e *Engine) LastSet(ctx context.Context, authIndex string) (Baseline, bool, error) {
	return e.store.Baseline(ctx, authIndex)
}

// LastAdjustmentAt is the most recent successful write to a pool, used by the
// managed loop's interval guard.
func (e *Engine) LastAdjustmentAt(ctx context.Context, poolID string) (*int64, error) {
	return e.store.LastAdjustmentAt(ctx, poolID)
}

// CardAdjustmentCounts counts today's automatic writes per card, for the daily
// protection line.
func (e *Engine) CardAdjustmentCounts(ctx context.Context, authIndexes []string, sinceMS int64) (map[string]int, error) {
	return e.store.AdjustmentCounts(ctx, authIndexes, sinceMS)
}

// PruneBatches deletes batch rows and their snapshots older than beforeMS. The
// value-level records and the audit trail are never touched.
func (e *Engine) PruneBatches(ctx context.Context, beforeMS int64) (int64, error) {
	return e.store.DeleteBatchesBefore(ctx, beforeMS)
}

func (e *Engine) beginPool(poolID, batchID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if active, ok := e.activePools[poolID]; ok {
		return &PoolBusyError{PoolID: poolID, ActiveBatchID: active}
	}
	e.activePools[poolID] = batchID
	return nil
}

func (e *Engine) endPool(poolID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.activePools, poolID)
}
