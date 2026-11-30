package managed

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"
)

// Manager runs the managed-lending pass on its own cadence. It is joined on
// shutdown, unlike the older account-automation loop: a write in flight updates
// the baseline and the ledger, and the database is closed right after Run returns.
type Manager struct {
	Service  *Service
	Interval time.Duration
	Logger   *slog.Logger
}

// Run reconciles the previous process's rows, then evaluates once immediately and
// every Interval until the context is cancelled. A deployment that forces the
// feature off still reconciles - that is how every managed provider reaches
// "paused" at startup - but never ticks.
func (m *Manager) Run(ctx context.Context) error {
	if m == nil || m.Service == nil {
		return nil
	}
	interval := m.Interval
	if interval <= 0 {
		interval = m.Service.Options().LoopInterval
	}
	logger := m.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if err := m.Service.Recover(ctx); err != nil {
		// A recovery failure means the process cannot tell which rows a previous
		// write left behind. Ticking anyway could write on top of an unreconciled
		// batch, so the loop fails closed until a restart reconciles it.
		logger.Error("managed lending recovery failed; the loop will not write", "error", err)
		return err
	}
	loopAllowed := m.Service.loopAllowed
	if loopAllowed {
		logger.Info("managed lending loop started", "interval", interval.String())
	}
	run := func() {
		if ctx.Err() != nil {
			return
		}
		m.tick(ctx, logger)
	}
	run()
	if !loopAllowed {
		<-ctx.Done()
		return nil
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			run()
		}
	}
}

// tick runs one pass behind a recover. A panic in the projection or a writer must
// stop hosting, not the console: the process keeps serving, a provider whose
// write was in flight is failed and announced, and the next tick still runs.
func (m *Manager) tick(ctx context.Context, logger *slog.Logger) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		logger.Error("managed lending pass panicked", "panic", recovered, "stack", string(debug.Stack()))
		if err := m.Service.failInterruptedPass(ctx); err != nil {
			logger.Error("managed lending could not fail the interrupted provider", "error", err)
		}
	}()
	m.Service.RunOnce(ctx)
}
