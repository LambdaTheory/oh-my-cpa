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
	if !s.Configured() || s.writer == nil || s.advice == nil {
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
	settings, err := s.store.GetManagedSettings(ctx)
	if err != nil {
		return err
	}
	if !s.effective(settings.WebEnabled) {
		return s.pauseAllLocked(ctx, ReasonMasterSwitchOff, reasonText(ReasonMasterSwitchOff), ReasonValues{}, lending.SourceAuto, nil, nowMS)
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
	if len(works) == 0 {
		if err := s.clearProposals(ctx, state.Provider, pools); err != nil {
			return err
		}
		if noAdviceReason != "" {
			return s.setState(ctx, state, StateIdle, noAdviceReason, forceSave, nowMS)
		}
		return s.setState(ctx, state, StateRunning, ReasonNone, forceSave, nowMS)
	}

	changed, values, err := s.detectManualChange(ctx, pools)
	if err != nil {
		return err
	}
	if changed {
		return s.pauseLocked(ctx, state, ReasonManualChange, reasonText(ReasonManualChange), values, lending.SourceAuto, poolLabels(pools), nowMS)
	}

	day := s.dayKey(s.nowTime())
	if card, count, reached, err := s.dailyLimitReached(ctx, works, day); err != nil {
		return err
	} else if reached {
		values := ReasonValues{CardName: displayWorkCardName(card), AuthIndex: card.authIndex, DailyCount: count}
		return s.pauseLocked(ctx, state, ReasonDailyLimit, reasonText(ReasonDailyLimit), values, lending.SourceAuto, poolLabels(pools), nowMS)
	}

	blocked := ReasonNone
	wrote := false
	for _, work := range works {
		poolState, err := s.poolState(ctx, work.pool.ID, state.Provider)
		if err != nil {
			return err
		}
		if poolState.LastAdjustmentAtMS != nil && nowMS-*poolState.LastAdjustmentAtMS < s.options.PoolInterval.Milliseconds() {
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
		outcome, err := s.writePool(ctx, state, work, settings, nowMS)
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
		case outcome.reason != "" && blocked == ReasonNone:
			blocked = outcome.reason
		}
	}
	if wrote {
		return nil
	}
	if blocked == ReasonNone {
		blocked = ReasonAwaitingNextReading
	}
	return s.setState(ctx, state, StateIdle, blocked, forceSave, nowMS)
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
	reason string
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

	applied := cardsByStatus(final, work.cards, CardApplied)
	failed := cardsByStatus(final, work.cards, CardRefused, CardReadbackMismatch, CardRecordFailed)
	skippedChanged := cardsByStatus(final, work.cards, CardSkippedChanged)
	skippedAdvice := cardsByStatus(final, work.cards, CardSkippedAdvice, CardSkippedNotEligible)

	if len(applied) > 0 {
		limitCard, limitCount, err := s.recordApplied(ctx, state, work, applied, appliedBatchID, nowMS)
		if err != nil {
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
		if limitCard != nil {
			values := ReasonValues{CardName: limitCard.Name, AuthIndex: limitCard.AuthIndex, DailyCount: limitCount}
			if err := s.pauseLocked(ctx, state, ReasonDailyLimit, reasonText(ReasonDailyLimit), values, lending.SourceAuto, []string{poolLabel(work.pool)}, nowMS); err != nil {
				return writeOutcome{}, err
			}
			return writeOutcome{wrote: true, paused: true}, nil
		}
		if len(skippedChanged) > 0 {
			card := skippedChanged[0]
			lastSet, err := s.lastSetFor(ctx, card.AuthIndex)
			if err != nil {
				return writeOutcome{}, err
			}
			values := ReasonValues{CardName: card.Name, AuthIndex: card.AuthIndex, CurrentPriority: card.OldPriority, LastSetPriority: lastSet}
			if err := s.pauseLocked(ctx, state, ReasonManualChange, reasonText(ReasonManualChange), values, lending.SourceAuto, []string{poolLabel(work.pool)}, nowMS); err != nil {
				return writeOutcome{}, err
			}
			return writeOutcome{wrote: true, paused: true}, nil
		}
		if len(failed) > 0 {
			card := failed[0]
			target := card.TargetPriority
			values := ReasonValues{CardName: card.Name, AuthIndex: card.AuthIndex, CurrentPriority: card.OldPriority, TargetPriority: &target, ErrorCode: card.ErrorCode}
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
				CardName:        card.Name,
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
		values := ReasonValues{CardName: card.Name, AuthIndex: card.AuthIndex, CurrentPriority: card.OldPriority, TargetPriority: &target, ErrorCode: card.ErrorCode}
		if err := s.failLocked(ctx, state, reasonText(ReasonWriteFailed), values, []string{poolLabel(work.pool)}, lastResult.BatchID, attempt, nowMS); err != nil {
			return writeOutcome{}, err
		}
		if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{paused: true}, nil
	}

	if lastErr != nil {
		// A transport failure is not evidence that the cards changed; leave them for
		// the next pass, and do not count it as a failed adjustment.
		s.loggerOrDefault().Warn("managed lending write failed", "provider", state.Provider, "pool", work.pool.ID, "error", lastErr)
		if err := s.setState(ctx, state, StateIdle, ReasonAwaitingNextReading, true, nowMS); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{reason: ReasonAwaitingNextReading}, nil
	}

	switch lastResult.ReasonCode {
	case "gateway_unavailable", "advice_unavailable":
		if err := s.setState(ctx, state, StateIdle, ReasonAwaitingNextReading, true, nowMS); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{reason: ReasonAwaitingNextReading}, nil
	case "none_eligible":
		if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
			return writeOutcome{}, err
		}
		if err := s.setState(ctx, state, StateIdle, ReasonAwaitingNextReading, true, nowMS); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{reason: ReasonAwaitingNextReading}, nil
	}
	if len(skippedAdvice) > 0 {
		if err := s.store.DeleteManagedProposal(ctx, work.pool.ID); err != nil {
			return writeOutcome{}, err
		}
		if err := s.setState(ctx, state, StateIdle, ReasonAwaitingNextReading, true, nowMS); err != nil {
			return writeOutcome{}, err
		}
		return writeOutcome{reason: ReasonAwaitingNextReading}, nil
	}
	if err := s.setState(ctx, state, StateIdle, ReasonAwaitingNextReading, true, nowMS); err != nil {
		return writeOutcome{}, err
	}
	return writeOutcome{reason: ReasonAwaitingNextReading}, nil
}

func (s *Service) markBusy(ctx context.Context, state *ProviderState, nowMS int64) (writeOutcome, error) {
	if err := s.setState(ctx, state, StateIdle, ReasonWriteBusy, true, nowMS); err != nil {
		return writeOutcome{}, err
	}
	return writeOutcome{busy: true, reason: ReasonWriteBusy}, nil
}

func retryableCards(cards []workCard, final map[string]WriteCardResult) []workCard {
	out := make([]workCard, 0, len(cards))
	for _, card := range cards {
		switch final[card.authIndex].Status {
		case CardApplied, CardSkippedChanged, CardSkippedAdvice, CardSkippedNotEligible:
			continue
		default:
			out = append(out, card)
		}
	}
	return out
}

func retryAllowed(result WriteResult, err error, final map[string]WriteCardResult) bool {
	if err != nil {
		return true
	}
	switch result.Result {
	case WritePartial:
		return true
	case WriteNothingWritten:
		switch result.ReasonCode {
		case "all_changed", "none_eligible", "advice_unavailable", "gateway_unavailable":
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

func adjustmentCards(cards []WriteCardResult) []AdjustmentCard {
	out := make([]AdjustmentCard, 0, len(cards))
	for _, card := range cards {
		value := card.TargetPriority
		if card.NewPriority != nil {
			value = *card.NewPriority
		}
		out = append(out, AdjustmentCard{AuthIndex: card.AuthIndex, Name: card.Name, OldPriority: card.OldPriority, NewPriority: value})
	}
	return out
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
			Name:        card.Name,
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

func (s *Service) recordApplied(ctx context.Context, state *ProviderState, work poolWork, applied []WriteCardResult, batchID string, nowMS int64) (*WriteCardResult, int, error) {
	limitIndex := -1
	limitCount := 0
	day := s.dayKey(s.nowTime())
	for index := range applied {
		card := &applied[index]
		newPriority := card.TargetPriority
		if card.NewPriority != nil {
			newPriority = *card.NewPriority
		}
		if err := s.store.UpsertPriorityBaseline(ctx, Baseline{
			AuthIndex:   card.AuthIndex,
			Name:        card.Name,
			Provider:    state.Provider,
			Priority:    newPriority,
			Source:      lending.SourceAuto,
			BatchID:     batchID,
			UpdatedAtMS: nowMS,
		}); err != nil {
			return nil, 0, err
		}
		count, err := s.store.IncrementCardDailyCount(ctx, card.AuthIndex, day, nowMS)
		if err != nil {
			return nil, 0, err
		}
		if s.options.CardDailyLimit > 0 && count >= s.options.CardDailyLimit && limitIndex < 0 {
			limitIndex = index
			limitCount = count
		}
	}
	poolState, err := s.poolState(ctx, work.pool.ID, state.Provider)
	if err != nil {
		return nil, 0, err
	}
	poolState.LastAdjustmentAtMS = int64Ptr(nowMS)
	poolState.LastBatchID = batchID
	poolState.Provider = state.Provider
	poolState.UpdatedAtMS = nowMS
	if err := s.store.SaveManagedPool(ctx, poolState); err != nil {
		return nil, 0, err
	}
	next := nowMS + s.options.PoolInterval.Milliseconds()
	state.LastAdjustment = &Adjustment{
		OccurredAtMS: nowMS,
		BatchID:      batchID,
		Source:       lending.SourceAuto,
		Reason:       "The recommended order changed",
		Cards:        adjustmentCards(applied),
	}
	state.NextEarliestMS = &next
	state.DailyLimitReached = limitIndex >= 0
	if limitIndex >= 0 {
		card := applied[limitIndex]
		return &card, limitCount, nil
	}
	return nil, 0, nil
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
	indexes := make([]string, 0)
	for _, pool := range pools {
		for _, card := range pool.Cards {
			indexes = append(indexes, card.AuthIndex)
		}
	}
	baselines, err := s.store.ListPriorityBaselines(ctx, indexes)
	if err != nil {
		return false, ReasonValues{}, err
	}
	for _, pool := range pools {
		for _, card := range pool.Cards {
			if !card.PriorityKnown || card.Priority == nil {
				continue
			}
			baseline, ok := baselines[card.AuthIndex]
			if !ok {
				continue
			}
			if baseline.Priority != *card.Priority {
				current := *card.Priority
				lastSet := baseline.Priority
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
	baselines, err := s.store.ListPriorityBaselines(ctx, []string{authIndex})
	if err != nil {
		return nil, err
	}
	if baseline, ok := baselines[authIndex]; ok {
		value := baseline.Priority
		return &value, nil
	}
	return nil, nil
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
