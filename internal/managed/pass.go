package managed

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

// RunOnce is one pass of the managed loop. It takes the same mutex as every
// console action, so a join, pause or exit cannot interleave with a write.
func (s *Service) RunOnce(ctx context.Context) {
	if !s.Configured() || !s.Writable() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowTime()
	nowMS := now.UnixMilli()
	settings, err := s.store.GetManagedSettings(ctx)
	if err != nil {
		s.loggerOrDefault().Warn("managed lending settings read failed", "error", err)
		return
	}
	if !s.effective(settings.WebEnabled) {
		if err := s.pauseAllLocked(ctx, ReasonMasterSwitchOff, reasonText(ReasonMasterSwitchOff), ReasonValues{}, lending.SourceAuto, nil, nowMS); err != nil {
			s.loggerOrDefault().Warn("managed lending pause for master switch failed", "error", err)
		}
		return
	}
	states, err := s.store.ListManagedProviders(ctx)
	if err != nil {
		s.loggerOrDefault().Warn("managed lending state read failed", "error", err)
		return
	}
	if len(states) == 0 {
		return
	}
	result, err := s.advice(ctx)
	if err != nil {
		// No advice means no decision. Leaving the state alone is the only safe
		// answer: a failed read is not evidence that anything should change.
		s.loggerOrDefault().Warn("managed lending advice read failed", "error", err)
		return
	}
	for i := range states {
		state := &states[i]
		if state.State == StatePaused || state.State == StateFailed {
			continue
		}
		if err := s.processProvider(ctx, state, result, settings, nowMS); err != nil {
			s.loggerOrDefault().Warn("managed lending pass failed", "provider", state.Provider, "error", err)
		}
	}
}

// Recover reconciles the rows a previous process left behind. An interrupted write
// becomes paused rather than being retried blind, and a master switch that is off
// at startup pauses everything before the first pass.
func (s *Service) Recover(ctx context.Context) error {
	if !s.Configured() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMS := s.nowTime().UnixMilli()
	// Close the engine's own leftover batch first: its written cards must stay
	// revertible and its record must say interrupted, whatever the switch says.
	if s.writer != nil {
		if _, err := s.writer.RecoverInterrupted(ctx); err != nil {
			return err
		}
	}
	states, err := s.store.ListManagedProviders(ctx)
	if err != nil {
		return err
	}
	for i := range states {
		if states[i].State != stateExecuting {
			continue
		}
		if err := s.pauseLocked(ctx, &states[i], ReasonRestartUnverified, reasonText(ReasonRestartUnverified), ReasonValues{}, lending.SourceAuto, nil, nowMS); err != nil {
			return err
		}
	}
	settings, err := s.store.GetManagedSettings(ctx)
	if err != nil {
		return err
	}
	if !s.effective(settings.WebEnabled) {
		return s.pauseAllLocked(ctx, ReasonMasterSwitchOff, reasonText(ReasonMasterSwitchOff), ReasonValues{}, lending.SourceAuto, nil, nowMS)
	}
	return nil
}

type workCard struct {
	authIndex    string
	name         string
	displayName  string
	current      *int
	target       int
	observedAtMS int64
}

type poolWork struct {
	pool  quota.LendingPool
	cards []workCard
}

