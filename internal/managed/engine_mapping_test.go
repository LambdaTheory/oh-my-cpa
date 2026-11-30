package managed

import (
	"context"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// R5: a write the engine could not confirm is not retried blind. The next attempt
// goes back through the engine, which reads the live value first; when the value
// already arrived, the card is in effect and nothing is written again.
func TestAnUncertainCardIsRetriedByReadingTheLiveValue(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(_ WriteRequest, index int) (WriteResult, error) {
		if index == 1 {
			return WriteResult{BatchID: "batch-1", Result: WriteNothingWritten, ReasonCode: "unknown",
				Cards: []WriteCardResult{{AuthIndex: "a", Name: "a.json", Status: CardUnknown,
					OldPriority: intPtr(0), TargetPriority: 10}}}, nil
		}
		return WriteResult{BatchID: "batch-2", Result: WriteNothingWritten, ReasonCode: "none_eligible",
			Cards: []WriteCardResult{{AuthIndex: "a", Name: "a.json", Status: CardAlreadyApplied,
				OldPriority: intPtr(10), TargetPriority: 10, NewPriority: intPtr(10)}}}, nil
	}

	env.service.RunOnce(context.Background())
	if calls := env.writer.callCount(); calls != 2 {
		t.Fatalf("an uncertain card must be retried once, wrote %d times", calls)
	}
	state := providerState(t, env)
	if state.State != StateRunning {
		t.Fatalf("a retry that read the value it wanted keeps hosting: %+v", state)
	}
	if state.LastAdjustment == nil || len(state.LastAdjustment.Cards) != 1 || state.LastAdjustment.Cards[0].NewPriority != 10 {
		t.Fatalf("the settled value must be the last adjustment: %+v", state.LastAdjustment)
	}
	if count := env.store.counts["a|2026-11-27"]; count != 0 {
		t.Fatalf("a retry that wrote nothing must not use one of the day's three, used %d", count)
	}
}

// R5: the retry is the only second chance. A card that is still uncertain after it
// pauses the provider with the uncertain code, so neither the status bar nor the
// notification can claim nothing was written.
func TestACardStillUncertainAfterTheRetryPauses(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(_ WriteRequest, _ int) (WriteResult, error) {
		return WriteResult{BatchID: "batch-1", Result: WriteNothingWritten, ReasonCode: "unknown",
			Cards: []WriteCardResult{{AuthIndex: "a", Name: "a.json", Status: CardUnknown,
				OldPriority: intPtr(0), TargetPriority: 10}}}, nil
	}

	env.service.RunOnce(context.Background())
	if calls := env.writer.callCount(); calls != 2 {
		t.Fatalf("the loop must retry exactly once, wrote %d times", calls)
	}
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed || state.ReasonValues.ErrorCode != CardUnknown {
		t.Fatalf("an uncertain result must pause as write_failed/unknown: %+v", state)
	}
	events := env.notifier.snapshot()
	if len(events) != 1 || events[0].Kind != lending.NotifyFailed || events[0].ErrorCode != CardUnknown || events[0].Retried != 1 {
		t.Fatalf("the notification must name the uncertain result once: %+v", events)
	}
}

// R5: already_applied is success on its own, not only as a retry.
func TestAlreadyAppliedIsSuccess(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(_ WriteRequest, _ int) (WriteResult, error) {
		return WriteResult{BatchID: "batch-1", Result: WriteNothingWritten, ReasonCode: "none_eligible",
			Cards: []WriteCardResult{{AuthIndex: "a", Name: "a.json", Status: CardAlreadyApplied,
				OldPriority: intPtr(10), TargetPriority: 10, NewPriority: intPtr(10)}}}, nil
	}

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateRunning {
		t.Fatalf("already_applied is success: %+v", state)
	}
	if count := env.store.counts["a|2026-11-27"]; count != 0 {
		t.Fatalf("a card that was not written must not count against the day: %d", count)
	}
}

// R5: cards were written but their records could not be stored. The console and the
// gateway can disagree until a person checks, so the provider pauses and the event
// says the record is incomplete rather than that the write failed.
func TestABatchWithMissingRecordsPausesForReview(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		result := successfulWrite(request, 1)
		result.Result = WriteNeedsReview
		return result, nil
	}

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed || state.ReasonValues.ErrorCode != WriteNeedsReview {
		t.Fatalf("an unrecorded batch must pause as write_failed/needs_review: %+v", state)
	}
	events := env.notifier.snapshot()
	if len(events) != 2 || events[0].Kind != lending.NotifyAdjusted || events[1].Kind != lending.NotifyFailed || events[1].ErrorCode != WriteNeedsReview {
		t.Fatalf("the operator must hear the adjustment, then the review: %+v", events)
	}
}

