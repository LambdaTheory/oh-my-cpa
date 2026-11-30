package managed

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

func seedProposal(env *testEnv, cards ...ProposalCard) {
	env.store.proposals["codex:pro"] = Proposal{PoolID: "codex:pro", Provider: "codex", Cards: cards}
}

func confirmedProposal(env *testEnv, authIndex string, current, target int, firstObserved int64) {
	value := current
	seedProposal(env, ProposalCard{AuthIndex: authIndex, Name: authIndex + ".json", Current: &value, Target: target, ObservedAtMS: firstObserved})
}

func providerState(t *testing.T, env *testEnv) ProviderState {
	t.Helper()
	state, found, err := env.store.GetManagedProvider(context.Background(), "codex")
	if err != nil || !found {
		t.Fatalf("provider state: found=%v err=%v", found, err)
	}
	return state
}

// A change is not written on the reading that revealed it: the next reading must
// still say the same thing. This is the D3 rule that keeps one noisy read from
// reaching the real gateway.
func TestChangeWaitsForANewerReading(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))

	ctx := context.Background()
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("first reading must only propose, wrote %d times", env.writer.callCount())
	}
	if _, found, _ := env.store.GetManagedProposal(ctx, "codex:pro"); !found {
		t.Fatal("the first reading must leave a pending proposal")
	}

	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("the same reading must not confirm itself, wrote %d times", env.writer.callCount())
	}

	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 1 {
		t.Fatalf("a newer reading with the same result must write once, wrote %d", env.writer.callCount())
	}
	call := env.writer.lastCall()
	if call.Source != lending.SourceAuto || call.PoolID != "codex:pro" || len(call.Cards) != 1 || call.Cards[0].TargetPriority != 10 {
		t.Fatalf("unexpected write call: %+v", call)
	}
	if _, found, _ := env.store.GetManagedProposal(ctx, "codex:pro"); found {
		t.Fatal("the proposal must be gone after the write")
	}
	if state := providerState(t, env); state.State != StateRunning || state.NextEarliestMS == nil {
		t.Fatalf("after a write the provider must be running with a next earliest time: %+v", state)
	}
}

// A change that flips away must drop its confirmation: when it flips back it is a
// new change and needs a new pair of readings.
func TestFlippedAdviceDropsTheProposal(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	ctx := context.Background()

	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	env.service.RunOnce(ctx)
	if _, found, _ := env.store.GetManagedProposal(ctx, "codex:pro"); !found {
		t.Fatal("expected a proposal after the first change")
	}

	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)))
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("a balanced pool must not write, wrote %d", env.writer.callCount())
	}
	if _, found, _ := env.store.GetManagedProposal(ctx, "codex:pro"); found {
		t.Fatal("a proposal must not survive while the advice says there is nothing to change")
	}

	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("the change after the flip must be proposed again, wrote %d", env.writer.callCount())
	}
}

func TestPoolIntervalBlocksTheNextWrite(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	ctx := context.Background()
	recent := env.clock.Now().Add(-30 * time.Minute).UnixMilli()
	env.store.pools["codex:pro"] = PoolState{PoolID: "codex:pro", Provider: "codex", LastAdjustmentAtMS: &recent}
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))

	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("the pool interval must block a write, wrote %d", env.writer.callCount())
	}
	// S1: waiting for the pool interval is hosting, not standby; the reason code
	// says what it is waiting for.
	if state := providerState(t, env); state.State != StateRunning || state.ReasonCode != ReasonPoolInterval {
		t.Fatalf("expected running for the pool interval: %+v", state)
	}

	old := env.clock.Now().Add(-2 * time.Hour).UnixMilli()
	env.store.pools["codex:pro"] = PoolState{PoolID: "codex:pro", Provider: "codex", LastAdjustmentAtMS: &old}
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 1 {
		t.Fatalf("after the interval the write must happen, wrote %d", env.writer.callCount())
	}
}