func (s *Service) processProvider(ctx context.Context, state *ProviderState, result quota.LendingResult, settings Settings, nowMS int64) error {
	pools := poolsForProvider(result, state.Provider)
	if len(pools) == 0 {
		s.clearWriteFailureRetry(state.Provider)
		if err := s.clearProposals(ctx, state.Provider, pools); err != nil {
			return err
		}
		return s.setState(ctx, state, StateIdle, ReasonNoAdvice, false, nowMS)
	}
	forceSave := false
	if state.Rebaseline {
		if err := s.rebaseline(ctx, state.Provider, pools, nowMS); err != nil {
			return err
		}
		state.Rebaseline = false
		forceSave = true
	}
	works, noAdviceReason := collectWork(pools)
	// F7: a pool whose advice no longer asks for a change cannot keep an older
	// confirmation. Keeping it would let the same numbers come back later and be
	// written without the two readings the guard rails require.
	if err := s.clearStaleProposals(ctx, state.Provider, pools, works); err != nil {
		return err
	}
	if len(works) == 0 {
		// S1/S2: idle means no pool has usable advice. Waiting for a second
		// reading, the pool interval or a busy window is still hosting, and one
		// usable pool is enough for the provider to stay hosted.
		// G11: a pass that attempts no write is not the retry the failure marker
		// promises. Clearing it here keeps "one retry" tied to the next attempt
		// after the failure, even when several passes go by with nothing to do.
		s.clearWriteFailureRetry(state.Provider)
		if !hasUsableAdvice(pools) {
			if noAdviceReason == "" {
				noAdviceReason = ReasonNoAdvice
			}
			return s.setState(ctx, state, StateIdle, noAdviceReason, forceSave, nowMS)
		}
		next, err := s.nextEarliestMS(ctx, pools, nowMS)
		if err != nil {
			return err
		}
		state.NextEarliestMS = next
		return s.setState(ctx, state, StateRunning, ReasonNone, true, nowMS)
	}

	changed, values, err := s.detectManualChange(ctx, pools)
	if err != nil {
		return err
	}
	if changed {
		return s.pauseLocked(ctx, state, ReasonManualChange, reasonText(ReasonManualChange), values, lending.SourceAuto, poolLabels(pools), nowMS)
	}

	day := s.dayKey(s.nowTime())
	blocked := ReasonNone
	wrote := false
	attempted := false
	standby := false
	for _, work := range works {
		lastAdjustmentMS, err := s.store.LastLendingAdjustmentAt(ctx, work.pool.ID)
		if err != nil {
			return err
		}
		if lastAdjustmentMS != nil && nowMS-*lastAdjustmentMS < s.options.PoolInterval.Milliseconds() {
			if blocked == ReasonNone {
				blocked = ReasonPoolInterval
			}
			continue
		}
		proposal, found, err := s.store.GetManagedProposal(ctx, work.pool.ID)
		if err != nil {
			return err
		}
		if !found || !sameProposal(proposal, work.cards) {
			if err := s.saveProposal(ctx, work, nowMS); err != nil {
				return err
			}
			if blocked == ReasonNone {
				blocked = ReasonAwaitingNextReading
			}
			continue
		}
		if !proposal.Confirmed {
			if !readingsAdvanced(proposal, work.cards) {
				if blocked == ReasonNone {
					blocked = ReasonAwaitingNextReading
				}
				continue
			}
			// A newer reading agreed with the target. Persist the confirmation so a
			// write-busy answer retries on the next pass rather than waiting for yet
			// another reading that may be half an hour away.
			proposal.Confirmed = true
			proposal.UpdatedAtMS = nowMS
			if err := s.store.SaveManagedProposal(ctx, proposal); err != nil {
				return err
			}
		}
		// R1: the cap stops the provider only where a fourth adjustment would be
		// written - after the confirming reading and the pool interval - so a
		// change that never becomes a write does not pause hosting.
		if card, count, reached, err := s.dailyLimitReached(ctx, []poolWork{work}, day); err != nil {
			return err
		} else if reached {
			// The cap is configurable, so the pause carries the value in force now
			// rather than letting each surface print this build's default.
			values := ReasonValues{
				CardName:   displayWorkCardName(card),
				AuthIndex:  card.authIndex,
				DailyCount: count,
				DailyLimit: s.options.CardDailyLimit,
			}
			state.DailyLimitReached = true
			return s.pauseLocked(ctx, state, ReasonDailyLimit, reasonText(ReasonDailyLimit), values, lending.SourceAuto, poolLabels(pools), nowMS)
		}
		outcome, err := s.writePool(ctx, state, work, settings, nowMS)
		attempted = true
		if err != nil {
			return err
		}
		switch {
		case outcome.paused:
			return nil
		case outcome.wrote:
			wrote = true
		case outcome.busy:
			if blocked == ReasonNone {
				blocked = ReasonWriteBusy
			}
		case outcome.standby:
			// O5: the advice could not be re-read inside the write window. That
			// is not a write failure and not "running": the pool has no usable
			// advice right now, so the provider waits in idle/no_advice.
			standby = true
		case outcome.reason != "" && blocked == ReasonNone:
			blocked = outcome.reason
		}
	}
	if !attempted {
		s.clearWriteFailureRetry(state.Provider)
	}
	if wrote {
		return nil
	}
	if standby {
		return s.setState(ctx, state, StateIdle, ReasonNoAdvice, true, nowMS)
	}
	if blocked == ReasonNone {
		blocked = ReasonAwaitingNextReading
	}
	next, err := s.nextEarliestMS(ctx, pools, nowMS)
	if err != nil {
		return err
	}
	state.NextEarliestMS = next
	return s.setState(ctx, state, StateRunning, blocked, true, nowMS)
}

// setState only writes when something visible changed, so a steady pass does not
// churn timestamps the console shows.
func (s *Service) setState(ctx context.Context, state *ProviderState, next, reasonCode string, force bool, nowMS int64) error {
	clearedValues := false
	if next != StatePaused && next != StateFailed {
		clearedValues = state.ReasonValues != (ReasonValues{})
	}
	if !force && state.State == next && state.ReasonCode == reasonCode && !clearedValues {
		return nil
	}
	if state.State != next {
		state.SinceMS = nowMS
	}
	if next != StateRunning {
		state.NextEarliestMS = nil
	}
	state.DailyLimitReached = false
	state.State = next
	state.ReasonCode = reasonCode
	state.Reason = reasonText(reasonCode)
	state.ReasonValues = ReasonValues{}
	state.Rebaseline = false
	state.UpdatedAtMS = nowMS
	return s.store.SaveManagedProvider(ctx, *state)
}

// writeOutcome is what one pool's write attempt means for the rest of the pass.
type writeOutcome struct {
	wrote  bool
	paused bool
	busy   bool
	// standby means the pool had no usable advice when the write window read it
	// again; the provider settles on idle/no_advice unless another pool wrote.
	standby bool
	reason  string
}

