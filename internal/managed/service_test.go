package managed

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

func boolPtr(value bool) *bool { return &value }

func stringPtr(value string) *string { return &value }

func TestJoinWritesThenStartsManagement(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 1000),
		balancedCard("b", "b.json", 10),
	))

	result, err := env.service.Join(context.Background(), "codex", JoinRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Managed.State != StateRunning {
		t.Fatalf("a successful join with a write must be running: %+v", result.Managed)
	}
	if len(result.Applies) != 1 || result.Applies[0].Result != WriteSuccess || result.Applies[0].Source != lending.SourceManual {
		t.Fatalf("expected one successful manual batch: %+v", result.Applies)
	}
	if env.writer.callCount() != 1 {
		t.Fatalf("the join must write once, got %d", env.writer.callCount())
	}
	if baseline := env.store.baselines["a"]; baseline.Priority != 10 || baseline.Source != lending.SourceManual {
		t.Fatalf("the written card baseline must be the new value: %+v", baseline)
	}
	if baseline := env.store.baselines["b"]; baseline.Priority != 10 {
		t.Fatalf("a card that did not change is still baselined at its current value: %+v", baseline)
	}
	if _, found, _ := env.store.GetManagedPool(context.Background(), "codex:pro"); !found {
		t.Fatal("the pool must record the join-time write")
	}
	// The operator just clicked join and is looking at the result, so only the
	// background loop's own writes are worth a notification.
	if events := env.notifier.snapshot(); len(events) != 0 {
		t.Fatalf("a join-time write must not notify: %+v", events)
	}
}

// G1: a card the configure batch found already in place still records its
// baseline at the target. Adopting it from the older projection instead would
// make the next pass read OMC's own write as an operator edit.
func TestJoinKeepsTheBaselineOfAnAlreadyAppliedCard(t *testing.T) {
	env := newTestEnv(t)
	// The projection is one reading old: it still says 0, while the engine
	// re-reads the roster and finds the card already at the target.
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 1000),
		balancedCard("b", "b.json", 10),
	))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		result := successfulWrite(request, 1)
		for i := range result.Cards {
			result.Cards[i].Status = CardAlreadyApplied
		}
		return result, nil
	}

	if _, err := env.service.Join(context.Background(), "codex", JoinRequest{}); err != nil {
		t.Fatal(err)
	}
	if baseline := env.store.baselines["a"]; baseline.Priority != 10 {
		t.Fatalf("an already_applied card must keep the engine baseline at the target: %+v", baseline)
	}
}

// Q-7: usable advice is hosting even when every card already sits at its target.
// Idle means "no usable advice", not "nothing to change right now".
// F9: the join response's applies[] carries the same revert pointer as a single
// batch, so the page can offer "undo the batch just written" without guessing.
func TestJoinReturnsTheRevertPointer(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		result := successfulWrite(request, 1)
		result.Revert = &RevertInfo{Available: true, BatchID: result.BatchID, ExpiresAtMS: 1234}
		return result, nil
	}

	result, err := env.service.Join(context.Background(), "codex", JoinRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applies) != 1 || result.Applies[0].Revert == nil {
		t.Fatalf("the join response must carry the revert pointer: %+v", result.Applies)
	}
	revert := result.Applies[0].Revert
	if !revert.Available || revert.BatchID != "batch-1" || revert.ExpiresAtMS != 1234 {
		t.Fatalf("unexpected revert pointer: %+v", revert)
	}
}

func TestJoinWithoutChangesStillStartsRunning(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)))

	result, err := env.service.Join(context.Background(), "codex", JoinRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Managed.State != StateRunning || result.Managed.ReasonCode != ReasonJoined {
		t.Fatalf("a join with usable advice must be running/joined: %+v", result.Managed)
	}
	if result.Managed.NextEarliestMS == nil {
		t.Fatalf("a running join must publish the next earliest write: %+v", result.Managed)
	}
	if env.writer.callCount() != 0 || len(result.Applies) != 0 {
		t.Fatalf("nothing to configure means no write: calls=%d applies=%d", env.writer.callCount(), len(result.Applies))
	}
	if baseline := env.store.baselines["a"]; baseline.Priority != 10 {
		t.Fatalf("joining must baseline every card: %+v", baseline)
	}
}

