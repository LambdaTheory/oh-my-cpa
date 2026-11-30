package managed

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

// These tests pin the rules from the managed-core review that are about the loop's
// own state machine, not about the write engine. Each one fails on the code as it
// was before the review: the loop used to fall back to standby whenever it was
// waiting, kept a stale confirmation in one pool of a provider, named cards by
// their file name, and treated an undelivered write as "wait for the next reading".

// S1: hosting with usable advice, even while waiting for the confirming reading.
func TestAwaitingTheSecondReadingStaysHosted(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateRunning || state.ReasonCode != ReasonAwaitingNextReading {
		t.Fatalf("waiting for the confirming reading must stay hosted: %+v", state)
	}
	floor := env.clock.Now().Add(env.service.Options().ReadingInterval).UnixMilli()
	if state.NextEarliestMS == nil || *state.NextEarliestMS != floor {
		t.Fatalf("the status bar needs the lower bound %d: %+v", floor, state.NextEarliestMS)
	}
}

// S2: one pool with usable advice keeps the whole provider hosted.
func TestOneUsablePoolKeepsTheProviderHosted(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	stale := quota.LendingPool{
		ID: "codex:plus", Provider: "codex", PlanType: "plus", State: quota.LendingStateNoAdvice,
		Cards: []quota.LendingCard{holdCard("b", "b.json", quota.LendingReasonReadingStale)},
	}

	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)), stale)
	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("a balanced pool is usable advice: %+v", state)
	}

	env.advice = adviceWith(stale)
	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateIdle || state.ReasonCode != ReasonReadingStale {
		t.Fatalf("no usable advice in any pool is standby: %+v", state)
	}
}

// S6: "next earliest" is a lower bound. It is never sooner than one reading
// interval, and never sooner than the pool interval after the last adjustment.
func TestNextEarliestIsOnlyALowerBound(t *testing.T) {
	env := newTestEnv(t)
	options := DefaultOptions()
	options.LoopInterval = time.Millisecond
	env.options = &options
	env.service = env.build()
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)))

	env.service.RunOnce(context.Background())
	want := env.clock.Now().Add(options.ReadingInterval).UnixMilli()
	if state := providerState(t, env); state.NextEarliestMS == nil || *state.NextEarliestMS != want {
		t.Fatalf("without a last adjustment the bound is now + one reading (%d): %+v", want, state.NextEarliestMS)
	}

	recent := env.clock.Now().Add(-5 * time.Minute).UnixMilli()
	env.store.pools["codex:pro"] = PoolState{PoolID: "codex:pro", Provider: "codex", LastAdjustmentAtMS: &recent}
	env.service.RunOnce(context.Background())
	want = recent + options.PoolInterval.Milliseconds()
	if state := providerState(t, env); state.NextEarliestMS == nil || *state.NextEarliestMS != want {
		t.Fatalf("the pool interval after the last write wins when it is later (%d): %+v", want, state.NextEarliestMS)
	}
}

// O2: a pool that has never been adjusted is part of the minimum. Skipping it
// made the provider's bound later than it can act: the other pool's pool interval
// (now + 55 minutes) instead of one reading interval (now + 30).
func TestNextEarliestCountsANeverAdjustedPool(t *testing.T) {
	env := newTestEnv(t)
	options := DefaultOptions()
	options.LoopInterval = time.Millisecond
	env.options = &options
	env.service = env.build()
	env.seedProvider(StateRunning)
	recent := env.clock.Now().Add(-5 * time.Minute).UnixMilli()
	env.store.pools["codex:pro"] = PoolState{PoolID: "codex:pro", Provider: "codex", LastAdjustmentAtMS: &recent}
	env.advice = adviceWith(
		codexPool(balancedCard("a", "a.json", 10)),
		codexPlusPool(balancedCard("b", "b.json", 10)),
	)

	env.service.RunOnce(context.Background())
	want := env.clock.Now().Add(options.ReadingInterval).UnixMilli()
	if state := providerState(t, env); state.NextEarliestMS == nil || *state.NextEarliestMS != want {
		t.Fatalf("the never-adjusted pool keeps the bound at now + one reading (%d): %+v", want, state.NextEarliestMS)
	}
}