func (s *Service) writePool(ctx context.Context, state *ProviderState, work poolWork, settings Settings, nowMS int64) (writeOutcome, error) {
	state.State = stateExecuting
	state.UpdatedAtMS = nowMS
	if err := s.store.SaveManagedProvider(ctx, *state); err != nil {
		return writeOutcome{}, err
	}

	final := make(map[string]WriteCardResult, len(work.cards))
	for _, card := range work.cards {
		final[card.authIndex] = WriteCardResult{
			AuthIndex:      card.authIndex,
			Name:           card.name,
			DisplayName:    card.displayName,
			Status:         CardNotAttempted,
			OldPriority:    card.current,
			TargetPriority: card.target,
		}
	}
	remaining := append([]workCard{}, work.cards...)
	attempt := 0
	lastResult := WriteResult{}
	appliedBatchID := ""
	var lastErr error
	for len(remaining) > 0 {
		request := WriteRequest{
			PoolID:   work.pool.ID,
			Provider: state.Provider,
			Source:   lending.SourceAuto,
			Reason:   "The recommended order changed",
			Cards:    make([]WriteCard, 0, len(remaining)),
		}
		for _, card := range remaining {
			request.Cards = append(request.Cards, WriteCard{
				AuthIndex:       card.authIndex,
				Name:            card.name,
				CurrentPriority: card.current,
				TargetPriority:  card.target,
			})
		}
		result, err := s.writer.ApplyPool(ctx, request)
		lastErr = err
		lastResult = result
		if err != nil {
			if errors.Is(err, ErrWriteBusy) {
				return s.markBusy(ctx, state, nowMS)
			}
		} else if result.Busy {
			return s.markBusy(ctx, state, nowMS)
		}
		if err == nil {
			if result.BatchID != "" && appliedBatchID == "" {
				appliedBatchID = result.BatchID
			}
			for _, card := range result.Cards {
				if _, known := final[card.AuthIndex]; known {
					// A retry only settles a card that ended applied or already_applied.
					// The engine recomputes the target against the group maximum the
					// first write changed, so a refused card can come back "no longer
					// eligible" as a skip without ever being written. Keeping the
					// original failure makes the pass pause and report it instead of
					// drifting the pool.
					if attempt > 0 && !retrySettled(card.Status) {
						continue
					}
					// G8: a status outside the engine's closed set may mean the card
					// was written. Folding it onto unknown pauses for review instead
					// of dropping the card out of every count.
					if !isKnownCardStatus(card.Status) {
						card.Status = CardUnknown
						card.ErrorCode = ErrorCodeUnknown
					}
					final[card.AuthIndex] = card
				}
			}
		}
		remaining = retryableCards(work.cards, final)
		if len(remaining) == 0 {
			break
		}
		if !retryAllowed(lastResult, lastErr, final) || attempt >= s.options.WriteRetry {
			break
		}
		attempt++
	}

	// already_applied is success: the retry read the value it wanted and did not
	// write again, so the card is in effect and needs no second attempt.
	applied := cardsByStatus(final, work.cards, CardApplied, CardAlreadyApplied)
	failed := cardsByStatus(final, work.cards, CardRefused, CardReadbackMismatch, CardRecordFailed, CardUnknown)
	skippedChanged := cardsByStatus(final, work.cards, CardSkippedChanged)
	skippedAdvice := cardsByStatus(final, work.cards, CardSkippedAdvice, CardSkippedNotEligible)

	if len(applied) > 0 {
		s.clearWriteFailureRetry(state.Provider)
		if err := s.recordApplied(ctx, state, work, applied, appliedBatchID, nowMS); err != nil {
			return writeOutcome{}, err
		}
		s.notify(ctx, lending.NotifyEvent{
			ID:             appliedBatchID,
			Kind:           lending.NotifyAdjusted,
			Provider:       state.Provider,
			PoolLabels:     []string{poolLabel(work.pool)},
			OccurredAtMS:   nowMS,
			Source:         lending.SourceAuto,
			ReasonCode:     ReasonAdjusted,
			Cards:          notifyCards(applied),
			NextEarliestMS: state.NextEarliestMS,
			BatchID:        appliedBatchID,
		})
	}

	// needs_review is checked before the per-card outcomes and without assuming any
	// card landed: the engine reports it when a write's result is uncertain and its
	// snapshot could not be stored either, so a batch can be needs_review with no
	// applied card at all. The page and the gateway may then disagree until a person
	// checks, which is a batch-wide finding rather than one card's failure.
	if lastResult.Result == WriteNeedsReview {
		values := ReasonValues{ErrorCode: ErrorCodeNeedsReview}
		if err := s.failLocked(ctx, state, reasonText(ReasonWriteFailed), values, []string{poolLabel(work.pool)}, appliedBatchID, attempt, nowMS); err != nil {
			return writeOutcome{}, err
		}
		if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{wrote: len(applied) > 0, paused: true}, nil
	}

	if len(applied) > 0 {
		if len(skippedChanged) > 0 {
			card := skippedChanged[0]
			lastSet, err := s.lastSetFor(ctx, card.AuthIndex)
			if err != nil {
				return writeOutcome{}, err
			}
			values := ReasonValues{CardName: displayResultName(card), AuthIndex: card.AuthIndex, CurrentPriority: card.OldPriority, LastSetPriority: lastSet}
			if err := s.pauseLocked(ctx, state, ReasonManualChange, reasonText(ReasonManualChange), values, lending.SourceAuto, []string{poolLabel(work.pool)}, nowMS); err != nil {
				return writeOutcome{}, err
			}
			return writeOutcome{wrote: true, paused: true}, nil
		}
		if len(failed) > 0 {
			card := failed[0]
			target := card.TargetPriority
			values := ReasonValues{CardName: displayResultName(card), AuthIndex: card.AuthIndex, CurrentPriority: card.OldPriority, TargetPriority: &target, ErrorCode: cardFailureCode(card)}
			if err := s.failLocked(ctx, state, reasonText(ReasonWriteFailed), values, []string{poolLabel(work.pool)}, appliedBatchID, attempt, nowMS); err != nil {
				return writeOutcome{}, err
			}
			if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
				return writeOutcome{}, err
			}
			return writeOutcome{wrote: true, paused: true}, nil
		}
		if err := s.setState(ctx, state, StateRunning, ReasonAdjusted, true, nowMS); err != nil {
			return writeOutcome{}, err
		}
		if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{wrote: true}, nil
	}

	if len(skippedChanged) > 0 || lastResult.ReasonCode == "all_changed" {
		var values ReasonValues
		if len(skippedChanged) > 0 {
			card := skippedChanged[0]
			lastSet, err := s.lastSetFor(ctx, card.AuthIndex)
			if err != nil {
				return writeOutcome{}, err
			}
			values = ReasonValues{
				CardName:        displayResultName(card),
				AuthIndex:       card.AuthIndex,
				CurrentPriority: card.OldPriority,
				LastSetPriority: lastSet,
			}
		}
		if err := s.pauseLocked(ctx, state, ReasonManualChange, reasonText(ReasonManualChange), values, lending.SourceAuto, []string{poolLabel(work.pool)}, nowMS); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{paused: true}, nil
	}

	if len(failed) > 0 {
		card := failed[0]
		target := card.TargetPriority
		values := ReasonValues{CardName: displayResultName(card), AuthIndex: card.AuthIndex, CurrentPriority: card.OldPriority, TargetPriority: &target, ErrorCode: cardFailureCode(card)}
		if err := s.failLocked(ctx, state, reasonText(ReasonWriteFailed), values, []string{poolLabel(work.pool)}, lastResult.BatchID, attempt, nowMS); err != nil {
			return writeOutcome{}, err
		}
		if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{paused: true}, nil
	}

	// S4: an attempt the loop could not deliver changed no card, which is a failed
	// adjustment, not "wait for the next reading". The first one only records that
	// this provider owes a retry; the next pass tries again, and a second failure
	// pauses with the cause spelled out.
	if lastErr != nil {
		s.loggerOrDefault().Warn("managed lending write failed", "provider", state.Provider, "pool", work.pool.ID, "error", lastErr)
		// The engine reports a batch it could not record as ErrRecordUnavailable.
		// That is not the gateway being unreachable: the card may well have been
		// written, and the operator needs the copy that says the record failed.
		code := ErrorCodeGatewayUnavailable
		if errors.Is(lastErr, lending.ErrRecordUnavailable) {
			code = ErrorCodeRecordUnavailable
		}
		return s.writeFailure(ctx, state, code, reasonText(code), []string{poolLabel(work.pool)}, nowMS)
	}

	switch lastResult.ReasonCode {
	case ReasonGatewayUnavailable:
		return s.writeFailure(ctx, state, ErrorCodeGatewayUnavailable, reasonText(ErrorCodeGatewayUnavailable), []string{poolLabel(work.pool)}, nowMS)
	case ReasonRecordUnavailable:
		return s.writeFailure(ctx, state, ErrorCodeRecordUnavailable, reasonText(ErrorCodeRecordUnavailable), []string{poolLabel(work.pool)}, nowMS)
	case ReasonAdviceUnavailable:
		// Reading the advice is not writing. A failed read means this pool has no
		// usable advice right now; the pass ends on "no advice" without a failure,
		// and the provider waits in idle/no_advice rather than claiming to host.
		return writeOutcome{standby: true, reason: ReasonNoAdvice}, nil
	case "none_eligible":
		if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
			return writeOutcome{}, err
		}
		if err := s.setState(ctx, state, StateRunning, ReasonAwaitingNextReading, true, nowMS); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{reason: ReasonAwaitingNextReading}, nil
	}
	if len(skippedAdvice) > 0 {
		if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
			return writeOutcome{}, err
		}
		if err := s.setState(ctx, state, StateRunning, ReasonAwaitingNextReading, true, nowMS); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{reason: ReasonAwaitingNextReading}, nil
	}
	if err := s.setState(ctx, state, StateRunning, ReasonAwaitingNextReading, true, nowMS); err != nil {
		return writeOutcome{}, err
	}
	return writeOutcome{reason: ReasonAwaitingNextReading}, nil
}

