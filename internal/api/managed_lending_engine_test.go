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
	if status.State != managed.StateIdle || status.ReasonCode != managed.ReasonAwaitingNextReading {
		t.Fatalf("first pass = %+v, want idle/awaiting_next_reading", status)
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