func TestJoinDoesNotStartWhenConfigureFails(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 1000),
		needsChangeCard("b", "b.json", 0, 20, 1000),
	))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		return refusedWrite(request, "refused"), nil
	}

	result, err := env.service.Join(context.Background(), "codex", JoinRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Managed.State != StateNotManaged {
		t.Fatalf("a failed configure must not start management: %+v", result.Managed)
	}
	if len(result.Applies) != 1 || result.Applies[0].Result != WriteNothingWritten {
		t.Fatalf("the failure must be reported per pool: %+v", result.Applies)
	}
	if _, found, _ := env.store.GetManagedProvider(context.Background(), "codex"); found {
		t.Fatal("no provider row may exist after a failed configure")
	}
}

func TestJoinRejectsUnmanageableProviders(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	env.advice = adviceWith()
	if _, err := env.service.Join(ctx, "codex", JoinRequest{}); !errors.Is(err, ErrProviderNotManageable) {
		t.Fatalf("a provider with no pool must be refused, got %v", err)
	}

	env.advice = adviceWith(quota.LendingPool{
		ID: "antigravity:pro", Provider: "antigravity", PlanType: "pro", State: quota.LendingStateNoAdvice,
		Cards: []quota.LendingCard{holdCard("a", "a.json", quota.LendingReasonNoLongWindow)},
	})
	if _, err := env.service.Join(ctx, "antigravity", JoinRequest{}); !errors.Is(err, ErrProviderNotManageable) {
		t.Fatalf("a provider whose cards all lack a long window must be refused, got %v", err)
	}
}

// G6: the join response counts what the engine counts. already_applied is
// effective, unknown is a failure, and only skipped_* is skipped.
func TestJoinCountsMatchTheEngine(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 1000),
		needsChangeCard("b", "b.json", 0, 10, 1000),
		needsChangeCard("c", "c.json", 0, 10, 1000),
		needsChangeCard("d", "d.json", 0, 10, 1000),
	))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		return WriteResult{BatchID: "batch-counts", Result: WritePartial, Cards: []WriteCardResult{
			{AuthIndex: "a", Name: "a.json", Status: CardApplied, TargetPriority: 10, NewPriority: intPtr(10)},
			{AuthIndex: "b", Name: "b.json", Status: CardAlreadyApplied, TargetPriority: 10, NewPriority: intPtr(10)},
			{AuthIndex: "c", Name: "c.json", Status: CardSkippedChanged, TargetPriority: 10},
			{AuthIndex: "d", Name: "d.json", Status: CardUnknown, TargetPriority: 10},
		}}, nil
	}

	result, err := env.service.Join(context.Background(), "codex", JoinRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applies) != 1 {
		t.Fatalf("applies = %+v", result.Applies)
	}
	counts := result.Applies[0].Counts
	if counts.Applied != 2 || counts.Failed != 1 || counts.Skipped != 1 || counts.NotAttempted != 0 || counts.Requested != 4 {
		t.Fatalf("counts = %+v, want applied 2, failed 1, skipped 1, requested 4", counts)
	}
}

// G3: a batch the engine flagged for review may have left the target in CPA while
// its own record does not prove it. The join must not start hosting on that.
func TestJoinDoesNotStartOnAReviewBatch(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		result := successfulWrite(request, 1)
		result.Result = WriteNeedsReview
		result.ReasonCode = "snapshot_not_recorded"
		return result, nil
	}

	result, err := env.service.Join(context.Background(), "codex", JoinRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Managed.State != StateNotManaged {
		t.Fatalf("a needs_review batch must not start hosting: %+v", result.Managed)
	}
	if len(result.Applies) != 1 || result.Applies[0].Result != WriteNeedsReview {
		t.Fatalf("the review result must be reported per pool: %+v", result.Applies)
	}
}