// writeFailure handles a write the loop attempted but could not deliver: reaching
// CPA failed, or the new values could not be recorded. Neither case changed a card.
// The first one is retried on the next pass; the second consecutive one pauses the
// provider and says nothing was changed.
func (s *Service) writeFailure(ctx context.Context, state *ProviderState, errorCode, reason string, poolLabels []string, nowMS int64) (writeOutcome, error) {
	if s.claimWriteFailureRetry(state.Provider) {
		if err := s.setState(ctx, state, StateRunning, ReasonAwaitingNextReading, true, nowMS); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{reason: ReasonAwaitingNextReading}, nil
	}
	values := ReasonValues{ErrorCode: errorCode}
	if err := s.failLocked(ctx, state, reason, values, poolLabels, "", 1, nowMS); err != nil {
		return writeOutcome{}, err
	}
	return writeOutcome{paused: true}, nil
}

func (s *Service) markBusy(ctx context.Context, state *ProviderState, nowMS int64) (writeOutcome, error) {
	if err := s.setState(ctx, state, StateRunning, ReasonWriteBusy, true, nowMS); err != nil {
		return writeOutcome{}, err
	}
	return writeOutcome{busy: true, reason: ReasonWriteBusy}, nil
}

// retrySettled reports whether a retried card actually ended at its target. A
// skipped answer is not success: after the first write changed the group maximum
// the engine can recompute the refused card as already satisfied and skip it.
func retrySettled(status string) bool {
	return status == CardApplied || status == CardAlreadyApplied
}

