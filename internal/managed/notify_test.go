package managed

import (
	"context"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// A pause the operator asks for is one event, and asking again while the provider
// is already paused is not a new transition.
func TestPauseEmitsOneEventPerTransition(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	ctx := context.Background()

	if _, err := env.service.Pause(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	events := env.notifier.snapshot()
	if len(events) != 1 {
		t.Fatalf("expected one paused event, got %+v", events)
	}
	event := events[0]
	if event.Kind != lending.NotifyPaused || event.Provider != "codex" ||
		event.ReasonCode != ReasonOperatorPaused || event.Source != lending.SourceManual {
		t.Fatalf("unexpected pause event: %+v", event)
	}
	if len(event.Cards) != 0 {
		t.Fatalf("a plain pause carries no card: %+v", event.Cards)
	}
	if event.ID != notificationID(lending.NotifyPaused, "codex", event.OccurredAtMS) {
		t.Fatalf("the event id must be kind:provider:ms: %q", event.ID)
	}

	env.clock.Advance(time.Second)
	if _, err := env.service.Pause(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	if got := len(env.notifier.snapshot()); got != 1 {
		t.Fatalf("re-entering the same paused state must not notify again, got %d events", got)
	}
}

// Pause-all is one transition per provider, so an operator with three providers
// gets three messages rather than one that hides which providers stopped.
func TestPauseAllEmitsOneEventPerProvider(t *testing.T) {
	env := newTestEnv(t)
	for _, provider := range []string{"codex", "claude", "commandcode"} {
		env.store.providers[provider] = ProviderState{Provider: provider, State: StateRunning}
	}
	if _, err := env.service.PauseAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	events := env.notifier.snapshot()
	if len(events) != 3 {
		t.Fatalf("one event per provider, got %+v", events)
	}
	seen := map[string]bool{}
	for _, event := range events {
		if event.Kind != lending.NotifyPaused || event.ReasonCode != ReasonOperatorPauseAll ||
			event.Source != lending.SourceManual {
			t.Fatalf("unexpected pause-all event: %+v", event)
		}
		seen[event.Provider] = true
	}
	if !seen["codex"] || !seen["claude"] || !seen["commandcode"] {
		t.Fatalf("every provider must be named once: %+v", seen)
	}
}

// Turning the master switch off pauses every managed provider, so every provider
// gets its own event; the loop and turning the switch back on must not repeat it.
func TestMasterSwitchOffEmitsOneEventPerProvider(t *testing.T) {
	env := newTestEnv(t)
	for _, provider := range []string{"codex", "claude"} {
		env.store.providers[provider] = ProviderState{Provider: provider, State: StateRunning}
	}
	ctx := context.Background()
	if _, err := env.service.UpdateSettings(ctx, SettingsUpdate{Enabled: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	events := env.notifier.snapshot()
	if len(events) != 2 {
		t.Fatalf("a switch-off pauses each provider with its own event, got %+v", events)
	}
	for _, event := range events {
		if event.Kind != lending.NotifyPaused || event.ReasonCode != ReasonMasterSwitchOff ||
			event.Source != lending.SourceManual {
			t.Fatalf("unexpected switch-off event: %+v", event)
		}
	}

	env.service.RunOnce(ctx)
	if _, err := env.service.UpdateSettings(ctx, SettingsUpdate{Enabled: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	if got := len(env.notifier.snapshot()); got != 2 {
		t.Fatalf("the loop and turning the switch back on must not repeat the pause: %d events", got)
	}
}

// A deployment-side force-off found by the loop pauses the rows the previous
// process left running, and reports the loop as the cause.
func TestLoopPausesForTheSwitchOffOnce(t *testing.T) {
	env := newTestEnv(t)
	env.store.settings.WebEnabled = false
	for _, provider := range []string{"codex", "claude"} {
		env.store.providers[provider] = ProviderState{Provider: provider, State: StateIdle}
	}
	env.advice = adviceWith()
	ctx := context.Background()

	env.service.RunOnce(ctx)
	events := env.notifier.snapshot()
	if len(events) != 2 {
		t.Fatalf("one event per provider, got %+v", events)
	}
	for _, event := range events {
		if event.Kind != lending.NotifyPaused || event.ReasonCode != ReasonMasterSwitchOff ||
			event.Source != lending.SourceAuto {
			t.Fatalf("unexpected loop pause event: %+v", event)
		}
	}

	env.service.RunOnce(ctx)
	if got := len(env.notifier.snapshot()); got != 2 {
		t.Fatalf("a provider already paused for the switch must not notify again: %d events", got)
	}
}

// Joining writes the cards the operator just confirmed on screen; the notifier
// contract only reports batches the loop decided on its own.
func TestJoinDoesNotNotifyAnAdjustment(t *testing.T) {
	env := newTestEnv(t)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	if _, err := env.service.Join(context.Background(), "codex", JoinRequest{}); err != nil {
		t.Fatal(err)
	}
	if events := env.notifier.snapshot(); len(events) != 0 {
		t.Fatalf("a join must not send an adjusted event: %+v", events)
	}
}

// One batch the loop wrote is one adjusted event, identified by its batch id and
// carrying the old and the read-back value of each card.
func TestLoopEmitsOneAdjustedEvent(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	ctx := context.Background()
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 1000)))
	env.service.RunOnce(ctx)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.service.RunOnce(ctx)

	events := env.notifier.snapshot()
	if len(events) != 1 {
		t.Fatalf("one written batch is one event, got %+v", events)
	}
	event := events[0]
	if event.Kind != lending.NotifyAdjusted || event.Source != lending.SourceAuto ||
		event.Provider != "codex" || event.ReasonCode != ReasonAdjusted {
		t.Fatalf("unexpected adjusted event: %+v", event)
	}
	if event.ID != "batch-1" || event.BatchID != "batch-1" {
		t.Fatalf("an adjusted event is identified by its batch: %+v", event)
	}
	if event.NextEarliestMS == nil {
		t.Fatal("an adjusted event carries the next earliest time")
	}
	if len(event.Cards) != 1 || event.Cards[0].Name != "a.json" ||
		event.Cards[0].OldPriority == nil || *event.Cards[0].OldPriority != 0 ||
		event.Cards[0].NewPriority == nil || *event.Cards[0].NewPriority != 10 {
		t.Fatalf("the card carries what was written: %+v", event.Cards)
	}

	env.advice = adviceWith(codexPool(balancedCard("a", "a.json", 10)))
	env.service.RunOnce(ctx)
	if got := len(env.notifier.snapshot()); got != 1 {
		t.Fatalf("a steady pass must not repeat the adjustment: %d events", got)
	}
}

// A failure names the card, the target the loop asked for, the final error code
// and how many automatic retries were made.
func TestFailedEventCarriesTheCardAndAttempt(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	confirmedProposal(env, "a", 0, 10, 1000)
	env.advice = adviceWith(codexPool(needsChangeCard("a", "a.json", 0, 10, 2000)))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		return refusedWrite(request, "refused"), nil
	}
	env.service.RunOnce(context.Background())

	events := env.notifier.snapshot()
	if len(events) != 1 || events[0].Kind != lending.NotifyFailed {
		t.Fatalf("expected one failed event, got %+v", events)
	}
	event := events[0]
	if event.ErrorCode != "refused" || event.Retried != 1 || event.ReasonCode != ReasonWriteFailed {
		t.Fatalf("the failure names the final code and the retry count: %+v", event)
	}
	if len(event.Cards) != 1 {
		t.Fatalf("a failure names the card: %+v", event.Cards)
	}
	card := event.Cards[0]
	if card.OldPriority == nil || *card.OldPriority != 0 ||
		card.NewPriority == nil || *card.NewPriority != 10 {
		t.Fatalf("failed carries original -> target: %+v", card)
	}
}

// A batch that wrote some cards and then failed reports what was written first,
// then the failure, so the receiver can show both without guessing.
func TestPartialBatchNotifiesAdjustedThenFailed(t *testing.T) {
	env := newTestEnv(t)
	env.seedProvider(StateRunning)
	ctx := context.Background()
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 1000),
		needsChangeCard("b", "b.json", 0, 20, 1000),
	))
	env.service.RunOnce(ctx)
	env.advice = adviceWith(codexPool(
		needsChangeCard("a", "a.json", 0, 10, 2000),
		needsChangeCard("b", "b.json", 0, 20, 2000),
	))
	env.writer.respond = func(request WriteRequest, _ int) (WriteResult, error) {
		cards := []WriteCardResult{
			{AuthIndex: "a", Name: "a.json", Status: CardApplied, OldPriority: intPtr(0), TargetPriority: 10, NewPriority: intPtr(10)},
			{AuthIndex: "b", Name: "b.json", Status: CardRefused, OldPriority: intPtr(0), TargetPriority: 20, ErrorCode: "refused"},
		}
		return WriteResult{BatchID: "batch-partial", Result: WritePartial, Cards: cards}, nil
	}
	env.service.RunOnce(ctx)

	events := env.notifier.snapshot()
	if len(events) != 2 || events[0].Kind != lending.NotifyAdjusted || events[1].Kind != lending.NotifyFailed {
		t.Fatalf("a partially written batch reports what was written, then the failure: %+v", events)
	}
	if len(events[0].Cards) != 1 || events[0].Cards[0].Name != "a.json" {
		t.Fatalf("adjusted names only the applied card: %+v", events[0].Cards)
	}
	if len(events[1].Cards) != 1 || events[1].Cards[0].Name != "b.json" || events[1].ErrorCode != "refused" {
		t.Fatalf("failed names the card that failed: %+v", events[1])
	}
}