// Q-8/R1: the cap stops the provider where the fourth adjustment would be
// written, not on the reading that first asks for it.
func TestDailyLimitWaitsForTheConfirmationBeforePausing(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.store.counts["a|2026-11-27"] = 3
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))

	ctx := context.Background()
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("a card at its daily limit must not be written, wrote %d", env.writer.callCount())
	}
	if state := providerState(t, env); state.State != StateRunning || state.ReasonCode != ReasonAwaitingNextReading {
		t.Fatalf("the cap must wait for the confirming reading: %+v", state)
	}

	// A newer reading still asks for the change, so a fourth adjustment is due
	// and the provider pauses instead of writing it.
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("a fourth adjustment must not be written, wrote %d", env.writer.callCount())
	}
	state := providerState(t, env)
	if state.State != StatePaused || state.ReasonCode != ReasonDailyLimit || state.ReasonValues.DailyCount != 3 {
		t.Fatalf("expected paused daily_limit: %+v", state)
	}
	// The cap is carried with the pause so both surfaces can name it.
	if state.ReasonValues.DailyLimit != 3 {
		t.Fatalf("the pause must carry the configured cap: %+v", state.ReasonValues)
	}
}

// The cap that reaches the status bar and Feishu is the value configured for this
// deployment, not the default: with the limit set to 5, a fifth adjustment is
// allowed and the sixth attempt pauses with "5", never "3".
func TestDailyLimitCarriesTheConfiguredCap(t *testing.T) {
	env := newTestEnv(t)
	options := DefaultOptions()
	options.CardDailyLimit = 5
	env.options = &options
	env.service = env.build()
	env.seedProvider(StateRunning)
	env.store.counts["a|2026-11-27"] = 5
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))

	ctx := context.Background()
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("a card at its configured cap must not be written, wrote %d", env.writer.callCount())
	}
	state := providerState(t, env)
	if state.State != StatePaused || state.ReasonCode != ReasonDailyLimit {
		t.Fatalf("expected paused at the configured cap: %+v", state)
	}
	if state.ReasonValues.DailyCount != 5 || state.ReasonValues.DailyLimit != 5 {
		t.Fatalf("the pause must name the count and the configured cap (5, not 3): %+v", state.ReasonValues)
	}
	events := env.notifier.snapshot()
	if len(events) != 1 || events[0].DailyCount != 5 || events[0].DailyLimit != 5 {
		t.Fatalf("the announcement must carry the configured cap: %+v", events)
	}
}

// Q-8: the cap counts completed adjustments, so the third one of the day still
// runs; only the attempt at a fourth pauses the provider.
func TestDailyLimitLetsTheThirdAdjustmentFinish(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.store.counts["a|2026-11-27"] = 2
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))

	ctx := context.Background()
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 1 {
		t.Fatalf("the third adjustment of the day must be written, wrote %d", env.writer.callCount())
	}
	if state := providerState(t, env); state.State != StateRunning || state.DailyLimitReached {
		t.Fatalf("finishing the third adjustment must keep hosting: %+v", state)
	}
	if env.store.counts["a|2026-11-27"] != 3 {
		t.Fatalf("the write must be counted: %+v", env.store.counts)
	}

	// A newer reading recommends another value; that would be a fourth adjustment
	// today, so the provider pauses at the write instead of writing it - after the
	// confirming reading, never on the first sight of the change.
	env.clock.Advance(time.Hour + time.Minute)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 10, 20, 3000)))
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 1 {
		t.Fatalf("a fourth adjustment must not be written, wrote %d", env.writer.callCount())
	}
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("the fourth adjustment waits for its confirming reading: %+v", state)
	}
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 10, 20, 4000)))
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 1 {
		t.Fatalf("a fourth adjustment must not be written, wrote %d", env.writer.callCount())
	}
	state := providerState(t, env)
	if state.State != StatePaused || state.ReasonCode != ReasonDailyLimit || state.ReasonValues.DailyCount != 3 {
		t.Fatalf("the attempt at a fourth adjustment must pause: %+v", state)
	}
	if state.ReasonValues.DailyLimit != 3 {
		t.Fatalf("the pause must carry the configured cap: %+v", state.ReasonValues)
	}
	if state.LastAdjustment == nil {
		t.Fatal("the pause must keep the last adjustment")
	}
}