// isKnownCardStatus reports whether the engine's closed card vocabulary covers a
// status. An unknown status is treated as unknown by the caller, the conservative
// side: a possible write is paused for review, never counted as skipped.
func isKnownCardStatus(status string) bool {
	switch status {
	case CardApplied, CardAlreadyApplied, CardRefused, CardReadbackMismatch, CardRecordFailed,
		CardUnknown, CardSkippedChanged, CardSkippedAdvice, CardSkippedNotEligible, CardNotAttempted:
		return true
	}
	return false
}

func retryableCards(cards []workCard, final map[string]WriteCardResult) []workCard {
	out := make([]workCard, 0, len(cards))
	for _, card := range cards {
		switch final[card.authIndex].Status {
		case CardApplied, CardAlreadyApplied, CardSkippedChanged, CardSkippedAdvice, CardSkippedNotEligible:
			continue
		default:
			out = append(out, card)
		}
	}
	return out
}

func retryAllowed(result WriteResult, err error, final map[string]WriteCardResult) bool {
	if err != nil {
		// The gateway could not be reached at all, so nothing was attempted. A
		// second attempt in the same pass would only fail again; the next pass is
		// the retry, and the provider pauses if that one fails too.
		return false
	}
	switch result.Result {
	case WritePartial:
		return true
	case WriteNothingWritten:
		switch result.ReasonCode {
		case "all_changed", "none_eligible", "advice_unavailable", "gateway_unavailable", "record_unavailable":
			return false
		default:
			return true
		}
	default:
		return false
	}
}

func cardsByStatus(final map[string]WriteCardResult, order []workCard, statuses ...string) []WriteCardResult {
	allowed := make(map[string]bool, len(statuses))
	for _, status := range statuses {
		allowed[status] = true
	}
	out := make([]WriteCardResult, 0)
	for _, card := range order {
		result, ok := final[card.authIndex]
		if ok && allowed[result.Status] {
			out = append(out, result)
		}
	}
	return out
}

// cardFailureCode folds one failed card onto the closed set of error codes the
// status bar and Feishu word. It keys off the card's status, never the engine's own
// code: cpa_rejected, write_unknown, identity_changed and interrupted are the
// engine's internal vocabulary, and a surface that saw one of them would have no
// sentence to show. A status this function does not know is reported as unknown
// because the card may have been written and only a person can settle it.
func cardFailureCode(card WriteCardResult) string {
	switch card.Status {
	case CardRefused:
		return ErrorCodeRefused
	case CardReadbackMismatch:
		return ErrorCodeReadbackMismatch
	case CardRecordFailed:
		return ErrorCodeRecordUnavailable
	case CardUnknown:
		return ErrorCodeUnknown
	default:
		return ErrorCodeUnknown
	}
}

func adjustmentCards(cards []WriteCardResult) []AdjustmentCard {
	out := make([]AdjustmentCard, 0, len(cards))
	for _, card := range cards {
		value := card.TargetPriority
		if card.NewPriority != nil {
			value = *card.NewPriority
		}
		out = append(out, AdjustmentCard{AuthIndex: card.AuthIndex, Name: displayResultName(card), OldPriority: card.OldPriority, NewPriority: value})
	}
	return out
}

// displayResultName is the card's page name. The write result carries the file name
// for the ledger and the display name for everything the operator reads.
func displayResultName(card WriteCardResult) string {
	if card.DisplayName != "" {
		return card.DisplayName
	}
	return card.Name
}