// S11 reads the level through this seam rather than the settings table, and the
// engine reads the provider state through the other: both must map one to one.
func TestNotifyLevelAndManagedStateMapping(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	level, err := env.service.NotifyLevel(ctx)
	if err != nil || level != lending.NotifyLevelAll {
		t.Fatalf("the default level is all: %q %v", level, err)
	}
	if _, err := env.service.UpdateSettings(ctx, SettingsUpdate{NotificationLevel: stringPtr(string(lending.NotifyLevelPauseFailure))}); err != nil {
		t.Fatal(err)
	}
	level, err = env.service.NotifyLevel(ctx)
	if err != nil || level != lending.NotifyLevelPauseFailure {
		t.Fatalf("the stored level is returned: %q %v", level, err)
	}

	for _, testCase := range []struct {
		state string
		want  lending.ManagedState
	}{
		{StateNotManaged, lending.ManagedNotManaged},
		{StateRunning, lending.ManagedRunning},
		{StateIdle, lending.ManagedIdle},
		{StatePaused, lending.ManagedPaused},
		{StateFailed, lending.ManagedFailed},
		{stateExecuting, lending.ManagedRunning},
	} {
		env.store.providers["codex"] = ProviderState{Provider: "codex", State: testCase.state}
		got, err := env.service.ManagedState(ctx, "codex")
		if err != nil || got != testCase.want {
			t.Fatalf("%q must map to %q, got %q %v", testCase.state, testCase.want, got, err)
		}
	}
	delete(env.store.providers, "codex")
	got, err := env.service.ManagedState(ctx, "codex")
	if err != nil || got != lending.ManagedNotManaged {
		t.Fatalf("an unknown provider is not managed: %q %v", got, err)
	}
}
