package managed

import (
	"context"
	"errors"
	"fmt"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

// Join hands one provider to the loop. The confirmation sheet's cards are written
// first through the same engine and in the same order as the page's one-pool
// button, and management only starts when every batch came back applied. The
// engine re-checks each line against a fresh projection, so a stale number is
// skipped rather than replaced. A partial configure leaves the written values in
// place, does not start management, and returns the per-pool results so the
// operator can retry, revert or leave them.
func (s *Service) Join(ctx context.Context, provider string, request JoinRequest) (JoinResult, error) {
	if !s.Configured() {
		return JoinResult{}, ErrEngineUnavailable
	}
	normalized := normalizeProvider(provider)
	if normalized == "" {
		return JoinResult{}, fmt.Errorf("%w: no_pool", ErrProviderNotManageable)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	settings, err := s.store.GetManagedSettings(ctx)
	if err != nil {
		return JoinResult{}, err
	}
	// The master switch is answered before the engine check: "off" means every
	// write is refused, whether or not an engine is wired.
	if !s.effective(settings.WebEnabled) {
		return JoinResult{}, ErrDisabled
	}
	if !s.Writable() {
		return JoinResult{}, ErrEngineUnavailable
	}
	if _, found, err := s.store.GetManagedProvider(ctx, normalized); err != nil {
		return JoinResult{}, err
	} else if found {
		return JoinResult{}, ErrAlreadyManaged
	}
	advice, err := s.advice(ctx)
	if err != nil {
		return JoinResult{}, fmt.Errorf("%w: %v", ErrAdviceUnavailable, err)
	}
	eligible, blocked := ProviderEligibility(advice, normalized)
	if !eligible {
		return JoinResult{}, fmt.Errorf("%w: %s", ErrProviderNotManageable, blocked)
	}
	pools := poolsForProvider(advice, normalized)
	if err := validateJoinCards(request.Cards, pools); err != nil {
		return JoinResult{}, err
	}

	nowMS := s.nowTime().UnixMilli()
	works := joinWorks(pools, request.Cards)
	applies := make([]PoolApply, 0, len(works))
	allSuccess := true
	for _, work := range works {
		cards := make([]WriteCard, 0, len(work.cards))
		for _, card := range work.cards {
			cards = append(cards, WriteCard{
				AuthIndex:       card.authIndex,
				Name:            card.name,
				CurrentPriority: card.current,
				TargetPriority:  card.target,
			})
		}
		result, err := s.writer.ApplyPool(ctx, WriteRequest{
			PoolID:   work.pool.ID,
			Provider: normalized,
			Source:   lending.SourceManual,
			Reason:   "Joining managed hosting",
			Cards:    cards,
		})
		apply := PoolApply{PoolID: work.pool.ID, Provider: normalized, Source: lending.SourceManual}
		switch {
		case err != nil && isBusy(err):
			apply.Result = WriteNothingWritten
			apply.ReasonCode = "write_busy"
			apply.Cards = attemptedCards(cards, CardNotAttempted)
			apply.Counts = WriteResult{Cards: apply.Cards}.Counts()
			applies = append(applies, apply)
			allSuccess = false
		case err != nil:
			apply.Result = WriteNothingWritten
			apply.ReasonCode = "engine_error"
			apply.Cards = attemptedCards(cards, CardNotAttempted)
			apply.Counts = WriteResult{Cards: apply.Cards}.Counts()
			applies = append(applies, apply)
			allSuccess = false
		default:
			apply.BatchID = result.BatchID
			apply.Result = result.Result
			apply.ReasonCode = result.ReasonCode
			apply.Cards = result.Cards
			apply.Counts = result.Counts()
			apply.Revert = result.Revert
			applies = append(applies, apply)
			// The stricter reading of "configured first": every card on the sheet must
			// end applied or already_applied. The engine calls a batch with skipped
			// cards a success, each row carrying its own reason, and a skipped card
			// was not configured. A batch the engine flagged for review is not
			// configured either: its values may sit in CPA while its record does not
			// prove it, so hosting must not start until a person checks.
			if result.Busy || result.Result == WriteNeedsReview || !allCardsSettled(result.Cards) {
				allSuccess = false
			}
		}
		if !allSuccess {
			break
		}
	}

	if !allSuccess {
		s.recordAudit(ctx, "lending.managed.join", "failure", normalized, map[string]any{
			"reason_code": "configure_incomplete",
			"pools":       len(applies),
		})
		return JoinResult{Managed: ProviderStatus{Provider: normalized, State: StateNotManaged}, Applies: applies}, nil
	}

	// Every card that ended applied or already_applied carries its baseline from
	// the engine; cards that
	// were not written are adopted at their current value, so a later manual edit
	// to any of them is detected. Adopting after the writes avoids overwriting a
	// just-written baseline with the pre-write value.
	written := make(map[string]struct{})
	lastBatchID := ""
	var adjustment []AdjustmentCard
	appliedPools := make(map[string]string)
	for _, apply := range applies {
		for _, card := range apply.Cards {
			switch card.Status {
			case CardApplied, CardAlreadyApplied:
			default:
				continue
			}
			// Both end at the target and carry the engine baseline: the adoption loop
			// below must not overwrite it with the value read before the join.
			written[card.AuthIndex] = struct{}{}
			if card.Status != CardApplied {
				continue
			}
			value := card.TargetPriority
			if card.NewPriority != nil {
				value = *card.NewPriority
			}
			appliedPools[apply.PoolID] = apply.BatchID
			lastBatchID = apply.BatchID
			adjustment = append(adjustment, AdjustmentCard{AuthIndex: card.AuthIndex, Name: displayResultName(card), OldPriority: card.OldPriority, NewPriority: value})
		}
	}
	for _, pool := range pools {
		for _, card := range pool.Cards {
			if !card.PriorityKnown || card.Priority == nil {
				continue
			}
			if _, ok := written[card.AuthIndex]; ok {
				// The engine recorded this card's baseline, with or without a write.
				continue
			}
			value := *card.Priority
			if err := s.store.UpsertPriorityBaseline(ctx, Baseline{
				AuthIndex:   card.AuthIndex,
				Name:        card.Name,
				Provider:    normalized,
				Priority:    value,
				Source:      lending.SourceManual,
				UpdatedAtMS: nowMS,
			}); err != nil {
				return JoinResult{}, err
			}
		}
	}
	for poolID, batchID := range appliedPools {
		poolState, err := s.poolState(ctx, poolID, normalized)
		if err != nil {
			return JoinResult{}, err
		}
		poolState.LastAdjustmentAtMS = int64Ptr(nowMS)
		poolState.LastBatchID = batchID
		poolState.UpdatedAtMS = nowMS
		if err := s.store.SaveManagedPool(ctx, poolState); err != nil {
			return JoinResult{}, err
		}
	}

	// Q-7: hosting starts when the projection has usable advice, even when no card
	// needs a change; idle is reserved for a provider whose advice is unusable.
	// An eligible provider whose readings are temporarily incomparable still joins:
	// it hosts in the same standby state the loop would put it in on the next pass,
	// with the loop's own reason, and publishes no "next earliest" bound because
	// nothing is scheduled. Eligibility (a pool exists, and not every card merely
	// lacks a long window) is still refused earlier, where no refresh can help.
	state := ProviderState{
		Provider:    normalized,
		State:       StateRunning,
		ReasonCode:  ReasonJoined,
		Reason:      reasonText(ReasonJoined),
		SinceMS:     nowMS,
		UpdatedAtMS: nowMS,
	}
	if !hasUsableAdvice(pools) {
		state.State = StateIdle
		state.ReasonCode = noAdviceReason(pools)
		state.Reason = reasonText(state.ReasonCode)
	} else {
		next, err := s.nextEarliestMS(ctx, pools, nowMS)
		if err != nil {
			return JoinResult{}, err
		}
		state.NextEarliestMS = next
	}
	if len(adjustment) > 0 {
		state.LastAdjustment = &Adjustment{
			OccurredAtMS: nowMS,
			BatchID:      lastBatchID,
			Source:       lending.SourceManual,
			Reason:       "Joining managed hosting",
			Cards:        adjustment,
		}
	}
	if err := s.store.SaveManagedProvider(ctx, state); err != nil {
		return JoinResult{}, err
	}
	s.recordAudit(ctx, "lending.managed.join", "success", normalized, map[string]any{
		"pools":         len(applies),
		"applied_cards": len(adjustment),
	})
	return JoinResult{Managed: projectStatus(state), Applies: applies}, nil
}

// joinWorks builds the configure-first batches. A confirmation sheet that names
// cards is authoritative: each line's current and target value goes to the
// engine, which skips a line that no longer agrees with a fresh projection. An
// empty sheet falls back to every card the projection says needs a change.
func joinWorks(pools []quota.LendingPool, sheet []JoinCard) []poolWork {
	if len(sheet) == 0 {
		works, _ := collectWork(pools)
		return works
	}
	poolByID := make(map[string]quota.LendingPool, len(pools))
	poolByAuth := make(map[string]string)
	displayByAuth := make(map[string]string)
	for _, pool := range pools {
		poolByID[pool.ID] = pool
		for _, card := range pool.Cards {
			poolByAuth[card.AuthIndex] = pool.ID
			displayByAuth[card.AuthIndex] = card.DisplayName
		}
	}
	order := make([]string, 0, len(pools))
	cardsByPool := make(map[string][]workCard, len(pools))
	for _, card := range sheet {
		poolID := card.PoolID
		if poolID == "" {
			poolID = poolByAuth[card.AuthIndex]
		}
		if _, ok := cardsByPool[poolID]; !ok {
			order = append(order, poolID)
		}
		cardsByPool[poolID] = append(cardsByPool[poolID], workCard{
			authIndex:   card.AuthIndex,
			name:        card.Name,
			displayName: displayByAuth[card.AuthIndex],
			current:     card.CurrentPriority,
			target:      card.TargetPriority,
		})
	}
	works := make([]poolWork, 0, len(order))
	for _, poolID := range order {
		works = append(works, poolWork{pool: poolByID[poolID], cards: cardsByPool[poolID]})
	}
	return works
}

// allCardsSettled reports whether every card handed to the engine ended at the
// value it was asked to hold.
func allCardsSettled(cards []WriteCardResult) bool {
	if len(cards) == 0 {
		return false
	}
	for _, card := range cards {
		switch card.Status {
		case CardApplied, CardAlreadyApplied:
		default:
			return false
		}
	}
	return true
}

func isBusy(err error) bool {
	return errors.Is(err, ErrWriteBusy)
}

func attemptedCards(cards []WriteCard, status string) []WriteCardResult {
	out := make([]WriteCardResult, 0, len(cards))
	for _, card := range cards {
		out = append(out, WriteCardResult{
			AuthIndex:      card.AuthIndex,
			Name:           card.Name,
			Status:         status,
			OldPriority:    card.CurrentPriority,
			TargetPriority: card.TargetPriority,
		})
	}
	return out
}

// appliedAdjustmentCards keeps only the cards the batch actually applied.
func appliedAdjustmentCards(cards []WriteCardResult) []AdjustmentCard {
	out := make([]AdjustmentCard, 0, len(cards))
	for _, card := range cards {
		if card.Status != CardApplied {
			continue
		}
		value := card.TargetPriority
		if card.NewPriority != nil {
			value = *card.NewPriority
		}
		out = append(out, AdjustmentCard{AuthIndex: card.AuthIndex, Name: card.Name, OldPriority: card.OldPriority, NewPriority: value})
	}
	return out
}

func validateJoinCards(cards []JoinCard, pools []quota.LendingPool) error {
	if len(cards) == 0 {
		return nil
	}
	poolIDs := make(map[string]bool, len(pools))
	poolByAuth := make(map[string]string)
	for _, pool := range pools {
		poolIDs[pool.ID] = true
		for _, card := range pool.Cards {
			poolByAuth[card.AuthIndex] = pool.ID
		}
	}
	for _, card := range cards {
		poolID := card.PoolID
		if poolID == "" {
			poolID = poolByAuth[card.AuthIndex]
		}
		if poolID == "" || !poolIDs[poolID] {
			return fmt.Errorf("%w: unknown pool", ErrInvalidSettings)
		}
		if card.AuthIndex == "" || poolByAuth[card.AuthIndex] == "" {
			return fmt.Errorf("%w: unknown card", ErrInvalidSettings)
		}
	}
	return nil
}