// notifyCards is the notification contract's card shape. Its new value is what the
// write read back, not the target the loop asked for.
func notifyCards(cards []WriteCardResult) []lending.NotifyCard {
	out := make([]lending.NotifyCard, 0, len(cards))
	for _, card := range cards {
		newPriority := card.TargetPriority
		if card.NewPriority != nil {
			newPriority = *card.NewPriority
		}
		out = append(out, lending.NotifyCard{
			Name:        displayResultName(card),
			OldPriority: card.OldPriority,
			NewPriority: &newPriority,
		})
	}
	return out
}

// poolLabel is the human label the notification shows, such as "codex · Plus".
func poolLabel(pool quota.LendingPool) string {
	plan := strings.TrimSpace(pool.PlanLabel)
	if plan == "" {
		plan = strings.TrimSpace(pool.PlanType)
	}
	if plan == "" {
		return pool.Provider
	}
	return pool.Provider + " · " + plan
}

func poolLabels(pools []quota.LendingPool) []string {
	out := make([]string, 0, len(pools))
	for _, pool := range pools {
		out = append(out, poolLabel(pool))
	}
	return out
}

// recordApplied counts the cards this automatic batch wrote. The cap itself is
// enforced before a write, in processProvider: the last allowed adjustment must
// complete, and only the next attempt pauses the provider (Q-8).
func (s *Service) recordApplied(ctx context.Context, state *ProviderState, work poolWork, applied []WriteCardResult, batchID string, nowMS int64) error {
	day := s.dayKey(s.nowTime())
	for index := range applied {
		card := &applied[index]
		// The cap counts automatic writes, so a card the retry merely found already
		// in place does not use one of the day's three.
		if card.Status == CardAlreadyApplied {
			continue
		}
		if _, err := s.store.IncrementCardDailyCount(ctx, card.AuthIndex, day, nowMS); err != nil {
			return err
		}
	}
	poolState, err := s.poolState(ctx, work.pool.ID, state.Provider)
	if err != nil {
		return err
	}
	poolState.LastAdjustmentAtMS = int64Ptr(nowMS)
	poolState.LastBatchID = batchID
	poolState.Provider = state.Provider
	poolState.UpdatedAtMS = nowMS
	if err := s.store.SaveManagedPool(ctx, poolState); err != nil {
		return err
	}
	// S6: the status bar only ever shows a lower bound, so the pool interval after
	// this write competes with one reading interval from now.
	next, err := s.nextEarliestMS(ctx, []quota.LendingPool{work.pool}, nowMS)
	if err != nil {
		return err
	}
	state.LastAdjustment = &Adjustment{
		OccurredAtMS: nowMS,
		BatchID:      batchID,
		Source:       lending.SourceAuto,
		Reason:       "The recommended order changed",
		Cards:        adjustmentCards(applied),
	}
	state.NextEarliestMS = next
	// A completed write proves today's cap was not reached; keep the status honest.
	state.DailyLimitReached = false
	return nil
}

