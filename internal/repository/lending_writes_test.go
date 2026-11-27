package repository

import (
	"context"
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
	if rows[0].Written || rows[1].Written {
		t.Fatal("snapshots must start unwritten")
	}

	if err := repo.MarkLendingSnapshotWritten(ctx, "batch-1", "codex-a"); err != nil {
		t.Fatalf("mark written: %v", err)
	}
	rows, err = repo.LendingSnapshots(ctx, "batch-1")
	if err != nil {
		t.Fatal(err)
	}
	if !rows[0].Written || rows[1].Written {
		t.Fatalf("written flags = %v/%v, want only codex-a", rows[0].Written, rows[1].Written)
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
	if err := repo.CreateLendingBatch(ctx, batch, nil); err != nil {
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
	if counts["codex-a"] != 1 || counts["codex-b"] != 0 {
		t.Fatalf("counts = %v, want only the successful write", counts)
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
			BatchID: batch.ID, AuthIndex: "codex-a", Name: "codex-a.json", NewPriority: 10, Written: true,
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
		BatchID: "batch-manual-2", AuthIndex: "codex-a", Name: "codex-a.json", NewPriority: 20, Written: true,
	}}); err != nil {
		t.Fatal(err)
	}
	latest, err = repo.LatestRevertableLendingBatch(ctx, "codex:pro", 3_000)
	if err != nil || latest == nil || latest.ID != "batch-manual-2" || latest.Source != "manual" {
		t.Fatalf("latest = %+v err = %v, want the newer manual batch", latest, err)
	}
}

func TestLendingPruneKeepsAdjustments(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	if err := repo.CreateLendingBatch(ctx, LendingBatchRecord{
		ID: "batch-old", PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
		Source: "manual", Action: "write", Reason: "x", Result: "success",
		RequestedCount: 1, AppliedCount: 1, CreatedAtMS: 1_000, RevertExpiresAtMS: 2_000,
	}, []LendingSnapshotRecord{{
		BatchID: "batch-old", AuthIndex: "codex-a", Name: "codex-a.json", NewPriority: 10,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.BeginLendingAdjustment(ctx, LendingAdjustmentRecord{
		BatchID: "batch-old", OccurredAtMS: 1_100, Source: "manual", Action: "write",
		PoolID: "codex:pro", Provider: "codex", AuthIndex: "codex-a", Name: "codex-a.json", NewPriority: 10,
	}, LendingAuditMeta{}); err != nil {
		t.Fatal(err)
	}

	removed, err := repo.DeleteLendingBatchesBefore(ctx, 2_000)
	if err != nil || removed != 1 {
		t.Fatalf("removed = %d err = %v, want one batch", removed, err)
	}
	if snapshots, err := repo.LendingSnapshots(ctx, "batch-old"); err != nil || len(snapshots) != 0 {
		t.Fatalf("snapshots = %+v err = %v, want pruned", snapshots, err)
	}
	page, err := repo.LendingAdjustments(ctx, LendingAdjustmentQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("adjustments = %+v err = %v, the long-lived record must survive the prune", page.Items, err)
	}
}
