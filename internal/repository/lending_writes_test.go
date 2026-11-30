package repository

import (
	"context"
	"errors"
	"testing"
)

func openLendingRepository(t *testing.T) *Repository {
	t.Helper()
	db, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open repository: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db)
}

func lendingPointer(value int) *int { return &value }

func TestLendingBatchSnapshotAndCompletion(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	batch := LendingBatchRecord{
		ID:                "batch-1",
		PoolID:            "codex:pro",
		Provider:          "codex",
		PlanType:          "pro",
		Source:            "manual",
		Action:            "write",
		Reason:            "按推荐配置",
		Result:            "running",
		RequestedCount:    2,
		CreatedAtMS:       1_000,
		RevertExpiresAtMS: 5_000,
	}
	snapshots := []LendingSnapshotRecord{
		{BatchID: "batch-1", AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: lendingPointer(0), NewPriority: 10},
		{BatchID: "batch-1", AuthIndex: "codex-b", Name: "codex-b.json", OldPriority: nil, NewPriority: 20},
	}
	if err := repo.CreateLendingBatch(ctx, batch, snapshots); err != nil {
		t.Fatalf("create: %v", err)
	}

	stored, err := repo.LendingBatch(ctx, "batch-1")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if stored.PoolID != "codex:pro" || stored.Action != "write" || stored.RevertExpiresAtMS != 5_000 || stored.CompletedAtMS != nil {
		t.Fatalf("batch = %+v", stored)
	}

	rows, err := repo.LendingSnapshots(ctx, "batch-1")
	if err != nil {
		t.Fatalf("snapshots: %v", err)
	}
	if len(rows) != 2 || rows[0].AuthIndex != "codex-a" {
		t.Fatalf("snapshots = %+v", rows)
	}
	if rows[0].OldPriority == nil || *rows[0].OldPriority != 0 {
		t.Fatalf("old priority = %v, want an explicit zero", rows[0].OldPriority)
	}
	if rows[1].OldPriority != nil {
		t.Fatalf("old priority = %v, want nil for an unset value", rows[1].OldPriority)
	}
	if rows[0].WriteState != "pending" || rows[1].WriteState != "pending" {
		t.Fatal("snapshots must start pending")
	}

	if err := repo.SetLendingSnapshotWriteState(ctx, "batch-1", "codex-a", "uncertain"); err != nil {
		t.Fatalf("set state: %v", err)
	}
	rows, err = repo.LendingSnapshots(ctx, "batch-1")
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].WriteState != "uncertain" || rows[1].WriteState != "pending" {
		t.Fatalf("write states = %s/%s, want only codex-a uncertain", rows[0].WriteState, rows[1].WriteState)
	}

	if err := repo.CompleteLendingBatch(ctx, "batch-1", "success", "", 2, 0, 0, 0, 2_000); err != nil {
		t.Fatalf("complete: %v", err)
	}
	stored, err = repo.LendingBatch(ctx, "batch-1")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Result != "success" || stored.AppliedCount != 2 || stored.CompletedAtMS == nil || *stored.CompletedAtMS != 2_000 {
		t.Fatalf("completed batch = %+v", stored)
	}
}