// G7 correction: a provider whose readings are temporarily incomparable is still
// eligible. It joins into the loop's own standby state instead of being refused,
// writes nothing, and publishes no "next earliest" bound.
func TestJoinWithoutUsableAdviceStillStartsIdle(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(quota.LendingPool{
		ID: "codex:pro", Provider: "codex", PlanType: "pro", State: quota.LendingStateNoAdvice,
		Cards: []quota.LendingCard{holdCard("a", "a.json", quota.LendingReasonReadingStale)},
	})

	result, err := env.service.Join(context.Background(), "codex", JoinRequest{})
	if err != nil {
		t.Fatalf("an eligible provider with no usable advice must still join: %v", err)
	}
	if result.Managed.State != StateIdle || result.Managed.ReasonCode != ReasonReadingStale {
		t.Fatalf("the join must stand by with the loop's reason: %+v", result.Managed)
	}
	if result.Managed.NextEarliestMS != nil {
		t.Fatalf("a standby join publishes no next earliest: %+v", result.Managed)
	}
	if env.writer.callCount() != 0 || len(result.Applies) != 0 {
		t.Fatalf("a standby join writes nothing: calls=%d applies=%d", env.writer.callCount(), len(result.Applies))
	}
	stored, found, err := env.store.GetManagedProvider(context.Background(), "codex")
	if err != nil || !found || stored.State != StateIdle || stored.ReasonCode != ReasonReadingStale {
		t.Fatalf("the standby state must be the stored one: %+v found=%v err=%v", stored, found, err)
	}
}

// AC-38 still holds after the eligibility correction: a confirmation sheet whose
// advice expired before the write must not start hosting, and the engine's own
// re-check leaves the stale numbers unwritten.
func TestJoinWithAConfirmedSheetDoesNotStartWhenAdviceExpired(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(quota.LendingPool{
		ID: "codex:pro", Provider: "codex", PlanType: "pro", State: quota.LendingStateNoAdvice,
		Cards: []quota.LendingCard{holdCard("a", "a.json", quota.LendingReasonReadingStale)},
	})
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		cards := make([]WriteCardResult, 0, len(request.Cards))
		for _, card := range request.Cards {
			cards = append(cards, WriteCardResult{AuthIndex: card.AuthIndex, Name: card.Name,
				Status: CardSkippedAdvice, TargetPriority: card.TargetPriority, ErrorCode: CardSkippedAdvice})
		}
		return WriteResult{BatchID: "batch-expired", Result: WriteNothingWritten, Cards: cards}, nil
	}
	current := 0
	result, err := env.service.Join(context.Background(), "codex", JoinRequest{Cards: []JoinCard{{
		PoolID: "codex:pro", AuthIndex: "a", Name: "a.json", CurrentPriority: &current, TargetPriority: 10,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Managed.State != StateNotManaged {
		t.Fatalf("an expired confirmation must not start hosting: %+v", result.Managed)
	}
	if _, found, err := env.store.GetManagedProvider(context.Background(), "codex"); err != nil || found {
		t.Fatalf("hosting was written anyway: found=%v err=%v", found, err)
	}
}

func TestJoinRequiresTheMasterSwitch(t *testing.T) {
	env := newTestEnv(t)
	env.store.settings.WebEnabled = false
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)))

	if _, err := env.service.Join(context.Background(), "codex", JoinRequest{}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("join must be refused while the switch is off, got %v", err)
	}
}

func TestJoinRefusesASecondJoin(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)))

	if _, err := env.service.Join(context.Background(), "codex", JoinRequest{}); !errors.Is(err, ErrAlreadyManaged) {
		t.Fatalf("expected already managed, got %v", err)
	}
}

func TestJoinWithoutAWriterIsUnavailable(t *testing.T) {
	env := newTestEnv(t)
	env.service = New(Deps{
		Store:  env.store,
		Advice: func(context.Context) (quota.LendingResult, error) { return env.advice, nil },
		Now:    env.clock.Now,
	})
	if _, err := env.service.Join(context.Background(), "codex", JoinRequest{}); !errors.Is(err, ErrEngineUnavailable) {
		t.Fatalf("expected engine unavailable, got %v", err)
	}
}

