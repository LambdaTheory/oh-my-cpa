package api

import (
	"context"
	"errors"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// lendingWriteGate adapts the console's one global provider-write permit to the
// engine's Gate. The engine takes it once per batch, so a lending write and any
// other whole-list configuration write cannot interleave.
type lendingWriteGate struct {
	gate *providerWriteGate
}

func (g lendingWriteGate) Acquire(ctx context.Context) error {
	if err := g.gate.acquire(ctx); err != nil {
		if errors.Is(err, errProviderWriteBusy) {
			return lending.ErrWriteBusy
		}
		return err
	}
	return nil
}

func (g lendingWriteGate) Release() { g.gate.release() }

// BuildLendingEngine wires the write engine to the console's shared write gate
// and this handler's clock, so the demonstration and the HTTP tests see the same
// anchored time as every other read.
func (h *Handler) BuildLendingEngine() *lending.Engine {
	options := lending.Options{
		RevertRetention:   h.cfg.Lending.RevertRetention,
		SnapshotRetention: h.cfg.Lending.SnapshotRetention,
		PoolInterval:      h.cfg.Lending.PoolInterval,
		CardDailyLimit:    h.cfg.Lending.CardDailyLimit,
		WriteRetry:        h.cfg.Lending.WriteRetry,
		LoopInterval:      h.cfg.Lending.LoopInterval,
		Enabled:           h.lendingEnabled,
	}
	return lending.New(lendingStore{repo: h.repo}, lendingWriteGate{gate: &h.providerWrites}, h.now, options)
}

// lendingEnabled resolves the deployment-side half of the master switch. The
// PRD ships the feature off: an unset OMCPA_LENDING_ENABLED means the web switch
// is the only way on, and S10 replaces this with the settings table that reads
// it. Until then the safe reading is "off unless the deployment forces it on".
func (h *Handler) lendingEnabled(context.Context) (bool, string) {
	if h.cfg.Lending.Enabled == nil {
		return false, "master_switch_off"
	}
	if *h.cfg.Lending.Enabled {
		return true, ""
	}
	return false, "master_switch_off"
}