// F7: a pool that stops needing a change loses its confirmation even when another
// pool of the same provider is still writing.
func TestOnePoolLosingItsChangeDropsThatPoolsProposal(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	ctx := context.Background()
	env.advice = adviceWith(
		codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)),
		codexPlusPool(needsChangeCard("b", "b.json", 0, 20, 1000)),
	)
	env.service.RunOnce(ctx)
	if _, found, _ := env.store.GetManagedProposal(ctx, "codex:pro"); !found {
		t.Fatal("the first reading must propose the pro pool")
	}
	if _, found, _ := env.store.GetManagedProposal(ctx, "codex:plus"); !found {
		t.Fatal("the first reading must propose the plus pool")
	}

	env.advice = adviceWith(
		codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)),
		codexPlusPool(balancedCard("b", "b.json", 20)),
	)
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 1 || env.writer.lastCall().PoolID != "codex:pro" {
		t.Fatalf("only the pool that still needs a change may be written: %+v", env.writer.calls)
	}
	if _, found, _ := env.store.GetManagedProposal(ctx, "codex:plus"); found {
		t.Fatal("a pool that no longer needs a change must drop its proposal")
	}

	// The same numbers coming back are a new change and must be observed twice.
	env.advice = adviceWith(
		codexPool(balancedCard("a", "a.json", 10)),
		codexPlusPool(needsChangeCard("b", "b.json", 0, 20, 3000)),
	)
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 1 {
		t.Fatalf("a dropped proposal must not be reused: %+v", env.writer.calls)
	}
	if proposal, found, _ := env.store.GetManagedProposal(ctx, "codex:plus"); !found || proposal.Confirmed {
		t.Fatalf("the plus pool needs a fresh, unconfirmed proposal: %+v %v", proposal, found)
	}
}

// F8: everything the operator reads names the card the way the page does.
func TestEventsAndTheStatusBarUseTheDisplayName(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.writer.display = func(authIndex string) string {
		if authIndex == "a" {
			return "ops@acme-labs.example"
		}
		return ""
	}
	env.advice = adviceWith(codexPool(displayedCard("a", "a.json", "ops@acme-labs.example", 0, 10, 1000)))
	env.service.RunOnce(context.Background())

	env.advice = adviceWith(codexPool(displayedCard("a", "a.json", "ops@acme-labs.example", 0, 10, 2000)))
	env.service.RunOnce(context.Background())

	state := providerState(t, env)
	if state.LastAdjustment == nil || len(state.LastAdjustment.Cards) != 1 ||
		state.LastAdjustment.Cards[0].Name != "ops@acme-labs.example" {
		t.Fatalf("the status bar must show the page name: %+v", state.LastAdjustment)
	}
	events := env.notifier.snapshot()
	if len(events) != 1 || events[0].Kind != lending.NotifyAdjusted || len(events[0].Cards) != 1 ||
		events[0].Cards[0].Name != "ops@acme-labs.example" {
		t.Fatalf("the notification must show the page name: %+v", events)
	}
	if last := env.writer.lastCall(); last.Cards[0].Name != "a.json" {
		t.Fatalf("the request keeps the engine's own name: %+v", last.Cards[0])
	}
}

// S4: a write that never reached CPA changed no card. It is retried once on the
// next pass, then pauses with the cause, not with "wait for the next reading".
func TestUndeliveredWriteRetriesOnceThenPauses(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(WriteRequest, int) (WriteResult, error) {
		return WriteResult{}, errors.New("dial tcp 127.0.0.1:8317: connect: connection refused")
	}

	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("the first failed attempt must keep hosting for the retry: %+v", state)
	}
	if env.writer.callCount() != 1 {
		t.Fatalf("an unreachable gateway gets one attempt per pass, not a burst: %d", env.writer.callCount())
	}

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed || state.ReasonValues.ErrorCode != ErrorCodeGatewayUnavailable {
		t.Fatalf("the second failure must pause with the cause: %+v", state)
	}
	events := env.notifier.snapshot()
	if len(events) != 1 || events[0].Kind != lending.NotifyFailed || events[0].ErrorCode != ErrorCodeGatewayUnavailable {
		t.Fatalf("the failure must be announced once with its cause: %+v", events)
	}
}

// S4: the same for a write whose new values could not be recorded. Nothing was
// changed either, so the copy must say so rather than blame the card.
func TestUnrecordedWriteRetriesOnceThenPauses(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(WriteRequest, int) (WriteResult, error) {
		return WriteResult{Result: WriteNothingWritten, ReasonCode: ReasonRecordUnavailable}, nil
	}

	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("the first failed attempt must keep hosting for the retry: %+v", state)
	}
	if env.writer.callCount() != 1 {
		t.Fatalf("an unrecorded write gets one attempt per pass: %d", env.writer.callCount())
	}
	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonValues.ErrorCode != ErrorCodeRecordUnavailable {
		t.Fatalf("the second failure must pause with the record cause: %+v", state)
	}
}