// R13-adjacent startup rule: the engine closes a batch a previous process left
// running, before anything else decides what to do with the provider.
func TestStartupClosesTheEnginesInterruptedBatch(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.writer.recovered = 2
	env.writer.recoverErr = nil

	if err := env.service.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if env.writer.recoverCalls != 1 {
		t.Fatalf("startup must reconcile the engine's batch, called %d times", env.writer.recoverCalls)
	}

	env.writer.recoverErr = lending.ErrStoreUnavailable
	if err := env.service.Recover(context.Background()); err == nil {
		t.Fatal("a failed reconciliation must stop the loop rather than tick on")
	}
}

// Join only starts hosting when every card on the sheet was configured. A batch the
// engine calls success can still contain a card the pre-write check skipped, and a
// skipped card was not configured.
func TestJoinDoesNotStartWhenACardWasSkipped(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 1000),
		needsChangeCard("b", "b.json", 0, 20, 1000),
	))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		cards := make([]WriteCardResult, 0, len(request.Cards))
		for _, card := range request.Cards {
			if card.AuthIndex == "b" {
				cards = append(cards, WriteCardResult{AuthIndex: "b", Name: "b.json", Status: CardSkippedChanged,
					OldPriority: intPtr(0), TargetPriority: 20, ErrorCode: CardSkippedChanged})
				continue
			}
			value := card.TargetPriority
			cards = append(cards, WriteCardResult{AuthIndex: "a", Name: "a.json", Status: CardApplied,
				OldPriority: intPtr(0), TargetPriority: 10, NewPriority: &value})
		}
		return WriteResult{BatchID: "batch-join", Result: WriteSuccess, Cards: cards}, nil
	}

	result, err := env.service.Join(context.Background(), "codex", JoinRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Managed.State != StateNotManaged {
		t.Fatalf("a skipped card must leave hosting off: %+v", result.Managed)
	}
	if len(result.Applies) != 1 || len(result.Applies[0].Cards) != 2 {
		t.Fatalf("the sheet's per-card results must come back: %+v", result.Applies)
	}
	if _, found, err := env.store.GetManagedProvider(context.Background(), "codex"); err != nil || found {
		t.Fatalf("hosting was written anyway: found=%v err=%v", found, err)
	}
}

// The engine's internal refusal code is not a contract value: a card CPA refused is
// reported as "refused", so the status bar and the notification can pick the
// "CPA did not accept it" sentence rather than the readback one.
func TestARefusalIsReportedWithThePublicCode(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		return refusedWrite(request, lending.ErrorCPARejected), nil
	}

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonValues.ErrorCode != CardRefused {
		t.Fatalf("a refusal must pause as write_failed/refused: %+v", state)
	}
	events := env.notifier.snapshot()
	if len(events) == 0 || events[len(events)-1].ErrorCode != CardRefused {
		t.Fatalf("the notification must carry the public refusal code: %+v", events)
	}
	if events[len(events)-1].Retried != 1 {
		t.Fatalf("a refusal is retried once before pausing: %+v", events[len(events)-1])
	}
}