// Q-8: resuming does not clear today's count, so the same cap pauses again - but
// the operator already saw that message today, and it must not be sent twice.
func TestDailyLimitNoticeIsNotRepeatedAfterResume(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.store.counts["a|2026-11-27"] = 3
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))

	ctx := context.Background()
	env.service.RunOnce(ctx)
	if state := providerState(t, env); state.State != StatePaused || state.ReasonCode != ReasonDailyLimit {
		t.Fatalf("expected paused at the cap: %+v", state)
	}
	if events := env.notifier.snapshot(); len(events) != 1 || events[0].ReasonCode != ReasonDailyLimit {
		t.Fatalf("the cap must be announced once: %+v", events)
	} else if events[0].DailyCount != 3 {
		// The cap is configurable: the notification must carry the real count, not
		// a fixed default the receiver would render as if it were the limit.
		t.Fatalf("the announcement must carry the card's daily count: %+v", events[0])
	}

	if _, err := env.service.Resume(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	// Resume recomputes from the current numbers, so the cap pauses again only
	// once a newer reading has confirmed the change it would write.
	env.service.RunOnce(ctx)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 3000)))
	env.service.RunOnce(ctx)
	if state := providerState(t, env); state.State != StatePaused || state.ReasonCode != ReasonDailyLimit {
		t.Fatalf("the cap still applies after a resume: %+v", state)
	}
	if events := env.notifier.snapshot(); len(events) != 1 {
		t.Fatalf("the same cap must not be announced twice in one day: %+v", events)
	}
}

// D4: a card that no longer holds the value OMC last set stops the whole provider,
// because the loop cannot tell an operator edit from a restart that lost the write.
func TestManualChangePausesTheProvider(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.store.baselines["a"] = Baseline{AuthIndex: "a", Name: "a.json", Provider: "codex", Priority: 10}
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 20, 10, 1000)))

	env.service.RunOnce(context.Background())
	if env.writer.callCount() != 0 {
		t.Fatalf("a manually edited card must not be written, wrote %d", env.writer.callCount())
	}
	state := providerState(t, env)
	if state.State != StatePaused || state.ReasonCode != ReasonManualChange {
		t.Fatalf("expected paused manual_priority_change: %+v", state)
	}
	values := state.ReasonValues
	if values.CardName != "a.json" || values.CurrentPriority == nil || *values.CurrentPriority != 20 ||
		values.LastSetPriority == nil || *values.LastSetPriority != 10 {
		t.Fatalf("the reason must name the card and both values: %+v", values)
	}
	events := env.notifier.snapshot()
	if len(events) != 1 || events[0].Kind != lending.NotifyPaused || events[0].ReasonCode != ReasonManualChange {
		t.Fatalf("expected one paused event: %+v", events)
	}
	card := events[0].Cards[0]
	if card.Name != "a.json" || card.OldPriority == nil || *card.OldPriority != 10 ||
		card.NewPriority == nil || *card.NewPriority != 20 {
		t.Fatalf("the paused event must carry last-set -> current: %+v", card)
	}
}

func TestWriteBusyIsNotAFailure(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		return WriteResult{Busy: true, Result: WriteNothingWritten, ReasonCode: "write_busy"}, nil
	}

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateRunning || state.ReasonCode != ReasonWriteBusy {
		t.Fatalf("a busy gateway is a wait, not a failure: %+v", state)
	}
	for _, event := range env.notifier.snapshot() {
		if event.Kind == lending.NotifyFailed || event.Kind == lending.NotifyPaused {
			t.Fatalf("write busies must not notify a pause or failure: %+v", event)
		}
	}

	env.writer.respond = nil
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 3000)))
	env.service.RunOnce(context.Background())
	if env.writer.callCount() != 2 {
		t.Fatalf("the next pass must retry the write, calls=%d", env.writer.callCount())
	}
}

func TestWriteFailureRetriesOnceThenPauses(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		return refusedWrite(request, "refused"), nil
	}

	env.service.RunOnce(context.Background())
	if env.writer.callCount() != 2 {
		t.Fatalf("one retry means two attempts, got %d", env.writer.callCount())
	}
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed {
		t.Fatalf("expected failed write_failed: %+v", state)
	}
	found := false
	for _, event := range env.notifier.snapshot() {
		if event.Kind == lending.NotifyFailed {
			found = true
		}
	}
	if !found {
		t.Fatal("a failure must notify")
	}
}