// S4: a failed advice read inside the write window is not a write failure. It is
// "no usable advice right now", so the provider waits.
func TestAdviceFailureInTheWriteWindowIsNotAWriteFailure(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(WriteRequest, int) (WriteResult, error) {
		return WriteResult{Result: WriteNothingWritten, ReasonCode: ReasonAdviceUnavailable}, nil
	}

	env.service.RunOnce(context.Background())
	state := providerState(t, env)
	// O5: the write window re-read failed, so the provider has no usable advice
	// right now and waits in idle/no_advice - not running, and not a failure.
	if state.State != StateIdle || state.ReasonCode != ReasonNoAdvice {
		t.Fatalf("an unreadable advice is no advice, so the provider waits idle: %+v", state)
	}
	for _, event := range env.notifier.snapshot() {
		if event.Kind == lending.NotifyFailed {
			t.Fatalf("no failure may be announced: %+v", event)
		}
	}
}

// S3: turning the master switch off stops hosting and waiting only. A provider the
// operator paused, and one that failed, keep their state and the numbers the
// console shows about it.
func TestMasterSwitchOffLeavesPausedAndFailedAlone(t *testing.T) {
	env := newTestEnv(t)
	env.store.providers["running"] = ProviderState{Provider: "running", State: StateRunning}
	env.store.providers["idle"] = ProviderState{Provider: "idle", State: StateIdle}
	env.store.providers["paused"] = ProviderState{
		Provider: "paused", State: StatePaused, ReasonCode: ReasonOperatorPaused,
		ReasonValues: ReasonValues{CardName: "a.json"},
	}
	env.store.providers["failed"] = ProviderState{
		Provider: "failed", State: StateFailed, ReasonCode: ReasonWriteFailed,
		ReasonValues: ReasonValues{ErrorCode: ErrorCodeGatewayUnavailable},
	}
	env.store.settings.WebEnabled = false

	env.service.RunOnce(context.Background())

	for _, provider := range []string{"running", "idle"} {
		state, _, _ := env.store.GetManagedProvider(context.Background(), provider)
		if state.State != StatePaused || state.ReasonCode != ReasonMasterSwitchOff {
			t.Fatalf("%s must pause for the switch: %+v", provider, state)
		}
	}
	paused, _, _ := env.store.GetManagedProvider(context.Background(), "paused")
	if paused.State != StatePaused || paused.ReasonCode != ReasonOperatorPaused || paused.ReasonValues.CardName != "a.json" {
		t.Fatalf("an operator pause must survive the switch going off: %+v", paused)
	}
	failed, _, _ := env.store.GetManagedProvider(context.Background(), "failed")
	if failed.State != StateFailed || failed.ReasonValues.ErrorCode != ErrorCodeGatewayUnavailable {
		t.Fatalf("a failure must survive the switch going off: %+v", failed)
	}
	audits := env.auditEvents("lending.managed.pause")
	if len(audits) != 2 {
		t.Fatalf("only the two moved providers get a pause audit: %+v", audits)
	}
	if events := env.notifier.snapshot(); len(events) != 2 {
		t.Fatalf("only the two moved providers are announced: %+v", events)
	}
}

// F5: resuming adopts the numbers that are there now, so the edit that caused the
// pause does not pause it again on the next pass. A later edit still does.
func TestResumeAdoptsTheCurrentNumbers(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 20)))
	ctx := context.Background()
	if _, err := env.service.Join(ctx, "codex", JoinRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Pause(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	// Someone edited the card while it was paused.
	env.store.baselines["a"] = Baseline{AuthIndex: "a", Name: "a.json", Provider: "codex", Priority: 10}
	if _, err := env.service.Resume(ctx, "codex"); err != nil {
		t.Fatal(err)
	}

	env.service.RunOnce(ctx)
	state := providerState(t, env)
	if state.State == StatePaused || state.State == StateFailed {
		t.Fatalf("the edit made before the resume is the new starting point: %+v", state)
	}
	if baseline := env.store.baselines["a"]; baseline.Priority != 20 {
		t.Fatalf("the pass must adopt the current value: %+v", baseline)
	}

	// A second, later edit is someone else's change again.
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 30, 20, 3000)))
	env.service.RunOnce(ctx)
	if state := providerState(t, env); state.State != StatePaused || state.ReasonCode != ReasonManualChange {
		t.Fatalf("a later edit must pause again: %+v", state)
	}
}