func TestLendingAdjustmentsBaselineAndRevertableLookup(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	batch := LendingBatchRecord{
		ID: "batch-1", PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
		Source: "manual", Action: "write", Reason: "按推荐配置", Result: "running",
		RequestedCount: 1, CreatedAtMS: 1_000, RevertExpiresAtMS: 5_000,
	}
	if err := repo.CreateLendingBatch(ctx, batch, []LendingSnapshotRecord{{
		BatchID: "batch-1", AuthIndex: "codex-a", Name: "codex-a.json",
		OldPriority: lendingPointer(0), NewPriority: 10, WriteState: "written",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.CompleteLendingBatch(ctx, "batch-1", "success", "", 1, 0, 0, 0, 1_500); err != nil {
		t.Fatal(err)
	}

	meta := LendingAuditMeta{RequestID: "request-1", SourceSummary: "ip=203.0.113.0", ClientRequestID: "caller-1"}
	successID, err := repo.BeginLendingAdjustment(ctx, LendingAdjustmentRecord{
		BatchID: "batch-1", OccurredAtMS: 1_100, Source: "manual", Action: "write",
		PoolID: "codex:pro", Provider: "codex", AuthIndex: "codex-a", Name: "codex-a.json",
		DisplayName: "ops@acme-labs.example", OldPriority: lendingPointer(0), NewPriority: 10,
		Reason: "按推荐配置",
	}, meta)
	if err != nil {
		t.Fatalf("begin success row: %v", err)
	}
	if err := repo.CompleteLendingAdjustment(ctx, successID, "success", "", meta, 1_200); err != nil {
		t.Fatalf("complete success row: %v", err)
	}

	failureID, err := repo.BeginLendingAdjustment(ctx, LendingAdjustmentRecord{
		BatchID: "batch-1", OccurredAtMS: 1_300, Source: "manual", Action: "write",
		PoolID: "codex:pro", Provider: "codex", AuthIndex: "codex-b", Name: "codex-b.json",
		NewPriority: 20, Reason: "按推荐配置",
	}, meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CompleteLendingAdjustment(ctx, failureID, "failure", "cpa_rejected", meta, 1_400); err != nil {
		t.Fatal(err)
	}

	page, err := repo.LendingAdjustments(ctx, LendingAdjustmentQuery{Limit: 10})
	if err != nil {
		t.Fatalf("adjustments: %v", err)
	}
	if len(page.Items) != 2 || page.Items[0].ID != failureID || page.Items[1].ID != successID {
		t.Fatalf("adjustments = %+v, want newest first", page.Items)
	}
	if page.Items[0].ErrorCode != "cpa_rejected" || page.Items[1].CompletedAtMS == nil {
		t.Fatalf("adjustment rows = %+v", page.Items)
	}
	if page.Items[1].OldPriority == nil || *page.Items[1].OldPriority != 0 {
		t.Fatalf("stored old priority = %v, want zero", page.Items[1].OldPriority)
	}

	onlyManual, err := repo.LendingAdjustments(ctx, LendingAdjustmentQuery{Limit: 10, Source: "manual", Provider: "codex", PoolID: "codex:pro"})
	if err != nil || len(onlyManual.Items) != 2 {
		t.Fatalf("filtered adjustments = %+v err = %v", onlyManual.Items, err)
	}
	otherSource, err := repo.LendingAdjustments(ctx, LendingAdjustmentQuery{Limit: 10, Source: "auto"})
	if err != nil || len(otherSource.Items) != 0 {
		t.Fatalf("auto adjustments = %+v err = %v, want none", otherSource.Items, err)
	}

	latest, err := repo.LastLendingAdjustmentAt(ctx, "codex:pro")
	if err != nil || latest == nil || *latest != 1_100 {
		t.Fatalf("last success = %v err = %v, want the successful row only", latest, err)
	}
	counts, err := repo.LendingAdjustmentCounts(ctx, []string{"codex-a", "codex-b"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if counts["codex-a"] != 0 || counts["codex-b"] != 0 {
		t.Fatalf("counts = %v, manual writes must not spend the daily budget", counts)
	}

	if err := repo.UpsertLendingBaseline(ctx, LendingBaselineRecord{
		AuthIndex: "codex-a", Name: "codex-a.json", Provider: "codex", Priority: 10,
		Source: "manual", BatchID: "batch-1", UpdatedAtMS: 1_200,
	}); err != nil {
		t.Fatal(err)
	}
	baseline, found, err := repo.LendingBaseline(ctx, "codex-a")
	if err != nil || !found || baseline.Priority != 10 || baseline.BatchID != "batch-1" {
		t.Fatalf("baseline = %+v found = %v err = %v", baseline, found, err)
	}

	revertable, err := repo.LatestRevertableLendingBatch(ctx, "codex:pro", 2_000)
	if err != nil || revertable == nil || revertable.ID != "batch-1" {
		t.Fatalf("revertable = %+v err = %v, want batch-1", revertable, err)
	}
	expired, err := repo.LatestRevertableLendingBatch(ctx, "codex:pro", 6_000)
	if err != nil || expired != nil {
		t.Fatalf("expired lookup = %+v err = %v, want none", expired, err)
	}
}

// Q-11: the revert bar points at the latest batch whichever side wrote it. The
// lookup must not filter automatic batches out; the source travels with the row so
// the bar can label it.
func TestLatestRevertableBatchCountsEverySource(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	for _, batch := range []LendingBatchRecord{
		{ID: "batch-manual", PoolID: "codex:pro", Provider: "codex", PlanType: "pro", Source: "manual",
			Action: "write", Reason: "x", Result: "success", RequestedCount: 1, AppliedCount: 1,
			CreatedAtMS: 1_000, RevertExpiresAtMS: 10_000},
		{ID: "batch-auto", PoolID: "codex:pro", Provider: "codex", PlanType: "pro", Source: "auto",
			Action: "write", Reason: "x", Result: "success", RequestedCount: 1, AppliedCount: 1,
			CreatedAtMS: 2_000, RevertExpiresAtMS: 10_000},
	} {
		if err := repo.CreateLendingBatch(ctx, batch, []LendingSnapshotRecord{{
			BatchID: batch.ID, AuthIndex: "codex-a", Name: "codex-a.json", NewPriority: 10, WriteState: "written",
		}}); err != nil {
			t.Fatal(err)
		}
	}

	latest, err := repo.LatestRevertableLendingBatch(ctx, "codex:pro", 3_000)
	if err != nil || latest == nil || latest.ID != "batch-auto" || latest.Source != "auto" {
		t.Fatalf("latest = %+v err = %v, want the automatic batch", latest, err)
	}

	if err := repo.CreateLendingBatch(ctx, LendingBatchRecord{
		ID: "batch-manual-2", PoolID: "codex:pro", Provider: "codex", PlanType: "pro", Source: "manual",
		Action: "write", Reason: "x", Result: "success", RequestedCount: 1, AppliedCount: 1,
		CreatedAtMS: 2_500, RevertExpiresAtMS: 10_000,
	}, []LendingSnapshotRecord{{
		BatchID: "batch-manual-2", AuthIndex: "codex-a", Name: "codex-a.json", NewPriority: 20, WriteState: "written",
	}}); err != nil {
		t.Fatal(err)
	}
	latest, err = repo.LatestRevertableLendingBatch(ctx, "codex:pro", 3_000)
	if err != nil || latest == nil || latest.ID != "batch-manual-2" || latest.Source != "manual" {
		t.Fatalf("latest = %+v err = %v, want the newer manual batch", latest, err)
	}
}

// Lending batches and their snapshots roll with the hourly lifecycle pass, not
// with the managed loop. A batch is deleted only after its revert window has
// closed and the snapshot retention has passed; the adjustment row survives so
// the value-level record outlives the batch.
func TestLendingLifecycleKeepsRevertibleBatches(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	seed := func(id string, expires int64) {
		t.Helper()
		if err := repo.CreateLendingBatch(ctx, LendingBatchRecord{
			ID: id, PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
			Source: "manual", Action: "write", Reason: "x", Result: "success",
			RequestedCount: 1, AppliedCount: 1, CreatedAtMS: 1_000, RevertExpiresAtMS: expires,
		}, []LendingSnapshotRecord{{
			BatchID: id, AuthIndex: "codex-a", Name: "codex-a.json", NewPriority: 10,
			WriteState: "written",
		}}); err != nil {
			t.Fatal(err)
		}
	}
	seed("batch-old", 2_000)
	seed("batch-fresh", 5_000)
	if _, err := repo.BeginLendingAdjustment(ctx, LendingAdjustmentRecord{
		BatchID: "batch-old", OccurredAtMS: 1_100, Source: "manual", Action: "write",
		PoolID: "codex:pro", Provider: "codex", AuthIndex: "codex-a", Name: "codex-a.json", NewPriority: 10,
	}, LendingAuditMeta{}); err != nil {
		t.Fatal(err)
	}

	cutoffs := map[string]int64{LifecycleLendingSnapshots: 2_000}
	// The pass that publishes a horizon deletes nothing.
	if report, err := repo.RunLifecycle(ctx, cutoffs, 50); err != nil || report.Total() != 0 {
		t.Fatalf("publishing pass = %+v: %v", report, err)
	}
	report, err := repo.RunLifecycle(ctx, cutoffs, 50)
	if err != nil || report.Deleted["quota_lending_write_batches"] != 1 {
		t.Fatalf("report = %+v err = %v, want the expired batch deleted", report, err)
	}
	if snapshots, err := repo.LendingSnapshots(ctx, "batch-old"); err != nil || len(snapshots) != 0 {
		t.Fatalf("snapshots = %+v err = %v, want the expired batch pruned", snapshots, err)
	}
	if snapshots, err := repo.LendingSnapshots(ctx, "batch-fresh"); err != nil || len(snapshots) != 1 {
		t.Fatalf("snapshots = %+v err = %v, a batch inside its revert window must survive", snapshots, err)
	}
	page, err := repo.LendingAdjustments(ctx, LendingAdjustmentQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("adjustments = %+v err = %v, the long-lived record must survive the prune", page.Items, err)
	}

	cutoffs = map[string]int64{LifecycleLendingSnapshots: 6_000}
	if _, err := repo.RunLifecycle(ctx, cutoffs, 50); err != nil {
		t.Fatal(err)
	}
	if report, err := repo.RunLifecycle(ctx, cutoffs, 50); err != nil || report.Deleted["quota_lending_write_batches"] != 1 {
		t.Fatalf("report = %+v err = %v, want the second batch deleted once its window passed", report, err)
	}
	if snapshots, err := repo.LendingSnapshots(ctx, "batch-fresh"); err != nil || len(snapshots) != 0 {
		t.Fatalf("snapshots = %+v err = %v, want no orphan snapshot", snapshots, err)
	}
}
func TestLatestRevertableExcludesFullyRevertedBatch(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	if err := repo.CreateLendingBatch(ctx, LendingBatchRecord{
		ID: "batch-write", PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
		Source: "manual", Action: "write", Reason: "x", Result: "success",
		RequestedCount: 1, AppliedCount: 1, CreatedAtMS: 1_000, RevertExpiresAtMS: 9_000,
	}, []LendingSnapshotRecord{{
		BatchID: "batch-write", AuthIndex: "codex-a", Name: "codex-a.json",
		NewPriority: 10, WriteState: "written",
	}}); err != nil {
		t.Fatal(err)
	}
	latest, err := repo.LatestRevertableLendingBatch(ctx, "codex:pro", 2_000)
	if err != nil || latest == nil || latest.ID != "batch-write" {
		t.Fatalf("latest = %+v err = %v, want batch-write", latest, err)
	}

	if err := repo.CreateLendingBatch(ctx, LendingBatchRecord{
		ID: "batch-revert", PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
		Source: "manual", Action: "revert", Reason: "撤回", Result: "success",
		RevertOfBatchID: "batch-write", RequestedCount: 1, AppliedCount: 1,
		CreatedAtMS: 2_000, RevertExpiresAtMS: 0,
	}, nil); err != nil {
		t.Fatal(err)
	}
	latest, err = repo.LatestRevertableLendingBatch(ctx, "codex:pro", 3_000)
	if err != nil || latest != nil {
		t.Fatalf("latest = %+v err = %v, a fully reverted batch must not be offered again", latest, err)
	}
}

func TestLendingAdjustmentsRejectsMalformedCursor(t *testing.T) {
	repo := openLendingRepository(t)
	_, err := repo.LendingAdjustments(context.Background(), LendingAdjustmentQuery{Cursor: "1:x"})
	if !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("err = %v, want ErrInvalidCursor", err)
	}
}

// The revert bar points at the newest revertible batch whether a person or the
// managed loop wrote it, and the row carries the source so the console can
// label it.
func TestLatestRevertableIncludesAutomaticBatches(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	if err := repo.CreateLendingBatch(ctx, LendingBatchRecord{
		ID: "batch-auto", PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
		Source: "auto", Action: "write", Reason: "托管调节", Result: "success",
		RequestedCount: 1, AppliedCount: 1, CreatedAtMS: 1_000, RevertExpiresAtMS: 9_000,
	}, []LendingSnapshotRecord{{
		BatchID: "batch-auto", AuthIndex: "codex-a", Name: "codex-a.json",
		NewPriority: 10, WriteState: "written",
	}}); err != nil {
		t.Fatal(err)
	}
	latest, err := repo.LatestRevertableLendingBatch(ctx, "codex:pro", 2_000)
	if err != nil || latest == nil || latest.ID != "batch-auto" || latest.Source != "auto" {
		t.Fatalf("latest = %+v err = %v, want the automatic batch with its source", latest, err)
	}
}

// A batch the process never finished has applied_count == 0, but a snapshot it
// already marked written is still revertible and must be offered.
func TestLatestRevertableFindsInterruptedBatchWithWrittenSnapshot(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	if err := repo.CreateLendingBatch(ctx, LendingBatchRecord{
		ID: "batch-interrupted", PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
		Source: "manual", Action: "write", Reason: "x", Result: "interrupted",
		RequestedCount: 2, AppliedCount: 0, CreatedAtMS: 1_000, RevertExpiresAtMS: 9_000,
	}, []LendingSnapshotRecord{{
		BatchID: "batch-interrupted", AuthIndex: "codex-a", Name: "codex-a.json",
		NewPriority: 10, WriteState: "written",
	}}); err != nil {
		t.Fatal(err)
	}
	latest, err := repo.LatestRevertableLendingBatch(ctx, "codex:pro", 2_000)
	if err != nil || latest == nil || latest.ID != "batch-interrupted" {
		t.Fatalf("latest = %+v err = %v, want the interrupted batch", latest, err)
	}
}

// A needs_review batch can hold a pending snapshot for a card CPA already
// changed (the snapshot write itself failed), so the latest-revertable lookup
// must offer it even without a written/uncertain row. The revert then compares
// the live value.
func TestLatestRevertableFindsNeedsReviewBatchWithPendingSnapshot(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	if err := repo.CreateLendingBatch(ctx, LendingBatchRecord{
		ID: "batch-review", PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
		Source: "manual", Action: "write", Reason: "x", Result: "needs_review",
		RequestedCount: 1, AppliedCount: 0, CreatedAtMS: 1_000, RevertExpiresAtMS: 9_000,
	}, []LendingSnapshotRecord{{
		BatchID: "batch-review", AuthIndex: "codex-a", Name: "codex-a.json",
		NewPriority: 10, WriteState: "pending",
	}}); err != nil {
		t.Fatal(err)
	}
	latest, err := repo.LatestRevertableLendingBatch(ctx, "codex:pro", 2_000)
	if err != nil || latest == nil || latest.ID != "batch-review" {
		t.Fatalf("latest = %+v err = %v, want the needs_review batch", latest, err)
	}
}

// The per-card daily limit is the managed loop's budget: an operator's manual
// write must not spend it, but a manual write still counts as the pool's last
// adjustment so the loop does not immediately undo it.
func TestLendingAdjustmentCountsOnlyAutomaticWrites(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	for index, source := range []string{"manual", "auto"} {
		occurred := int64(1_000 + index*500)
		id, err := repo.BeginLendingAdjustment(ctx, LendingAdjustmentRecord{
			BatchID: "batch-1", OccurredAtMS: occurred, Source: source, Action: "write",
			PoolID: "codex:pro", Provider: "codex", AuthIndex: "codex-a", Name: "codex-a.json",
			NewPriority: 10, Reason: "x",
		}, LendingAuditMeta{})
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.CompleteLendingAdjustment(ctx, id, "success", "", LendingAuditMeta{}, occurred+1); err != nil {
			t.Fatal(err)
		}
	}
	counts, err := repo.LendingAdjustmentCounts(ctx, []string{"codex-a"}, 0)
	if err != nil || counts["codex-a"] != 1 {
		t.Fatalf("counts = %v err = %v, only the automatic write may count", counts, err)
	}
	last, err := repo.LastLendingAdjustmentAt(ctx, "codex:pro")
	if err != nil || last == nil || *last != 1_500 {
		t.Fatalf("last = %v err = %v, every successful write keeps the pool paced", last, err)
	}
}