func (s *Service) rebaseline(ctx context.Context, provider string, pools []quota.LendingPool, nowMS int64) error {
	indexes := make([]string, 0)
	for _, pool := range pools {
		for _, card := range pool.Cards {
			if card.PriorityKnown && card.Priority != nil {
				indexes = append(indexes, card.AuthIndex)
			}
		}
	}
	existing, err := s.store.ListPriorityBaselines(ctx, indexes)
	if err != nil {
		return err
	}
	for _, pool := range pools {
		for _, card := range pool.Cards {
			if !card.PriorityKnown || card.Priority == nil {
				continue
			}
			baseline := Baseline{
				AuthIndex:   card.AuthIndex,
				Name:        card.Name,
				Provider:    provider,
				Priority:    *card.Priority,
				Source:      lending.SourceAuto,
				UpdatedAtMS: nowMS,
			}
			if previous, ok := existing[card.AuthIndex]; ok {
				baseline.Source = previous.Source
				baseline.BatchID = previous.BatchID
			}
			if err := s.store.UpsertPriorityBaseline(ctx, baseline); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) detectManualChange(ctx context.Context, pools []quota.LendingPool) (bool, ReasonValues, error) {
	if s.writer == nil {
		return false, ReasonValues{}, nil
	}
	for _, pool := range pools {
		for _, card := range pool.Cards {
			if !card.PriorityKnown || card.Priority == nil {
				continue
			}
			lastSet, ok, err := s.writer.LastSet(ctx, card.AuthIndex)
			if err != nil {
				return false, ReasonValues{}, err
			}
			if !ok {
				continue
			}
			if lastSet != *card.Priority {
				current := *card.Priority
				return true, ReasonValues{
					CardName:        displayCardName(card),
					AuthIndex:       card.AuthIndex,
					CurrentPriority: &current,
					LastSetPriority: &lastSet,
				}, nil
			}
		}
	}
	return false, ReasonValues{}, nil
}

func (s *Service) lastSetFor(ctx context.Context, authIndex string) (*int, error) {
	if s.writer == nil {
		return nil, nil
	}
	value, ok, err := s.writer.LastSet(ctx, authIndex)
	if err != nil || !ok {
		return nil, err
	}
	return &value, nil
}

func (s *Service) dailyLimitReached(ctx context.Context, works []poolWork, day string) (workCard, int, bool, error) {
	if s.options.CardDailyLimit <= 0 {
		return workCard{}, 0, false, nil
	}
	indexes := make([]string, 0)
	for _, work := range works {
		for _, card := range work.cards {
			indexes = append(indexes, card.authIndex)
		}
	}
	counts, err := s.store.CardDailyCounts(ctx, indexes, day)
	if err != nil {
		return workCard{}, 0, false, err
	}
	for _, work := range works {
		for _, card := range work.cards {
			if counts[card.authIndex] >= s.options.CardDailyLimit {
				return card, counts[card.authIndex], true, nil
			}
		}
	}
	return workCard{}, 0, false, nil
}

// hasUsableAdvice reports whether any pool can produce advice right now. A
// provider with one usable pool is hosted even when another pool is stale.
func hasUsableAdvice(pools []quota.LendingPool) bool {
	for _, pool := range pools {
		if pool.State == quota.LendingStateAdvised {
			return true
		}
	}
	return false
}

// nextEarliestMS is the lower bound the status bar shows: the pool interval after
// the latest successful write, or one reading interval from now, whichever is
// later. It is a bound, never a promise. Across pools the soonest one wins.
func (s *Service) nextEarliestMS(ctx context.Context, pools []quota.LendingPool, nowMS int64) (*int64, error) {
	// The bound is the earliest any pool can be worked. A pool with no previous
	// adjustment joins at now + one reading interval: skipping it made a
	// multi-pool provider's bound later than it can actually act.
	floor := nowMS + s.options.ReadingInterval.Milliseconds()
	var earliest *int64
	neverAdjusted := false
	for _, pool := range pools {
		last, err := s.store.LastLendingAdjustmentAt(ctx, pool.ID)
		if err != nil {
			return nil, err
		}
		if last == nil {
			neverAdjusted = true
			continue
		}
		candidate := *last + s.options.PoolInterval.Milliseconds()
		if earliest == nil || candidate < *earliest {
			value := candidate
			earliest = &value
		}
	}
	if neverAdjusted || earliest == nil || *earliest < floor {
		return &floor, nil
	}
	return earliest, nil
}

// noAdviceReason is the loop's standby reason for a provider whose pools have no
// usable advice, so the join and the pass name it the same way.
func noAdviceReason(pools []quota.LendingPool) string {
	for _, pool := range pools {
		if pool.State != quota.LendingStateAdvised {
			return poolNoAdviceReason(pool)
		}
	}
	return ReasonNoAdvice
}

func collectWork(pools []quota.LendingPool) ([]poolWork, string) {
	works := make([]poolWork, 0, len(pools))
	noAdvice := ""
	for _, pool := range pools {
		if pool.State != quota.LendingStateAdvised {
			if noAdvice == "" {
				noAdvice = poolNoAdviceReason(pool)
			}
			continue
		}
		cards := workCardsFor(pool)
		if len(cards) == 0 {
			continue
		}
		works = append(works, poolWork{pool: pool, cards: cards})
	}
	sort.Slice(works, func(i, j int) bool { return works[i].pool.ID < works[j].pool.ID })
	return works, noAdvice
}

func poolNoAdviceReason(pool quota.LendingPool) string {
	for _, card := range pool.Cards {
		for _, code := range card.ReasonCodes {
			if code == quota.LendingReasonReadingStale {
				return ReasonReadingStale
			}
		}
	}
	return ReasonNoAdvice
}

func workCardsFor(pool quota.LendingPool) []workCard {
	maxPriority, hasCurrent := groupMaxPriority(pool)
	out := make([]workCard, 0, len(pool.Cards))
	for _, card := range pool.Cards {
		if card.Role != quota.LendingRoleSuggested {
			continue
		}
		if card.NeedsChange == nil || !*card.NeedsChange {
			continue
		}
		if !card.CanEditPriority || !card.PriorityKnown || card.Priority == nil || card.SuggestedPriority == nil {
			continue
		}
		// Defence in depth: the projection already keeps a suggestion at or below
		// the group's current maximum, and a number above it is never written.
		if hasCurrent && *card.SuggestedPriority > maxPriority {
			continue
		}
		observed := int64(0)
		if card.ObservedAtMS != nil {
			observed = *card.ObservedAtMS
		}
		current := *card.Priority
		out = append(out, workCard{
			authIndex:    card.AuthIndex,
			name:         card.Name,
			displayName:  card.DisplayName,
			current:      &current,
			target:       *card.SuggestedPriority,
			observedAtMS: observed,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].target != out[j].target {
			return out[i].target < out[j].target
		}
		return out[i].authIndex < out[j].authIndex
	})
	return out
}

func groupMaxPriority(pool quota.LendingPool) (int, bool) {
	maxValue := 0
	found := false
	for _, card := range pool.Cards {
		if !card.PriorityKnown || card.Priority == nil {
			continue
		}
		if !found || *card.Priority > maxValue {
			maxValue = *card.Priority
			found = true
		}
	}
	return maxValue, found
}

func sameProposal(proposal Proposal, cards []workCard) bool {
	if len(proposal.Cards) != len(cards) {
		return false
	}
	byIndex := make(map[string]ProposalCard, len(proposal.Cards))
	for _, card := range proposal.Cards {
		byIndex[card.AuthIndex] = card
	}
	for _, card := range cards {
		stored, ok := byIndex[card.authIndex]
		if !ok || stored.Target != card.target {
			return false
		}
	}
	return true
}

func readingsAdvanced(proposal Proposal, cards []workCard) bool {
	byIndex := make(map[string]workCard, len(cards))
	for _, card := range cards {
		byIndex[card.authIndex] = card
	}
	for _, stored := range proposal.Cards {
		current, ok := byIndex[stored.AuthIndex]
		if !ok || current.observedAtMS <= stored.ObservedAtMS {
			return false
		}
	}
	return true
}

func (s *Service) saveProposal(ctx context.Context, work poolWork, nowMS int64) error {
	cards := make([]ProposalCard, 0, len(work.cards))
	for _, card := range work.cards {
		cards = append(cards, ProposalCard{
			AuthIndex:    card.authIndex,
			Name:         card.name,
			Current:      card.current,
			Target:       card.target,
			ObservedAtMS: card.observedAtMS,
		})
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].AuthIndex < cards[j].AuthIndex })
	return s.store.SaveManagedProposal(ctx, Proposal{
		PoolID:      work.pool.ID,
		Provider:    work.pool.Provider,
		Cards:       cards,
		CreatedAtMS: nowMS,
		UpdatedAtMS: nowMS,
	})
}