// R9: an edit is only looked for when there is a change to write. A manual edit
// that the recommendation already agrees with keeps hosting.
func TestManualChangeWithoutPendingWorkKeepsHosting(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.store.baselines["a"] = Baseline{AuthIndex: "a", Name: "a.json", Provider: "codex", Priority: 10}
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 20)))

	env.service.RunOnce(context.Background())
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("nothing to write means no edit to detect: %+v", state)
	}
}

// M12: the loop only looks at providers it is hosting. A paused or failed provider
// is the operator's or an error's decision, and a pass must not touch it.
func TestLoopLeavesPausedAndFailedProvidersAlone(t *testing.T) {
	env := newTestEnv(t)
	env.store.providers["codex"] = ProviderState{Provider: "codex", State: StatePaused, ReasonCode: ReasonOperatorPaused}
	env.store.providers["claude"] = ProviderState{Provider: "claude", State: StateFailed, ReasonCode: ReasonWriteFailed}
	claude := quota.LendingPool{
		ID: "claude:max", Provider: "claude", PlanType: "max", State: quota.LendingStateAdvised,
		Cards: []quota.LendingCard{
			needsChangeCard("c", "c.json", 0, 10, 1000),
			balancedCard("__claude_anchor__", "__claude_anchor__.json", 100),
		},
	}
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)), claude)

	env.service.RunOnce(context.Background())
	if env.writer.callCount() != 0 {
		t.Fatalf("a paused or failed provider must not be written: %+v", env.writer.calls)
	}
	for provider, want := range map[string]string{"codex": ReasonOperatorPaused, "claude": ReasonWriteFailed} {
		state, _, _ := env.store.GetManagedProvider(context.Background(), provider)
		if state.State == StateRunning || state.ReasonCode != want {
			t.Fatalf("%s must keep its state: %+v", provider, state)
		}
	}
	if _, found, _ := env.store.GetManagedProposal(context.Background(), "codex:pro"); found {
		t.Fatal("a paused provider must not collect proposals")
	}
}

// Only a card the operator can change reaches the engine: a suggestion on a card
// the console cannot touch must not even become a proposal.
func TestACardThatCannotBeEditedIsNeverWritten(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	card := needsChangeCard("a", "a.json", 0, 10, 1000)
	card.CanEditPriority = false
	env.advice = adviceWith(codexPool(card))

	ctx := context.Background()
	env.service.RunOnce(ctx)
	if env.writer.callCount() != 0 {
		t.Fatalf("a locked card must not be written, wrote %d", env.writer.callCount())
	}
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("a locked card leaves hosting alone: %+v", state)
	}
	if _, found, err := env.store.GetManagedProposal(ctx, "codex:pro"); err != nil || found {
		t.Fatalf("a locked card must not get a proposal: found=%v err=%v", found, err)
	}
}

// F2: a panic inside a pass must not take the process down. The write that was in
// flight is reconciled like any other interrupted pass, and the next pass still runs.
func TestAPanicInThePassStopsHostingWithoutStoppingTheLoop(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(WriteRequest, int) (WriteResult, error) {
		panic("engine bug")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	manager := &Manager{Service: env.service, Interval: time.Hour, Logger: logger}

	ctx := context.Background()
	manager.tick(ctx, logger)

	state := providerState(t, env)
	if state.State != StateFailed || state.ReasonCode != ReasonWriteFailed || state.ReasonValues.ErrorCode != "internal_error" {
		t.Fatalf("a panicked pass must fail the provider, not the process: %+v", state)
	}

	// The loop is still alive: once the operator resumes, a later pass writes again.
	env.writer.respond = nil
	if _, err := env.service.Resume(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	manager.tick(ctx, logger)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 3000)))
	manager.tick(ctx, logger)
	if calls := env.writer.callCount(); calls != 2 {
		t.Fatalf("the loop must keep running after a panic, wrote %d", calls)
	}
	if state := providerState(t, env); state.State != StateRunning {
		t.Fatalf("the resumed provider is hosting again: %+v", state)
	}
}