func TestPauseResumeAndExit(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	if _, err := env.service.Join(context.Background(), "codex", JoinRequest{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	status, err := env.service.Pause(ctx, "codex")
	if err != nil || status.State != StatePaused || status.ReasonCode != ReasonOperatorPaused {
		t.Fatalf("pause: %+v %v", status, err)
	}

	status, err = env.service.Resume(ctx, "codex")
	if err != nil || status.State != StateRunning || status.ReasonCode != ReasonAwaitingNextReading {
		t.Fatalf("resume: %+v %v", status, err)
	}
	if state := providerState(t, env); !state.Rebaseline {
		t.Fatal("resume must ask the next pass to adopt the current values")
	}

	status, err = env.service.Exit(ctx, "codex")
	if err != nil || status.State != StateNotManaged {
		t.Fatalf("exit: %+v %v", status, err)
	}
	if _, found, _ := env.store.GetManagedProvider(ctx, "codex"); found {
		t.Fatal("exit must remove the provider row")
	}

	if _, err := env.service.Pause(ctx, "codex"); !errors.Is(err, ErrNotManaged) {
		t.Fatalf("pausing an exited provider must be refused, got %v", err)
	}
}

// Q-19: pausing, resuming, exiting and the emergency stop each leave one
// operator audit event naming the source, the reason and the provider. The status
// bar's own list stays a list of writes, not of control actions.
func TestControlActionsWriteAnAuditEvent(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	ctx := context.Background()

	if _, err := env.service.Pause(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Resume(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.PauseAll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Exit(ctx, "codex"); err != nil {
		t.Fatal(err)
	}

	for _, action := range []string{"lending.managed.pause", "lending.managed.resume", "lending.managed.pause_all", "lending.managed.exit"} {
		events := env.auditEvents(action)
		if len(events) != 1 {
			t.Fatalf("%s audit = %+v, want exactly one event", action, events)
		}
		event := events[0]
		if event.result != "success" || event.targetID != "codex" {
			t.Fatalf("%s audit = %+v", action, event)
		}
		if event.details["source"] != string(lending.SourceManual) || event.details["reason_code"] == "" {
			t.Fatalf("%s audit must carry its source and reason: %+v", action, event.details)
		}
	}
}

func TestResumeIsRefusedWhileTheSwitchIsOff(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StatePaused)
	env.store.providers["codex"] = ProviderState{Provider: "codex", State: StatePaused, ReasonCode: ReasonOperatorPaused}
	env.store.settings.WebEnabled = false
	if _, err := env.service.Resume(context.Background(), "codex"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("resume must be refused while the switch is off, got %v", err)
	}
}

// Q-5: the emergency stop moves hosting and waiting only. A paused or failed
// provider keeps its state and reason; the error's retry and revert pointers are
// what the operator needs, and "paused all" would overwrite them.
func TestPauseAllOnlyPausesRunningAndIdleProviders(t *testing.T) {
	env := newTestEnv(t)
	env.store.providers["codex"] = ProviderState{Provider: "codex", State: StateRunning}
	env.store.providers["claude"] = ProviderState{Provider: "claude", State: StateIdle}
	env.store.providers["paused"] = ProviderState{Provider: "paused", State: StatePaused, ReasonCode: ReasonOperatorPaused}
	env.store.providers["failed"] = ProviderState{Provider: "failed", State: StateFailed, ReasonCode: ReasonWriteFailed}

	states, err := env.service.PauseAll(context.Background())
	if err != nil || len(states) != 4 {
		t.Fatalf("pause all: %d %v", len(states), err)
	}
	byProvider := map[string]ProviderStatus{}
	for _, state := range states {
		byProvider[state.Provider] = state
	}
	for _, provider := range []string{"codex", "claude"} {
		if state := byProvider[provider]; state.State != StatePaused || state.ReasonCode != ReasonOperatorPauseAll {
			t.Fatalf("%s must pause: %+v", provider, state)
		}
	}
	if state := byProvider["paused"]; state.State != StatePaused || state.ReasonCode != ReasonOperatorPaused {
		t.Fatalf("an already paused provider must keep its reason: %+v", state)
	}
	if state := byProvider["failed"]; state.State != StateFailed || state.ReasonCode != ReasonWriteFailed {
		t.Fatalf("a failed provider must keep its error: %+v", state)
	}
	events := env.auditEvents("lending.managed.pause_all")
	if len(events) != 2 {
		t.Fatalf("pause all must audit only the two providers it moved: %+v", events)
	}
	for _, event := range events {
		if event.details["source"] != string(lending.SourceManual) || event.details["reason_code"] != ReasonOperatorPauseAll {
			t.Fatalf("the audit must carry its source and reason: %+v", event)
		}
	}
}

func TestTurningTheSwitchOffPausesAndDoesNotAutoResume(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	ctx := context.Background()

	view, err := env.service.UpdateSettings(ctx, SettingsUpdate{Enabled: boolPtr(false)})
	if err != nil || view.Enabled {
		t.Fatalf("turning off: %+v %v", view, err)
	}
	if state := providerState(t, env); state.State != StatePaused || state.ReasonCode != ReasonMasterSwitchOff {
		t.Fatalf("turning off must pause managed providers: %+v", state)
	}

	view, err = env.service.UpdateSettings(ctx, SettingsUpdate{Enabled: boolPtr(true)})
	if err != nil || !view.Enabled {
		t.Fatalf("turning on: %+v %v", view, err)
	}
	if state := providerState(t, env); state.State != StatePaused || state.ReasonCode != ReasonMasterSwitchOff {
		t.Fatalf("turning the switch back on must not resume: %+v", state)
	}
	if _, err := env.service.Resume(ctx, "codex"); err != nil {
		t.Fatalf("the operator can resume one provider explicitly: %v", err)
	}
}

func TestEnvForceOffRejectsConsoleChanges(t *testing.T) {
	env := newTestEnv(t)
	env.enabled = func(bool) bool { return false }
	env.source = func(bool) string { return "env_force_off" }
	env.service = env.build()
	env.seedProvider(StateRunning)

	if _, err := env.service.UpdateSettings(context.Background(), SettingsUpdate{Enabled: boolPtr(true)}); !errors.Is(err, ErrEnvForced) {
		t.Fatalf("a forced-off deployment must refuse console changes, got %v", err)
	}
	if err := env.service.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if state := providerState(t, env); state.State != StatePaused || state.ReasonCode != ReasonMasterSwitchOff {
		t.Fatalf("a forced-off deployment must pause pooled providers at startup: %+v", state)
	}
}

func TestSettingsRejectAnUnknownNotificationLevel(t *testing.T) {
	env := newTestEnv(t)
	if _, err := env.service.UpdateSettings(context.Background(), SettingsUpdate{NotificationLevel: stringPtr("off")}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("off is no longer a level, got %v", err)
	}
}

func TestRecoverPausesAnInterruptedWrite(t *testing.T) {
	env := newTestEnv(t)
	env.store.providers["codex"] = ProviderState{Provider: "codex", State: stateExecuting}
	env.store.proposals["codex:pro"] = Proposal{PoolID: "codex:pro", Provider: "codex"}

	if err := env.service.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	state := providerState(t, env)
	if state.State != StatePaused || state.ReasonCode != ReasonRestartUnverified {
		t.Fatalf("an interrupted write must become paused for verification: %+v", state)
	}
	if len(env.store.proposals) != 0 {
		t.Fatal("recovery must drop pending confirmations")
	}
}

func TestStateSurvivesANewServiceInstance(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	if _, err := env.service.Join(context.Background(), "codex", JoinRequest{}); err != nil {
		t.Fatal(err)
	}
	restarted := env.build()
	status, err := restarted.Status(context.Background(), "codex")
	if err != nil || status.State != StateRunning {
		t.Fatalf("the stored state must survive a restart: %+v %v", status, err)
	}
}

func TestManagerStopsWithItsContext(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)))
	manager := &Manager{Service: env.service, Interval: 5 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	// Wait for a pass to actually run before cancelling, so the test proves the
	// loop starts and then stops rather than racing a sleep.
	select {
	case <-env.loops:
	case err := <-done:
		t.Fatalf("the manager stopped before its first pass: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("the manager did not run a pass")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("the manager did not stop when its context was cancelled")
	}
}

func TestManagerWaitsForShutdownWhenTheLoopIsForcedOff(t *testing.T) {
	env := newTestEnv(t)
	env.service.loopAllowed = false
	manager := &Manager{Service: env.service, Interval: 5 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	select {
	case <-done:
		t.Fatal("a forced-off loop must wait for shutdown, not return at once")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("the manager did not stop after cancellation")
	}
}

// A recovery failure means the previous process may have left a write half done.
// The loop must not tick, because it cannot tell which rows are safe to touch.
func TestManagerDoesNotWriteWhenRecoveryFails(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	env.store.settingsErr = errors.New("settings unavailable")
	manager := &Manager{Service: env.service, Interval: 5 * time.Millisecond}

	if err := manager.Run(context.Background()); err == nil {
		t.Fatal("a failed recovery must stop the loop")
	}
	if env.writer.callCount() != 0 {
		t.Fatalf("the loop must not write after a failed recovery, wrote %d", env.writer.callCount())
	}
}

func TestProviderEligibility(t *testing.T) {
	advised := adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1)))
	if eligible, reason := ProviderEligibility(advised, "codex"); !eligible || reason != "" {
		t.Fatalf("an advised provider is manageable: %v %v", eligible, reason)
	}
	noPool := adviceWith()
	if eligible, reason := ProviderEligibility(noPool, "codex"); eligible || reason != "no_pool" {
		t.Fatalf("a provider without a pool is not manageable: %v %v", eligible, reason)
	}
	noLong := adviceWith(quota.LendingPool{
		ID: "antigravity:pro", Provider: "antigravity", PlanType: "pro", State: quota.LendingStateNoAdvice,
		Cards: []quota.LendingCard{holdCard("a", "a.json", quota.LendingReasonNoLongWindow)},
	})
	if eligible, reason := ProviderEligibility(noLong, "antigravity"); eligible || reason != quota.LendingReasonNoLongWindow {
		t.Fatalf("an all-no-long-window provider is not manageable: %v %v", eligible, reason)
	}
	transient := adviceWith(quota.LendingPool{
		ID: "claude:pro", Provider: "claude", PlanType: "pro", State: quota.LendingStateNoAdvice,
		Cards: []quota.LendingCard{holdCard("a", "a.json", quota.LendingReasonReadingStale)},
	})
	if eligible, _ := ProviderEligibility(transient, "claude"); !eligible {
		t.Fatal("a stale reading is transient and the provider is still manageable")
	}
}

// R10: a deployment that forces lending off also refuses the notification level;
// forcing it on leaves the level editable.
func TestForcedOffRefusesTheNotificationLevel(t *testing.T) {
	env := newTestEnv(t)
	env.enabled = func(bool) bool { return false }
	env.source = func(bool) string { return "env_force_off" }
	env.service = env.build()
	level := "pause_failure"
	if _, err := env.service.UpdateSettings(context.Background(), SettingsUpdate{NotificationLevel: &level}); !errors.Is(err, ErrEnvForced) {
		t.Fatalf("a forced-off deployment must refuse console changes, got %v", err)
	}

	env.enabled = func(bool) bool { return true }
	env.source = func(bool) string { return "env_force_on" }
	env.service = env.build()
	view, err := env.service.UpdateSettings(context.Background(), SettingsUpdate{NotificationLevel: &level})
	if err != nil || view.NotificationLevel != level {
		t.Fatalf("a forced-on deployment keeps the level editable: %+v %v", view, err)
	}
}
