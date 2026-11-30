package lending

import (
	"context"
	"errors"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
)

func seedWrittenBatch(store *fakeStore, batchID string, expiresAtMS int64, snapshots ...Snapshot) {
	store.batches[batchID] = Batch{
		ID:                batchID,
		PoolID:            testPoolID,
		Provider:          "codex",
		PlanType:          "pro",
		Source:            SourceManual,
		Action:            ActionWrite,
		Reason:            "按推荐配置",
		Result:            BatchSuccess,
		RequestedCount:    len(snapshots),
		AppliedCount:      len(snapshots),
		CreatedAtMS:       testClock()().UnixMilli() - 60_000,
		RevertExpiresAtMS: expiresAtMS,
	}
	for index := range snapshots {
		snapshots[index].BatchID = batchID
		snapshots[index].WriteState = SnapshotWritten
	}
	store.snapshots[batchID] = append([]Snapshot(nil), snapshots...)
}

func TestPreviewRevertClassifiesEveryCard(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{
		{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10},
		{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 25},
		{AuthIndex: "codex-c", Name: "codex-c.json", Priority: 0},
	}}
	seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()+3_600_000,
		Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10},
		Snapshot{AuthIndex: "codex-b", Name: "codex-b.json", OldPriority: intPtr(10), NewPriority: 20},
		Snapshot{AuthIndex: "codex-c", Name: "codex-c.json", OldPriority: intPtr(0), NewPriority: 10},
		Snapshot{AuthIndex: "codex-d", Name: "codex-d.json", OldPriority: intPtr(0), NewPriority: 10},
	)
	engine := New(store, nil, testClock(), testOptions())

	preview, err := engine.PreviewRevert(context.Background(), testSession(gateway, quotaEmptyAdvice()), "batch-1")
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	statuses := map[string]string{}
	for _, card := range preview.Cards {
		statuses[card.AuthIndex] = card.Status
	}
	want := map[string]string{
		"codex-a": RevertRestore,
		"codex-b": RevertSkippedChanged,
		"codex-c": RevertAlreadyRestored,
		"codex-d": RevertSkippedMissing,
	}
	for authIndex, status := range want {
		if statuses[authIndex] != status {
			t.Fatalf("%s = %q, want %q (all: %v)", authIndex, statuses[authIndex], status, statuses)
		}
	}
	if preview.RestorableCount != 1 || preview.Expired {
		t.Fatalf("preview = %+v, want one restorable card and no expiry", preview)
	}
}

func TestRevertRestoresOnlyUntouchedCards(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{
		{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10},
		{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 25},
		{AuthIndex: "codex-c", Name: "codex-c.json", Priority: 0},
	}}
	seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()+3_600_000,
		Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10},
		Snapshot{AuthIndex: "codex-b", Name: "codex-b.json", OldPriority: intPtr(10), NewPriority: 20},
		Snapshot{AuthIndex: "codex-c", Name: "codex-c.json", OldPriority: intPtr(0), NewPriority: 10},
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), "batch-1")
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if result.Result != BatchSuccess || result.Counts.Applied != 1 {
		t.Fatalf("result = %s counts = %+v, want one restored card", result.Result, result.Counts)
	}
	if result.RevertOfBatchID != "batch-1" {
		t.Fatalf("revert_of = %q, want batch-1", result.RevertOfBatchID)
	}
	if got := gateway.patchNames(); len(got) != 1 || got[0] != "codex-a.json" {
		t.Fatalf("patches = %v, only the untouched card may be restored", got)
	}
	if gateway.patches[0].fields["priority"] != 0 {
		t.Fatalf("restore value = %v, want 0", gateway.patches[0].fields["priority"])
	}
	if baseline := store.baselines["codex-a"]; baseline.Priority != 0 {
		t.Fatalf("baseline = %d, want the restored value", baseline.Priority)
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Action != ActionRevert || store.adjustments[0].Result != "success" {
		t.Fatalf("adjustments = %+v, want one revert success", store.adjustments)
	}
	// R-2: a card the operator changed after the write carries that live number
	// in old_priority, so the frontend can say "changed to 25" instead of "—".
	skipped := result.Cards[1]
	if skipped.Status != CardSkippedChanged || skipped.OldPriority == nil || *skipped.OldPriority != 25 || skipped.NewPriority != nil {
		t.Fatalf("skipped_changed row = %+v, want old_priority 25 and no new_priority", skipped)
	}
}