// The engine names a failed card its own way (cpa_rejected, write_unknown,
// identity_changed, interrupted). Neither the status bar nor Feishu has a sentence
// for those, so a failure is folded onto the contract's closed set by status alone,
// in one place, before either surface sees it.
func TestCardFailuresLandOnTheClosedErrorCodes(t *testing.T) {
	cases := []struct {
		name string
		card WriteCardResult
		want string
	}{
		{"refused", WriteCardResult{Status: CardRefused, ErrorCode: lending.ErrorCPARejected}, ErrorCodeRefused},
		{"refused with no engine code", WriteCardResult{Status: CardRefused}, ErrorCodeRefused},
		{"readback still old", WriteCardResult{Status: CardReadbackMismatch, ErrorCode: lending.ErrorReadbackMismatch}, ErrorCodeReadbackMismatch},
		{"timed out", WriteCardResult{Status: CardUnknown, ErrorCode: lending.ErrorWriteUnknown}, ErrorCodeUnknown},
		{"identity changed", WriteCardResult{Status: CardUnknown, ErrorCode: lending.ErrorIdentityChanged}, ErrorCodeUnknown},
		{"interrupted", WriteCardResult{Status: CardUnknown, ErrorCode: lending.ErrorInterrupted}, ErrorCodeUnknown},
		{"record not stored", WriteCardResult{Status: CardRecordFailed, ErrorCode: lending.ErrorRecordUnavailable}, ErrorCodeRecordUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t)
			env.seedProvider(StateRunning)
			confirmedProposal(env, "a", 0, 10, 1000)
			env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
			env.writer.respond = func(_ WriteRequest, _ int) (WriteResult, error) {
				card := tc.card
				card.AuthIndex = "a"
				card.Name = "a.json"
				card.OldPriority = intPtr(0)
				card.TargetPriority = 10
				return WriteResult{BatchID: "batch-1", Result: WriteNothingWritten, ReasonCode: "none_eligible",
					Cards: []WriteCardResult{card}}, nil
			}

			env.service.RunOnce(context.Background())
			state := providerState(t, env)
			if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed {
				t.Fatalf("%s must pause as write_failed: %+v", tc.name, state)
			}
			if state.ReasonValues.ErrorCode != tc.want {
				t.Fatalf("%s: the status bar received %q, want %q", tc.name, state.ReasonValues.ErrorCode, tc.want)
			}
			events := env.notifier.snapshot()
			if len(events) == 0 {
				t.Fatalf("%s: no failure notification", tc.name)
			}
			last := events[len(events)-1]
			if last.Kind != lending.NotifyFailed || last.ErrorCode != tc.want {
				t.Fatalf("%s: the notification carried %q, want %q", tc.name, last.ErrorCode, tc.want)
			}
			for _, internal := range []string{lending.ErrorCPARejected, lending.ErrorWriteUnknown, lending.ErrorIdentityChanged, lending.ErrorInterrupted} {
				if state.ReasonValues.ErrorCode == internal || last.ErrorCode == internal {
					t.Fatalf("%s: the engine's internal code %q leaked to a surface", tc.name, internal)
				}
			}
		})
	}
}

// The engine reports needs_review for a batch whose write result is uncertain and
// whose snapshot could not be stored either, so the batch can contain no applied
// card at all. The pause must not depend on one having landed, and the operator
// must not be told an adjustment happened.
func TestABatchWithNoAppliedCardCanStillNeedReview(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(_ WriteRequest, _ int) (WriteResult, error) {
		return WriteResult{BatchID: "batch-1", Result: WriteNeedsReview, ReasonCode: "snapshot_not_recorded",
			Cards: []WriteCardResult{{AuthIndex: "a", Name: "a.json", Status: CardUnknown,
				OldPriority: intPtr(0), TargetPriority: 10}}}, nil
	}

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed || state.ReasonValues.ErrorCode != ErrorCodeNeedsReview {
		t.Fatalf("a needs_review batch with no applied card must still pause: %+v", state)
	}
	events := env.notifier.snapshot()
	if len(events) != 1 || events[0].Kind != lending.NotifyFailed || events[0].ErrorCode != ErrorCodeNeedsReview {
		t.Fatalf("only the review must be announced, never an adjustment: %+v", events)
	}
}
