package managed

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// G10 F3: the confirmation sheet is authoritative. A join that names only one
// card must hand the engine exactly that line, not every card the projection
// says needs a change. The card left off the sheet is not configured.
func TestJoinWritesTheConfirmedSheetOnly(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 1000),
		needsChangeCard("b", "b.json", 0, 20, 1000),
	))
	current := 0
	result, err := env.service.Join(context.Background(), "codex", JoinRequest{Cards: []JoinCard{{
		PoolID:          "codex:pro",
		AuthIndex:       "a",
		Name:            "a.json",
		CurrentPriority: &current,
		TargetPriority:  10,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if env.writer.callCount() != 1 {
		t.Fatalf("the join must write one batch, wrote %d", env.writer.callCount())
	}
	called := env.writer.lastCall()
	if len(called.Cards) != 1 || called.Cards[0].AuthIndex != "a" || called.Cards[0].TargetPriority != 10 {
		t.Fatalf("the engine must receive the sheet, got %+v", called.Cards)
	}
	if called.PoolID != "codex:pro" || called.Source != lending.SourceManual {
		t.Fatalf("the sheet's pool and source must be kept: %+v", called)
	}
	if result.Managed.State != StateRunning {
		t.Fatalf("a settled sheet starts hosting: %+v", result.Managed)
	}
}

// G10: a needs_review batch is not retried automatically. The loop attempts the
// write once, pauses for review and leaves the engine alone: a second attempt
// would be another write on top of one whose record cannot be trusted.
func TestNeedsReviewIsNotRetriedAutomatically(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		result := successfulWrite(request, 1)
		result.Result = WriteNeedsReview
		result.ReasonCode = "snapshot_not_recorded"
		return result, nil
	}

	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateFailed {
		t.Fatalf("a review batch must pause the provider: %+v", state)
	}
	if calls := env.writer.callCount(); calls != 1 {
		t.Fatalf("a batch needing review must not be retried, calls=%d", calls)
	}

	// A later pass leaves the failed provider alone as well.
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 10, 20, 3000)))
	env.service.RunOnce(context.Background())
	if calls := env.writer.callCount(); calls != 1 {
		t.Fatalf("a failed provider is not ticked again, calls=%d", calls)
	}
}

// G10: only the loop's own writes count against a card's daily cap. A join is an
// operator click, so its write must not spend the day's budget.
func TestJoinDoesNotSpendTheDailyCap(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))

	if _, err := env.service.Join(context.Background(), "codex", JoinRequest{}); err != nil {
		t.Fatal(err)
	}
	if count := env.store.counts["a|2026-11-27"]; count != 0 {
		t.Fatalf("a join-time write must not be counted against the cap, count=%d", count)
	}
	// The cap still applies to the loop: three counted writes block a fourth.
	// The join just updated the pool's last adjustment, so the interval is moved
	// back first; otherwise the pass stops on the interval and never reaches the
	// cap check.
	env.store.counts["a|2026-11-27"] = 3
	past := env.clock.Now().Add(-2 * time.Hour).UnixMilli()
	env.store.pools["codex:pro"] = PoolState{PoolID: "codex:pro", Provider: "codex", LastAdjustmentAtMS: &past}
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 10, 20, 2000)))
	confirmedProposal(env, "a", 10, 20, 1500)
	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StatePaused || state.ReasonCode != ReasonDailyLimit {
		t.Fatalf("the loop's own writes still hit the cap: %+v", state)
	}
	if count := env.store.counts["a|2026-11-27"]; count != 3 {
		t.Fatalf("the blocked write must not be counted, count=%d", count)
	}
	if calls := env.writer.callCount(); calls != 1 {
		t.Fatalf("the cap must stop the write, calls=%d", calls)
	}
}

// G10: a notifier that returns an error is logged, not fatal. The loop must
// finish the pass, keep the state it decided on and run again.
func TestNotifierErrorDoesNotStopTheLoop(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.notifier.errs = []error{errors.New("feishu is down")}
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	env.service.RunOnce(context.Background())
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))

	env.service.RunOnce(context.Background())

	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("a failed notification must not change the outcome: %+v", state)
	}
	if calls := env.writer.callCount(); calls != 1 {
		t.Fatalf("the pass after a failed notification must still run, calls=%d", calls)
	}
	if events := env.notifier.snapshot(); len(events) != 1 {
		t.Fatalf("the event was still handed to the notifier: %+v", events)
	}
}