func TestRevertStopsWhenTheRestoreIsRefused(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 20},
		},
		failPatchAt: 2,
	}
	seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()+3_600_000,
		Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10},
		Snapshot{AuthIndex: "codex-b", Name: "codex-b.json", OldPriority: intPtr(0), NewPriority: 20},
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), "batch-1")
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if result.Result != BatchPartial || result.Counts.Applied != 1 || result.Counts.Failed != 1 {
		t.Fatalf("result = %s counts = %+v, want partial 1/1", result.Result, result.Counts)
	}
	if result.Cards[1].Status != CardRefused {
		t.Fatalf("second card = %+v, want refused", result.Cards[1])
	}
}

func TestRevertRefusesExpiredBatch(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10}}}
	seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()-1,
		Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10},
	)
	engine := New(store, nil, testClock(), testOptions())

	_, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), "batch-1")
	if !errors.Is(err, ErrRevertExpired) {
		t.Fatalf("err = %v, want ErrRevertExpired", err)
	}
	if len(gateway.patches) != 0 {
		t.Fatal("an expired batch must not write")
	}
}

func TestRevertRefusesWhileManagedLoopIsActive(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10}}}
	seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()+3_600_000,
		Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10},
	)
	engine := New(store, nil, testClock(), testOptions())
	session := testSession(gateway, quotaEmptyAdvice())
	session.ManagedState = func(context.Context, string) (ManagedState, error) { return ManagedRunning, nil }

	_, err := engine.Revert(context.Background(), session, "batch-1")
	var active *ManagedActiveError
	if !errors.As(err, &active) || active.Provider != "codex" || active.State != ManagedRunning {
		t.Fatalf("err = %v, want ManagedActiveError for codex/running", err)
	}
	if len(gateway.patches) != 0 {
		t.Fatal("a running managed loop must block the revert")
	}
}

func TestRevertAllowedWhilePaused(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10}}}
	seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()+3_600_000,
		Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10},
	)
	engine := New(store, nil, testClock(), testOptions())
	session := testSession(gateway, quotaEmptyAdvice())
	session.ManagedState = func(context.Context, string) (ManagedState, error) { return ManagedPaused, nil }

	if _, err := engine.Revert(context.Background(), session, "batch-1"); err != nil {
		t.Fatalf("revert while paused: %v", err)
	}
}

func TestRevertRefusesWhenDisabled(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10}}}
	seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()+3_600_000,
		Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10},
	)
	engine := New(store, nil, testClock(), Options{
		Enabled: func(context.Context) (bool, string) { return false, "master_switch_off" },
	})

	_, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), "batch-1")
	if !errors.Is(err, ErrLendingDisabled) {
		t.Fatalf("err = %v, want ErrLendingDisabled", err)
	}
	if len(gateway.patches) != 0 {
		t.Fatal("a closed master switch must block the revert")
	}
}

func TestRevertRefusesRevertBatch(t *testing.T) {
	store := newFakeStore()
	store.batches["revert-1"] = Batch{ID: "revert-1", PoolID: testPoolID, Provider: "codex", Action: ActionRevert}
	engine := New(store, nil, testClock(), testOptions())
	gateway := &fakeGateway{}

	_, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), "revert-1")
	if !errors.Is(err, ErrRevertNotAllowed) {
		t.Fatalf("err = %v, want ErrRevertNotAllowed", err)
	}
}