func TestWriteFailureRetrySucceeds(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(request WriteRequest, index int) (WriteResult, error) {
		if index == 1 {
			return refusedWrite(request, "refused"), nil
		}
		return successfulWrite(request, index), nil
	}

	env.service.RunOnce(context.Background())
	if env.writer.callCount() != 2 {
		t.Fatalf("expected a failed attempt and one retry, got %d", env.writer.callCount())
	}
	state := providerState(t, env)
	if state.State != StateRunning {
		t.Fatalf("a successful retry must leave the provider running: %+v", state)
	}
	if baseline := env.store.baselines["a"]; baseline.Priority != 10 {
		t.Fatalf("a successful retry must move the baseline to the new value: %+v", baseline)
	}
}

// G5: the engine returns ErrRecordUnavailable when the batch could not be stored.
// The adapter hands that error back unchanged, so the loop has to classify it as a
// record failure; blaming the gateway would tell the operator CPA was unreachable
// when the write itself may have landed.
func TestAnUnrecordedWriteErrorIsNotReportedAsTheGatewayBeingDown(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(WriteRequest, int) (WriteResult, error) {
		return WriteResult{}, fmt.Errorf("%w: apply batch", lending.ErrRecordUnavailable)
	}

	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("the first failed attempt must keep hosting for the retry: %+v", state)
	}
	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonValues.ErrorCode != ErrorCodeRecordUnavailable {
		t.Fatalf("the second failure must pause with the record cause: %+v", state)
	}
	if state.Reason != reasonText(ErrorCodeRecordUnavailable) {
		t.Fatalf("reason = %q, want the record-unavailable sentence", state.Reason)
	}
	for _, event := range env.notifier.snapshot() {
		if event.Kind == lending.NotifyFailed && event.ErrorCode != ErrorCodeRecordUnavailable {
			t.Fatalf("the failure notice blamed %q, want %q", event.ErrorCode, ErrorCodeRecordUnavailable)
		}
	}
}

// G8: the engine's card vocabulary is closed. A status outside it is not a skip:
// the card may have been written, so the loop reports unknown and pauses for
// review rather than letting the card fall out of every count.
func TestAnUnknownCardStatusIsTreatedAsUnknown(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		return WriteResult{
			Result:     WriteNothingWritten,
			ReasonCode: "mystery",
			Cards: []WriteCardResult{
				{AuthIndex: "a", Name: "a.json", Status: "teleported", TargetPriority: 10},
			},
		}, nil
	}

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonValues.ErrorCode != ErrorCodeUnknown {
		t.Fatalf("an unrecognized card status must pause as unknown: %+v", state)
	}
	for _, event := range env.notifier.snapshot() {
		if event.Kind == lending.NotifyFailed && event.ErrorCode != ErrorCodeUnknown {
			t.Fatalf("failure notice = %q, want %q", event.ErrorCode, ErrorCodeUnknown)
		}
	}
}

// G11: the "owes one retry" flag belongs to the next attempt after a failure, not
// to the provider forever. A stretch of passes with nothing to write expires it,
// so a later failure still gets the one retry AC-43 promises.
func TestWriteFailureRetryFlagExpiresAcrossIdlePasses(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(WriteRequest, int) (WriteResult, error) {
		return WriteResult{Result: WriteNothingWritten, ReasonCode: ReasonGatewayUnavailable}, nil
	}

	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("the first failure must keep hosting for the retry: %+v", state)
	}

	// Two passes with a balanced pool: nothing to write, so the marker expires.
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 0)))
	env.service.RunOnce(context.Background())
	env.service.RunOnce(context.Background())

	// A new change needs two readings again, then fails. That failure is a first
	// failure and must still keep hosting for its own retry.
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 3000)))
	env.service.RunOnce(context.Background())
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 4000)))
	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("a failure after idle passes must still owe one retry: %+v", state)
	}
	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonValues.ErrorCode != ErrorCodeGatewayUnavailable {
		t.Fatalf("the second failure must pause with the cause: %+v", state)
	}
}

