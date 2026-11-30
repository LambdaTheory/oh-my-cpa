package api

import (
	"context"
	"errors"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
)

// managedLendingWriter is the managed loop's seam to the write engine. The loop
// decides which pool is due; the engine re-derives every target inside the write
// window, writes, reads back and owns the baseline. Nothing here patches CPA.
type managedLendingWriter struct {
	engine       *lending.Engine
	gateway      func(context.Context) (lending.Gateway, error)
	advice       lending.AdviceFunc
	managedState func(context.Context, string) (lending.ManagedState, error)
}

// BuildManagedWriter wires the background loop to the same engine instance the
// console routes use, so a loop pass and an operator batch share one write window.
func (h *Handler) BuildManagedWriter(engine *lending.Engine) managed.Writer {
	return managedLendingWriter{
		engine:       engine,
		gateway:      h.backgroundGateway,
		advice:       h.LendingAdvice,
		managedState: h.lendingManagedState,
	}
}

// backgroundGateway builds the CPA client a pass writes with. The loop has no
// request, so it resolves the default instance the same way and carries none of
// the console session's identity.
func (h *Handler) backgroundGateway(ctx context.Context) (lending.Gateway, error) {
	instance, err := h.repo.GetInstance(ctx, defaultInstanceID())
	if err != nil {
		return nil, err
	}
	client, err := h.clientForInstance(ctx, instance)
	if err != nil {
		return nil, err
	}
	return lendingGateway{client: client}, nil
}

func (w managedLendingWriter) ApplyPool(ctx context.Context, request managed.WriteRequest) (managed.WriteResult, error) {
	gateway, err := w.gateway(ctx)
	if err != nil {
		return managed.WriteResult{}, err
	}
	cards := make([]lending.ApplyCard, 0, len(request.Cards))
	for _, card := range request.Cards {
		cards = append(cards, lending.ApplyCard{
			AuthIndex:       card.AuthIndex,
			Name:            card.Name,
			CurrentPriority: card.CurrentPriority,
			TargetPriority:  card.TargetPriority,
		})
	}
	source := request.Source
	if source == "" {
		source = lending.SourceAuto
	}
	result, err := w.engine.Apply(ctx, lending.Session{
		Gateway:      gateway,
		Advice:       w.advice,
		ManagedState: w.managedState,
	}, lending.ApplyRequest{
		PoolID: request.PoolID,
		Cards:  cards,
		Source: source,
		Reason: request.Reason,
	})
	if err != nil {
		// A busy window is a wait, not a failure: the loop keeps its state and
		// tries again on the next pass.
		if isLendingBusy(err) {
			return managed.WriteResult{Busy: true, ReasonCode: "write_busy"}, nil
		}
		return managed.WriteResult{}, err
	}
	out := managed.WriteResult{
		BatchID:    result.BatchID,
		Result:     result.Result,
		ReasonCode: result.ReasonCode,
	}
	if result.Revert != nil {
		out.Revert = &managed.RevertInfo{
			Available:   result.Revert.Available,
			BatchID:     result.Revert.BatchID,
			ExpiresAtMS: result.Revert.ExpiresAtMS,
		}
	}
	out.Cards = make([]managed.WriteCardResult, 0, len(result.Cards))
	for _, card := range result.Cards {
		// Card status names are shared vocabulary between the engine and the loop;
		// the constants in both packages carry the same strings.
		out.Cards = append(out.Cards, managed.WriteCardResult{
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
	return out, nil
}

// LastSet reads the "value OMC set last" baseline the engine owns. Absent means
// OMC never wrote this card, so there is nothing to compare against.
func (w managedLendingWriter) LastSet(ctx context.Context, authIndex string) (int, bool, error) {
	baseline, ok, err := w.engine.LastSet(ctx, authIndex)
	if err != nil || !ok {
		return 0, false, err
	}
	return baseline.Priority, true, nil
}

// RecoverInterrupted closes a batch the previous process left running, so the
// engine's own record says interrupted and its written cards stay revertible.
func (w managedLendingWriter) RecoverInterrupted(ctx context.Context) (int, error) {
	return w.engine.RecoverInterrupted(ctx)
}

func isLendingBusy(err error) bool {
	if errors.Is(err, lending.ErrWriteBusy) {
		return true
	}
	var poolBusy *lending.PoolBusyError
	return errors.As(err, &poolBusy)
}

// lendingWriteEnabled is the one master-switch answer the engine, the managed
// routes and the loop share: the settings table plus OMCPA_LENDING_ENABLED. A
// read failure closes the switch, so a broken settings row can never write.
func (h *Handler) lendingWriteEnabled(ctx context.Context) (bool, string) {
	if h.managed == nil {
		return false, "master_switch_off"
	}
	enabled, source, err := h.managed.WriteEnabled(ctx)
	if err != nil {
		h.logger.Warn("lending settings read failed; refusing to write", "error", err)
		return false, "settings_unavailable"
	}
	return enabled, source
}

// lendingManagedState lets the engine refuse a revert that would race the loop.
func (h *Handler) lendingManagedState(ctx context.Context, provider string) (lending.ManagedState, error) {
	if h.managed == nil {
		return lending.ManagedNotManaged, nil
	}
	return h.managed.ManagedState(ctx, provider)
}
