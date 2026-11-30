package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

// recordingLendingNotifier stands in for the Feishu receiver: it keeps every
// event so a test can assert what the loop announced and what it did not.
type recordingLendingNotifier struct {
	mu     sync.Mutex
	events []lending.NotifyEvent
}

func (n *recordingLendingNotifier) Notify(_ context.Context, event lending.NotifyEvent) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, event)
	return nil
}

func (n *recordingLendingNotifier) snapshot() []lending.NotifyEvent {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]lending.NotifyEvent{}, n.events...)
}

type managedTestClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *managedTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *managedTestClock) Advance(duration time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(duration)
}

// managedEngineFixture runs the real write engine, the real managed state machine
// and the shared repository against the fake CPA the write tests already use.
type managedEngineFixture struct {
	*lendingWriteFixture
	service  *managed.Service
	notifier *recordingLendingNotifier
	clock    *managedTestClock
}

func startManagedEngineFixture(t *testing.T) *managedEngineFixture {
	t.Helper()
	fixture := startLendingWriteFixture(t, true)
	clock := &managedTestClock{at: time.UnixMilli(lendingContractNowMS).UTC()}
	fixture.handler.nowFn = clock.Now
	notifier := &recordingLendingNotifier{}
	service := managed.New(managed.Deps{
		Store:         fixture.repo,
		Writer:        fixture.handler.BuildManagedWriter(fixture.handler.lending),
		Notifier:      notifier,
		Advice:        fixture.handler.LendingAdvice,
		Now:           clock.Now,
		Location:      func() *time.Location { return time.UTC },
		Enabled:       func(webEnabled bool) bool { return webEnabled },
		EnabledSource: func(bool) string { return "web" },
		LoopAllowed:   true,
		Options: managed.Options{
			PoolInterval:   time.Minute,
			CardDailyLimit: 3,
			WriteRetry:     1,
			LoopInterval:   time.Second,
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	fixture.handler.SetManaged(service)
	return &managedEngineFixture{lendingWriteFixture: fixture, service: service, notifier: notifier, clock: clock}
}

func (f *managedEngineFixture) enable(t *testing.T) {
	t.Helper()
	enabled := true
	if _, err := f.service.UpdateSettings(context.Background(), managed.SettingsUpdate{Enabled: &enabled}); err != nil {
		t.Fatalf("enable lending: %v", err)
	}
}

func (f *managedEngineFixture) setPriority(name string, value int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.priorities[name] = value
}

// seedSnapshotAt re-reads one credential with an explicit observation instant, so
// a test can make a second pass see a newer reading without changing the numbers.
func seedSnapshotAt(t *testing.T, repo *repository.Repository, authIndex string, remaining float64, resetAtMS, observedAtMS int64) {
	t.Helper()
	used := 100 - remaining
	period := 168.0
	windows := []quota.QuotaWindow{{
		ID:               "weekly",
		Label:            "Weekly",
		Kind:             "weekly",
		Scope:            "standard",
		UsedPercent:      &used,
		RemainingPercent: &remaining,
		ResetAtMS:        &resetAtMS,
		PeriodHours:      &period,
		ResetAccuracy:    "exact",
		ResetLabel:       "in a few days",
	}}
	windowsJSON, err := json.Marshal(windows)
	if err != nil {
		t.Fatal(err)
	}
	plan := quota.QuotaPlan{PlanType: "pro", PlanLabel: "Pro 200", Tier: "elite"}
	planJSON, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveQuotaSnapshot(context.Background(), repository.QuotaSnapshotRecord{
		ID:           fmt.Sprintf("snap-%s-%d", authIndex, observedAtMS),
		AuthIndex:    authIndex,
		Provider:     "codex",
		Status:       "healthy",
		PlanType:     plan.PlanType,
		PlanTier:     plan.Tier,
		PlanJSON:     string(planJSON),
		WindowsJSON:  string(windowsJSON),
		ObservedAtMS: observedAtMS,
		CreatedAtMS:  observedAtMS,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestManagedLoopWritesThroughEngineAndDetectsManualChange(t *testing.T) {
	f := startManagedEngineFixture(t)
	ctx := context.Background()
	f.enable(t)

	joined, err := f.service.Join(ctx, "codex", managed.JoinRequest{})
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	// The join configured the provider through the engine, so it is running with
	// that batch as its last adjustment, not waiting for a first reading.
	if joined.Managed.State != managed.StateRunning || joined.Managed.ReasonCode != managed.ReasonJoined {
		t.Fatalf("join state = %+v, want running/joined", joined.Managed)
	}
	if joined.Managed.NextEarliestMS == nil {
		t.Fatal("join set no next earliest adjustment")
	}
	written := f.patchBodies()
	if len(written) == 0 {
		t.Fatal("join wrote nothing through the engine")
	}
	if events := f.notifier.snapshot(); len(events) != 0 {
		t.Fatalf("join emitted %d notifications, want none for an operator batch", len(events))
	}

	// The baseline the loop compares against comes from the engine, not from a
	// second write of its own.
	writer := f.handler.BuildManagedWriter(f.handler.lending)
	if value, ok, err := writer.LastSet(ctx, "codex-b"); err != nil || !ok || value != -10 {
		t.Fatalf("baseline after join = %d/%v/%v, want -10", value, ok, err)
	}

	// An operator edits the credential the join wrote. The next pass must see a
	// number that is not the one OMC set and pause rather than write over it.
	f.setPriority("codex-b.json", 5)
	f.clock.Advance(2 * time.Minute)
	f.service.RunOnce(ctx)

	status, err := f.service.Status(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if status.State != managed.StatePaused || status.ReasonCode != managed.ReasonManualChange {
		t.Fatalf("state = %+v, want paused/manual_priority_change", status)
	}
	if status.ReasonValues.LastSetPriority == nil || *status.ReasonValues.LastSetPriority != -10 {
		t.Fatalf("last_set_priority = %v, want -10", status.ReasonValues.LastSetPriority)
	}
	if status.ReasonValues.CurrentPriority == nil || *status.ReasonValues.CurrentPriority != 5 {
		t.Fatalf("current_priority = %v, want 5", status.ReasonValues.CurrentPriority)
	}
	if after := f.patchBodies(); len(after) != len(written) {
		t.Fatalf("the loop wrote %d more cards while the credential was edited", len(after)-len(written))
	}
}

func TestManagedLoopAdjustsAndNotifies(t *testing.T) {
	f := startManagedEngineFixture(t)
	ctx := context.Background()
	f.enable(t)
	if _, err := f.service.Join(ctx, "codex", managed.JoinRequest{}); err != nil {
		t.Fatalf("join: %v", err)
	}
	if events := f.notifier.snapshot(); len(events) != 0 {
		t.Fatalf("join emitted %d notifications, want none", len(events))
	}
	patches := len(f.patchBodies())

	// The reading now says the other credential should lead. The first pass only
	// records the proposal; nothing may be written on a single reading.
	resetA := lendingContractNowMS + int64(2.2727*float64(lendingContractDayMS))
	resetB := lendingContractNowMS + int64(3.9*float64(lendingContractDayMS))
	seedSnapshotAt(t, f.repo, "codex-a", 40, resetA, lendingContractNowMS+60_000)
	seedSnapshotAt(t, f.repo, "codex-b", 88, resetB, lendingContractNowMS+60_000)
	f.clock.Advance(2 * time.Minute)
	f.service.RunOnce(ctx)

	status, err := f.service.Status(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if status.State != managed.StateRunning || status.ReasonCode != managed.ReasonAwaitingNextReading {
		t.Fatalf("first pass = %+v, want running/awaiting_next_reading", status)
	}
	if len(f.patchBodies()) != patches {
		t.Fatal("the first pass wrote on a single reading")
	}

	// A newer reading still says the same thing: now the loop may write.
	seedSnapshotAt(t, f.repo, "codex-a", 40, resetA, lendingContractNowMS+120_000)
	seedSnapshotAt(t, f.repo, "codex-b", 88, resetB, lendingContractNowMS+120_000)
	f.clock.Advance(time.Minute)
	f.service.RunOnce(ctx)

	status, err = f.service.Status(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if status.State != managed.StateRunning || status.ReasonCode != managed.ReasonAdjusted {
		t.Fatalf("confirmed pass = %+v, want running/adjusted", status)
	}
	if len(f.patchBodies()) <= patches {
		t.Fatal("the confirmed pass wrote nothing")
	}
	events := f.notifier.snapshot()
	if len(events) != 1 {
		t.Fatalf("events = %+v, want one adjusted event", events)
	}
	event := events[0]
	if event.Kind != lending.NotifyAdjusted || event.Source != lending.SourceAuto || event.BatchID == "" || event.Provider != "codex" {
		t.Fatalf("event = %+v, want an auto adjusted event with a batch", event)
	}
	if len(event.Cards) == 0 {
		t.Fatal("adjusted event carries no cards")
	}
}

func TestLendingMasterSwitchRefusesEveryWrite(t *testing.T) {
	f := startManagedEngineFixture(t)
	base := "/omc/api/v1/management/quota/lending"
	managedBase := base + "/managed"
	f.enable(t)

	// Apply first, while the reading still asks for a change, so there is a manual
	// batch whose revert the closed switch must also refuse.
	response, payload := f.do(t, http.MethodPost, base+"/apply", f.applyBody(t))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply = %d: %s", response.StatusCode, payload)
	}
	var applied lendingApplyResultDTO
	if err := json.Unmarshal(payload, &applied); err != nil {
		t.Fatal(err)
	}
	if response, payload := f.do(t, http.MethodPost, managedBase+"/providers/codex", "{}"); response.StatusCode != http.StatusOK {
		t.Fatalf("join = %d: %s", response.StatusCode, payload)
	}

	if response, payload := f.do(t, http.MethodPut, base+"/settings", `{"enabled":false}`); response.StatusCode != http.StatusOK {
		t.Fatalf("disable = %d: %s", response.StatusCode, payload)
	}

	for _, write := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"apply", http.MethodPost, base + "/apply", `{"pool_id":"codex:pro","cards":[{"auth_index":"codex-b","name":"codex-b.json","current_priority":-10,"target_priority":0}]}`},
		{"join", http.MethodPost, managedBase + "/providers/codex", "{}"},
		{"resume", http.MethodPost, managedBase + "/providers/codex/resume", ""},
		{"revert", http.MethodPost, base + "/batches/" + applied.BatchID + "/revert", ""},
	} {
		response, payload := f.do(t, write.method, write.path, write.body)
		if response.StatusCode != http.StatusConflict || !containsCode(payload, "lending_disabled") {
			t.Fatalf("%s = %d: %s, want 409 lending_disabled", write.name, response.StatusCode, payload)
		}
	}

	// The actions that stop something stay available.
	for _, allowed := range []struct {
		name   string
		method string
		path   string
	}{
		{"pause", http.MethodPost, managedBase + "/providers/codex/pause"},
		{"pause-all", http.MethodPost, managedBase + "/pause-all"},
		{"settings", http.MethodGet, base + "/settings"},
		{"managed", http.MethodGet, managedBase},
	} {
		if response, payload := f.do(t, allowed.method, allowed.path, ""); response.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d: %s, want 200", allowed.name, response.StatusCode, payload)
		}
	}
	if response, payload := f.do(t, http.MethodDelete, managedBase+"/providers/codex", ""); response.StatusCode != http.StatusOK {
		t.Fatalf("exit = %d: %s", response.StatusCode, payload)
	}
}

func TestRevertRefusedWhileManagedUntilPaused(t *testing.T) {
	f := startManagedEngineFixture(t)
	base := "/omc/api/v1/management/quota/lending"
	managedBase := base + "/managed"
	f.enable(t)

	response, payload := f.do(t, http.MethodPost, base+"/apply", f.applyBody(t))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply = %d: %s", response.StatusCode, payload)
	}
	var applied lendingApplyResultDTO
	if err := json.Unmarshal(payload, &applied); err != nil {
		t.Fatal(err)
	}
	if applied.BatchID == "" {
		t.Fatal("apply returned no batch")
	}
	if response, payload := f.do(t, http.MethodPost, managedBase+"/providers/codex", "{}"); response.StatusCode != http.StatusOK {
		t.Fatalf("join = %d: %s", response.StatusCode, payload)
	}

	revertPath := base + "/batches/" + applied.BatchID + "/revert"
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response, payload := f.do(t, method, revertPath, "")
		if response.StatusCode != http.StatusConflict || !containsCode(payload, "lending_managed_active") {
			t.Fatalf("revert %s while idle = %d: %s, want 409 lending_managed_active", method, response.StatusCode, payload)
		}
	}

	if response, payload := f.do(t, http.MethodPost, managedBase+"/providers/codex/pause", ""); response.StatusCode != http.StatusOK {
		t.Fatalf("pause = %d: %s", response.StatusCode, payload)
	}
	if response, payload := f.do(t, http.MethodGet, revertPath, ""); response.StatusCode != http.StatusOK {
		t.Fatalf("preview after pause = %d: %s", response.StatusCode, payload)
	}
	if response, payload := f.do(t, http.MethodPost, revertPath, ""); response.StatusCode != http.StatusOK {
		t.Fatalf("revert after pause = %d: %s", response.StatusCode, payload)
	}
}

func containsCode(payload []byte, code string) bool {
	return strings.Contains(string(payload), `"code":"`+code+`"`)
}

// M13 and F8: the adapter writes the ledger as the loop's own (automatic) source,
// and keeps the display name the page shows. Both were silently dropped before the
// review: the ledger said "manual" and every name was the file name.
func TestManagedWriterKeepsTheSourceAndTheDisplayName(t *testing.T) {
	f := startManagedEngineFixture(t)
	ctx := context.Background()
	f.enable(t)

	// Make the reading want the credential that has an email to move.
	resetA := lendingContractNowMS + int64(2.2727*float64(lendingContractDayMS))
	resetB := lendingContractNowMS + int64(3.9*float64(lendingContractDayMS))
	seedSnapshotAt(t, f.repo, "codex-a", 40, resetA, lendingContractNowMS+60_000)
	seedSnapshotAt(t, f.repo, "codex-b", 88, resetB, lendingContractNowMS+60_000)
	f.clock.Advance(2 * time.Minute)

	advice, err := f.handler.LendingAdvice(ctx)
	if err != nil {
		t.Fatalf("advice: %v", err)
	}
	var target *quota.LendingCard
	var poolID string
	for _, pool := range advice.Pools {
		for index := range pool.Cards {
			card := &pool.Cards[index]
			if card.Role != quota.LendingRoleSuggested || card.NeedsChange == nil || !*card.NeedsChange || card.SuggestedPriority == nil {
				continue
			}
			if card.AuthIndex != "codex-a" {
				continue
			}
			target = card
			poolID = pool.ID
		}
	}
	if target == nil {
		t.Fatal("the reading no longer asks codex-a to move; the fixture changed")
	}

	current := *target.Priority
	writer := f.handler.BuildManagedWriter(f.handler.lending)
	result, err := writer.ApplyPool(ctx, managed.WriteRequest{
		PoolID:   poolID,
		Provider: "codex",
		Source:   lending.SourceAuto,
		Reason:   "test",
		Cards: []managed.WriteCard{{
			AuthIndex:       "codex-a",
			Name:            "codex-a.json",
			CurrentPriority: &current,
			TargetPriority:  *target.SuggestedPriority,
		}},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(result.Cards) != 1 || result.Cards[0].Status != managed.CardApplied {
		t.Fatalf("cards = %+v, want one applied card", result.Cards)
	}
	if result.Cards[0].DisplayName != "ops@acme-labs.example" {
		t.Fatalf("the adapter dropped the display name: %+v", result.Cards[0])
	}
	if result.Revert == nil || !result.Revert.Available {
		t.Fatalf("the adapter dropped the revert pointer: %+v", result.Revert)
	}

	page, err := f.repo.LendingAdjustments(ctx, repository.LendingAdjustmentQuery{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range page.Items {
		if row.BatchID != result.BatchID || row.AuthIndex != "codex-a" {
			continue
		}
		found = true
		if row.Source != string(lending.SourceAuto) {
			t.Fatalf("the loop's write was recorded as %q, want auto", row.Source)
		}
		if row.DisplayName != "ops@acme-labs.example" {
			t.Fatalf("the ledger lost the display name: %+v", row)
		}
	}
	if !found {
		t.Fatalf("no adjustment row for batch %s", result.BatchID)
	}
}

// M14: a write window another batch holds is a wait, not an error. The loop turns
// this answer into write_busy; a plain error would pause the provider instead.
func TestManagedWriterMapsABusyWindowToBusy(t *testing.T) {
	f := startManagedEngineFixture(t)
	ctx := context.Background()
	f.enable(t)
	if err := f.handler.providerWrites.acquire(ctx); err != nil {
		t.Fatal(err)
	}
	defer f.handler.providerWrites.release()

	current := 0
	writer := f.handler.BuildManagedWriter(f.handler.lending)
	result, err := writer.ApplyPool(ctx, managed.WriteRequest{
		PoolID:   "codex:pro",
		Provider: "codex",
		Source:   lending.SourceAuto,
		Cards: []managed.WriteCard{{
			AuthIndex:       "codex-b",
			Name:            "codex-b.json",
			CurrentPriority: &current,
			TargetPriority:  -10,
		}},
	})
	if err != nil {
		t.Fatalf("a busy window must not be an error: %v", err)
	}
	if !result.Busy || result.ReasonCode != "write_busy" {
		t.Fatalf("result = %+v, want busy/write_busy", result)
	}
	if patches := f.patchBodies(); len(patches) != 0 {
		t.Fatalf("a busy window must not reach the gateway: %+v", patches)
	}
}

// F1: when a snapshot or cooldown read fails the page hides the lending data, so
// the loop must not act on that same incomplete read. Before the review the page
// hid the pool while the loop still produced advice from it.
func TestLoopStandstillWhenTheAdviceReadIsIncomplete(t *testing.T) {
	f := startManagedEngineFixture(t)
	ctx := context.Background()
	f.enable(t)
	if _, err := f.service.Join(ctx, "codex", managed.JoinRequest{}); err != nil {
		t.Fatalf("join: %v", err)
	}
	patches := len(f.patchBodies())
	f.setPriority("codex-b.json", -90)

	// The cooldown read is the one the inspection report broke: the page then
	// carries no lending block at all.
	if _, err := f.repo.SQL().ExecContext(ctx, "ALTER TABLE error_events RENAME TO error_events_hidden"); err != nil {
		t.Fatal(err)
	}
	overview, err := f.handler.LendingAdvice(ctx)
	if err == nil {
		t.Fatalf("the loop's advice must refuse an incomplete read, got %+v", overview)
	}

	// Two passes: neither may write, and the state stays where the join left it.
	before, err := f.service.Status(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(2 * time.Minute)
	f.service.RunOnce(ctx)
	f.clock.Advance(2 * time.Minute)
	f.service.RunOnce(ctx)
	if after := len(f.patchBodies()); after != patches {
		t.Fatalf("the loop wrote %d cards from an incomplete read", after-patches)
	}
	status, err := f.service.Status(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if status.State != before.State || status.ReasonCode != before.ReasonCode {
		t.Fatalf("an incomplete read must leave the state alone: %+v -> %+v", before, status)
	}
}

// G1: a PATCH that landed while its readback was lost comes back as unknown, and
// the loop retries on the same reading. The retry reads the value already in
// place; that settlement still proves the card is at the target, so the engine
// records the baseline and a later pass must not call OMC's own write an operator
// edit.
func TestManagedRetryAlreadyAppliedRecordsTheBaseline(t *testing.T) {
	f := startManagedEngineFixture(t)
	ctx := context.Background()
	f.enable(t)
	if _, err := f.service.Join(ctx, "codex", managed.JoinRequest{}); err != nil {
		t.Fatalf("join: %v", err)
	}

	// A newer reading makes codex-a the card that should move.
	resetA := lendingContractNowMS + int64(2.2727*float64(lendingContractDayMS))
	resetB := lendingContractNowMS + int64(3.9*float64(lendingContractDayMS))
	seedSnapshotAt(t, f.repo, "codex-a", 40, resetA, lendingContractNowMS+60_000)
	seedSnapshotAt(t, f.repo, "codex-b", 88, resetB, lendingContractNowMS+60_000)
	f.clock.Advance(2 * time.Minute)

	advice, err := f.handler.LendingAdvice(ctx)
	if err != nil {
		t.Fatalf("advice: %v", err)
	}
	var poolID string
	var current, target int
	found := false
	for _, pool := range advice.Pools {
		for _, card := range pool.Cards {
			if card.AuthIndex != "codex-a" || card.Role != quota.LendingRoleSuggested ||
				card.NeedsChange == nil || !*card.NeedsChange || card.SuggestedPriority == nil || card.Priority == nil {
				continue
			}
			poolID = pool.ID
			current = *card.Priority
			target = *card.SuggestedPriority
			found = true
		}
	}
	if !found {
		t.Fatal("the reading no longer asks codex-a to move; the fixture changed")
	}
	if target == current {
		t.Fatalf("fixture target %d equals current %d", target, current)
	}

	writer := f.handler.BuildManagedWriter(f.handler.lending)
	request := managed.WriteRequest{
		PoolID:   poolID,
		Provider: "codex",
		Source:   lending.SourceAuto,
		Reason:   "test",
		Cards: []managed.WriteCard{{
			AuthIndex:       "codex-a",
			Name:            "codex-a.json",
			CurrentPriority: &current,
			TargetPriority:  target,
		}},
	}

	// The PATCH lands but both readbacks fail, so the card is unknown. Join already
	// wrote through this fake, so its PATCHes are forgotten: the failure is armed
	// for this attempt's write, not for every read that follows the join.
	f.mu.Lock()
	f.patches = nil
	f.failRosterAfterPatch = 2
	f.mu.Unlock()
	result, err := writer.ApplyPool(ctx, request)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(result.Cards) != 1 || result.Cards[0].Status != managed.CardUnknown {
		t.Fatalf("cards = %+v, want one unknown card", result.Cards)
	}

	// This is the loop's same-reading retry: the number is already in place.
	result, err = writer.ApplyPool(ctx, request)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if len(result.Cards) != 1 || result.Cards[0].Status != managed.CardAlreadyApplied {
		t.Fatalf("retry cards = %+v, want one already_applied card", result.Cards)
	}
	if value, ok, err := writer.LastSet(ctx, "codex-a"); err != nil || !ok || value != target {
		t.Fatalf("baseline after already_applied = %d/%v/%v, want %d", value, ok, err, target)
	}

	// The next pass still has work, but codex-a now sits at the value OMC set.
	// Comparing it with the pre-join baseline would pause it as an operator edit.
	f.clock.Advance(2 * time.Minute)
	f.service.RunOnce(ctx)
	status, err := f.service.Status(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if status.State == managed.StatePaused && status.ReasonCode == managed.ReasonManualChange {
		t.Fatalf("OMC's own write was reported as an operator edit: %+v", status)
	}
}