func TestPartialWritePausesAsFailure(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 1000),
		needsChangeCard("b", "b.json", 0, 20, 1000),
	))
	env.writer.respond = func(request WriteRequest, index int) (WriteResult, error) {
		cards := []WriteCardResult{
			{AuthIndex: "a", Name: "a.json", Status: CardApplied, TargetPriority: 10, NewPriority: intPtr(10)},
			{AuthIndex: "b", Name: "b.json", Status: CardRefused, TargetPriority: 20, ErrorCode: "refused"},
		}
		return WriteResult{BatchID: "batch-partial", Result: WritePartial, Cards: cards}, nil
	}

	// Two readings establish the proposal; the second is where the write happens.
	env.service.RunOnce(context.Background())
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 2000),
		needsChangeCard("b", "b.json", 0, 20, 2000),
	))
	env.service.RunOnce(context.Background())
	if env.writer.callCount() != 2 {
		t.Fatalf("a partial write retries only the failed card, calls=%d", env.writer.callCount())
	}
	if last := env.writer.lastCall(); len(last.Cards) != 1 || last.Cards[0].AuthIndex != "b" {
		t.Fatalf("the retry must carry only the card that failed: %+v", last.Cards)
	}
	state := providerState(t, env)
	if state.State != StateFailed || state.LastAdjustment == nil {
		t.Fatalf("a partial write must pause as failed and keep what was written: %+v", state)
	}
	if baseline := env.store.baselines["a"]; baseline.Priority != 10 {
		t.Fatalf("the applied card must be recorded: %+v", baseline)
	}
}

// A write-busy answer is not a failure, and once a newer reading has confirmed the
// target the next pass must retry without waiting for a third reading.
func TestConfirmedProposalRetriesAfterBusy(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	env.service.RunOnce(context.Background())

	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(WriteRequest, int) (WriteResult, error) { return WriteResult{}, ErrWriteBusy }
	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning || state.ReasonCode != ReasonWriteBusy {
		t.Fatalf("the first confirmed attempt must park as write_busy while hosting: %+v", state)
	}
	if !env.store.proposals["codex:pro"].Confirmed {
		t.Fatalf("the confirmed proposal must survive the busy answer")
	}

	env.writer.respond = nil
	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning || state.ReasonCode != ReasonAdjusted {
		t.Fatalf("the retry must write without a new reading: %+v", state)
	}
	if env.writer.callCount() != 2 {
		t.Fatalf("expected the busy attempt and one retry, calls=%d", env.writer.callCount())
	}
}

func TestWriteBusyErrorIsAWait(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(WriteRequest, int) (WriteResult, error) { return WriteResult{}, ErrWriteBusy }

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateRunning || state.ReasonCode != ReasonWriteBusy {
		t.Fatalf("a busy error must become a wait while hosting: %+v", state)
	}
}

func TestNoAdviceGoesIdleAndStaleNamesTheReading(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(quota.LendingPool{
		ID: "codex:pro", Provider: "codex", PlanType: "pro", State: quota.LendingStateNoAdvice,
		Cards: []quota.LendingCard{holdCard("a", "a.json", quota.LendingReasonReadingStale)},
	})

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateIdle || state.ReasonCode != ReasonReadingStale {
		t.Fatalf("a stale reading must be named: %+v", state)
	}
}

func TestBalancedPoolStaysRunning(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateIdle)
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)))

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateRunning {
		t.Fatalf("a balanced pool has usable advice and is running: %+v", state)
	}
}

func TestAdviceReadFailureLeavesStateAlone(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.adviceErr = errors.New("cpa unreachable")

	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("a failed advice read is not evidence for a change: %+v", state)
	}
	if env.writer.callCount() != 0 {
		t.Fatalf("no advice means no write, wrote %d", env.writer.callCount())
	}
}

func refusedWrite(request WriteRequest, code string) WriteResult {
	cards := make([]WriteCardResult, 0, len(request.Cards))
	for index, card := range request.Cards {
		status := CardNotAttempted
		if index == 0 {
			status = CardRefused
		}
		cards = append(cards, WriteCardResult{
			AuthIndex:      card.AuthIndex,
			Name:           card.Name,
			Status:         status,
			OldPriority:    card.CurrentPriority,
			TargetPriority: card.TargetPriority,
			ErrorCode:      code,
		})
	}
	return WriteResult{Result: WriteNothingWritten, ReasonCode: "refused", Cards: cards}
}

func intPtr(value int) *int { return &value }