func (s *Service) poolState(ctx context.Context, poolID, provider string) (PoolState, error) {
	state, found, err := s.store.GetManagedPool(ctx, poolID)
	if err != nil {
		return PoolState{}, err
	}
	if !found {
		return PoolState{PoolID: poolID, Provider: provider}, nil
	}
	return state, nil
}

func reasonText(code string) string {
	switch code {
	case ReasonNoAdvice:
		return "No usable lending advice right now"
	case ReasonReadingStale:
		return "The quota readings are stale"
	case ReasonAwaitingNextReading:
		return "Waiting for the next reading to confirm the change"
	case ReasonPoolInterval:
		return "Waiting for the pool interval"
	case ReasonWriteBusy:
		return "Another management write is in progress"
	case ReasonManualChange:
		return "A credential priority is not the value OMC last set"
	case ReasonOperatorPaused:
		return "Paused by the operator"
	case ReasonOperatorPauseAll:
		return "All managed providers were paused"
	case ReasonMasterSwitchOff:
		return "The master switch is off"
	case ReasonWriteFailed:
		return "A write failed after the retry"
	case ErrorCodeGatewayUnavailable:
		return "Could not reach CPA; no card was changed"
	case ErrorCodeRecordUnavailable:
		return "The write record could not be saved; no card was changed"
	case ReasonDailyLimit:
		return "A card reached its daily adjustment limit"
	case ReasonRestartUnverified:
		return "A write was interrupted by a restart and must be verified"
	case ReasonJoined:
		return "Managed hosting was just enabled"
	case ReasonAdjusted:
		return "The recommended order was applied"
	default:
		return ""
	}
}

func displayCardName(card quota.LendingCard) string {
	if card.DisplayName != "" {
		return card.DisplayName
	}
	return card.Name
}

func int64Ptr(value int64) *int64 { return &value }

func displayWorkCardName(card workCard) string {
	if card.displayName != "" {
		return card.displayName
	}
	return card.name
}

// clearStaleProposals drops every proposal for a pool in this provider that the
// current advice says has nothing to write. One pool staying busy must not keep
// another pool's stale confirmation alive.
func (s *Service) clearStaleProposals(ctx context.Context, provider string, pools []quota.LendingPool, works []poolWork) error {
	if len(works) == 0 {
		return s.clearProposals(ctx, provider, pools)
	}
	active := make(map[string]bool, len(works))
	for _, work := range works {
		active[work.pool.ID] = true
	}
	for _, pool := range pools {
		if active[pool.ID] {
			continue
		}
		if _, found, err := s.store.GetManagedProposal(ctx, pool.ID); err != nil {
			return err
		} else if found {
			if err := s.store.DeleteManagedProposal(ctx, pool.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// clearProposals forgets a pending confirmation when the pool no longer has a
// change to confirm. A change that flips away and back is a new change and must be
// observed twice again.
func (s *Service) clearProposals(ctx context.Context, provider string, pools []quota.LendingPool) error {
	if len(pools) == 0 {
		return s.store.DeleteManagedProposals(ctx, provider)
	}
	for _, pool := range pools {
		if _, found, err := s.store.GetManagedProposal(ctx, pool.ID); err != nil {
			return err
		} else if found {
			if err := s.store.DeleteManagedProposal(ctx, pool.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