// exchangeWrite models a swap: the first card lowers (and changes the group
// maximum), the second is refused. Every retry answers skipped because the engine
// recomputes the refused card as no longer needing a change.
func exchangeWrite(request WriteRequest, index int) (WriteResult, error) {
	if index > 1 {
		cards := make([]WriteCardResult, 0, len(request.Cards))
		for _, card := range request.Cards {
			cards = append(cards, WriteCardResult{
				AuthIndex:      card.AuthIndex,
				Name:           card.Name,
				Status:         CardSkippedNotEligible,
				OldPriority:    card.CurrentPriority,
				TargetPriority: card.TargetPriority,
			})
		}
		return WriteResult{Result: WriteNothingWritten, ReasonCode: "none_eligible", Cards: cards}, nil
	}
	cards := make([]WriteCardResult, 0, len(request.Cards))
	for i, card := range request.Cards {
		status := CardApplied
		if i > 0 {
			status = CardRefused
		}
		cards = append(cards, WriteCardResult{
			AuthIndex:      card.AuthIndex,
			Name:           card.Name,
			Status:         status,
			OldPriority:    card.CurrentPriority,
			TargetPriority: card.TargetPriority,
			ErrorCode:      "refused",
		})
	}
	return WriteResult{BatchID: "batch-exchange", Result: WritePartial, ReasonCode: "refused", Cards: cards}, nil
}

// C2: a swap whose second card is refused must not look successful just because
// the retry skipped it. The pass pauses and reports the real failure.
func TestExchangeRetrySkippedCardStillPauses(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 10, 10, 1000),
		needsChangeCard("b", "b.json", 20, 10, 1000),
	))
	env.writer.respond = exchangeWrite

	env.service.RunOnce(context.Background())
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 10, 10, 2000),
		needsChangeCard("b", "b.json", 20, 10, 2000),
	))
	env.service.RunOnce(context.Background())

	if env.writer.callCount() < 2 {
		t.Fatalf("the swapped write must attempt a retry, calls=%d", env.writer.callCount())
	}
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed {
		t.Fatalf("a skipped retry must pause as failed: %+v", state)
	}
	if state.ReasonValues.ErrorCode != ErrorCodeRefused {
		t.Fatalf("the pause must carry the original failure code, got %q", state.ReasonValues.ErrorCode)
	}
	notified := false
	for _, event := range env.notifier.snapshot() {
		if event.Kind == lending.NotifyFailed {
			notified = true
		}
	}
	if !notified {
		t.Fatal("a skipped retry must notify the operator")
	}
}

// C2 (uncertain variant): the refused card comes back unknown and the retry skips
// it; the pass still pauses.
func TestExchangeRetrySkippedUnknownCardStillPauses(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 10, 10, 1000),
		needsChangeCard("b", "b.json", 20, 10, 1000),
	))
	env.writer.respond = func(request WriteRequest, index int) (WriteResult, error) {
		if index > 1 {
			return exchangeWrite(request, index)
		}
		cards := []WriteCardResult{
			{AuthIndex: "a", Name: "a.json", Status: CardApplied, TargetPriority: 10, NewPriority: intPtr(10)},
			{AuthIndex: "b", Name: "b.json", Status: CardUnknown, TargetPriority: 10, ErrorCode: "unknown"},
		}
		return WriteResult{BatchID: "batch-uncertain", Result: WritePartial, ReasonCode: "unknown", Cards: cards}, nil
	}

	env.service.RunOnce(context.Background())
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 10, 10, 2000),
		needsChangeCard("b", "b.json", 20, 10, 2000),
	))
	env.service.RunOnce(context.Background())

	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed {
		t.Fatalf("a skipped uncertain retry must pause as failed: %+v", state)
	}
	if state.ReasonValues.ErrorCode != ErrorCodeUnknown {
		t.Fatalf("the pause must carry the unknown code, got %q", state.ReasonValues.ErrorCode)
	}
}

// C2 (control): a retry that truly writes or reads the value already in place
// still continues without pausing.
func TestExchangeRetryAppliedStillContinues(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 10, 10, 1000),
		needsChangeCard("b", "b.json", 20, 10, 1000),
	))
	env.writer.respond = func(request WriteRequest, index int) (WriteResult, error) {
		if index == 1 {
			return exchangeWrite(request, index)
		}
		return successfulWrite(request, index), nil
	}

	env.service.RunOnce(context.Background())
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 10, 10, 2000),
		needsChangeCard("b", "b.json", 20, 10, 2000),
	))
	env.service.RunOnce(context.Background())

	state := providerState(t, env)
	if state.State == StateFailed {
		t.Fatalf("a retry that wrote the card must not pause: %+v", state)
	}
}
