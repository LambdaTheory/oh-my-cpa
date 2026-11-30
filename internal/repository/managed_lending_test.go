package repository

import (
	"context"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
)

// These pin the managed-hosting rows the loop depends on. The in-memory fake the
// state machine tests use cannot catch a column that was never written, so each
// read here goes through SQLite.
func TestManagedProviderRoundTrip(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	last := int64(1_500)
	next := int64(9_000)
	current := 20
	target := 10
	state := managed.ProviderState{
		Provider:     "codex",
		State:        managed.StatePaused,
		ReasonCode:   managed.ReasonManualChange,
		Reason:       "A credential priority is not the value OMC last set",
		ReasonValues: managed.ReasonValues{CardName: "ops@acme-labs.example", AuthIndex: "codex-a", CurrentPriority: &current, TargetPriority: &target, DailyCount: 2, ErrorCode: "cpa_rejected"},
		SinceMS:      500,
		LastAdjustment: &managed.Adjustment{
			OccurredAtMS: 1_400,
			BatchID:      "batch-1",
			Source:       lending.SourceAuto,
			Reason:       "The recommended order changed",
			Cards:        []managed.AdjustmentCard{{AuthIndex: "codex-a", Name: "ops@acme-labs.example", OldPriority: &current, NewPriority: 10}},
		},
		NextEarliestMS:    &next,
		DailyLimitReached: true,
		Rebaseline:        true,
		UpdatedAtMS:       last,
	}
	if err := repo.SaveManagedProvider(ctx, state); err != nil {
		t.Fatal(err)
	}

	stored, found, err := repo.GetManagedProvider(ctx, "codex")
	if err != nil || !found {
		t.Fatalf("get: %v %v", found, err)
	}
	if stored.State != state.State || stored.ReasonCode != state.ReasonCode || stored.SinceMS != state.SinceMS ||
		stored.UpdatedAtMS != state.UpdatedAtMS || !stored.DailyLimitReached || !stored.Rebaseline {
		t.Fatalf("stored = %+v", stored)
	}
	if stored.ReasonValues.CardName != "ops@acme-labs.example" || stored.ReasonValues.DailyCount != 2 ||
		stored.ReasonValues.ErrorCode != "cpa_rejected" || stored.ReasonValues.TargetPriority == nil ||
		*stored.ReasonValues.TargetPriority != 10 {
		t.Fatalf("reason values = %+v", stored.ReasonValues)
	}
	if stored.LastAdjustment == nil || stored.LastAdjustment.BatchID != "batch-1" ||
		stored.LastAdjustment.Source != lending.SourceAuto || len(stored.LastAdjustment.Cards) != 1 ||
		stored.LastAdjustment.Cards[0].Name != "ops@acme-labs.example" {
		t.Fatalf("last adjustment = %+v", stored.LastAdjustment)
	}
	if stored.NextEarliestMS == nil || *stored.NextEarliestMS != next {
		t.Fatalf("next earliest = %v", stored.NextEarliestMS)
	}

	// A running provider has no next earliest and no last adjustment; the read must
	// not resurrect the previous values.
	if err := repo.SaveManagedProvider(ctx, managed.ProviderState{
		Provider: "codex", State: managed.StateRunning, UpdatedAtMS: 2_000,
	}); err != nil {
		t.Fatal(err)
	}
	stored, _, err = repo.GetManagedProvider(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if stored.NextEarliestMS != nil || stored.LastAdjustment != nil || stored.ReasonValues != (managed.ReasonValues{}) {
		t.Fatalf("cleared state = %+v", stored)
	}

	states, err := repo.ListManagedProviders(ctx)
	if err != nil || len(states) != 1 || states[0].Provider != "codex" {
		t.Fatalf("list = %+v %v", states, err)
	}
	if err := repo.RemoveManagedProvider(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := repo.GetManagedProvider(ctx, "codex"); found {
		t.Fatal("the provider row must be gone")
	}
}

func TestManagedProposalsPoolsAndSettings(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	current := 0
	proposal := managed.Proposal{
		PoolID:   "codex:pro",
		Provider: "codex",
		Cards: []managed.ProposalCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", Current: &current, Target: 10, ObservedAtMS: 1_000},
			{AuthIndex: "codex-b", Name: "codex-b.json", Current: nil, Target: 20, ObservedAtMS: 1_000},
		},
		Confirmed:   true,
		CreatedAtMS: 1_000,
		UpdatedAtMS: 2_000,
	}
	if err := repo.SaveManagedProposal(ctx, proposal); err != nil {
		t.Fatal(err)
	}
	stored, found, err := repo.GetManagedProposal(ctx, "codex:pro")
	if err != nil || !found {
		t.Fatalf("proposal: %v %v", found, err)
	}
	if !stored.Confirmed || len(stored.Cards) != 2 || stored.Cards[0].Target != 10 ||
		stored.Cards[0].Current == nil || *stored.Cards[0].Current != 0 ||
		stored.Cards[1].Current != nil || stored.Cards[1].ObservedAtMS != 1_000 {
		t.Fatalf("stored proposal = %+v", stored)
	}

	adjustmentAt := int64(7_000)
	if err := repo.SaveManagedPool(ctx, managed.PoolState{
		PoolID: "codex:pro", Provider: "codex", LastAdjustmentAtMS: &adjustmentAt, LastBatchID: "batch-1", UpdatedAtMS: 7_000,
	}); err != nil {
		t.Fatal(err)
	}
	pool, found, err := repo.GetManagedPool(ctx, "codex:pro")
	if err != nil || !found || pool.LastBatchID != "batch-1" || pool.LastAdjustmentAtMS == nil || *pool.LastAdjustmentAtMS != adjustmentAt {
		t.Fatalf("pool = %+v %v %v", pool, found, err)
	}

	if err := repo.DeleteManagedProposal(ctx, "codex:pro"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := repo.GetManagedProposal(ctx, "codex:pro"); found {
		t.Fatal("the proposal must be deleted")
	}

	// The shipped settings row is off; saving keeps the level.
	settings, err := repo.GetManagedSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if settings.WebEnabled || settings.NotificationLevel != "all" {
		t.Fatalf("shipped settings = %+v", settings)
	}
	if err := repo.SaveManagedSettings(ctx, managed.Settings{WebEnabled: true, NotificationLevel: "pause_failure", UpdatedAtMS: 3_000}); err != nil {
		t.Fatal(err)
	}
	if settings, err = repo.GetManagedSettings(ctx); err != nil || !settings.WebEnabled || settings.NotificationLevel != "pause_failure" {
		t.Fatalf("saved settings = %+v %v", settings, err)
	}
}

func TestManagedBaselinesAndDailyCounts(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	if err := repo.UpsertPriorityBaseline(ctx, managed.Baseline{
		AuthIndex: "codex-a", Name: "codex-a.json", Provider: "codex", Priority: 10, Source: lending.SourceManual, BatchID: "batch-1", UpdatedAtMS: 1_000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertPriorityBaseline(ctx, managed.Baseline{
		AuthIndex: "codex-a", Name: "codex-a.json", Provider: "codex", Priority: 20, Source: lending.SourceAuto, UpdatedAtMS: 2_000,
	}); err != nil {
		t.Fatal(err)
	}
	baselines, err := repo.ListPriorityBaselines(ctx, []string{"codex-a", "codex-b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(baselines) != 1 || baselines["codex-a"].Priority != 20 || baselines["codex-a"].Source != lending.SourceAuto {
		t.Fatalf("baselines = %+v", baselines)
	}

	if count, err := repo.IncrementCardDailyCount(ctx, "codex-a", "2026-11-27", 1_000); err != nil || count != 1 {
		t.Fatalf("first count = %d %v", count, err)
	}
	if count, err := repo.IncrementCardDailyCount(ctx, "codex-a", "2026-11-27", 2_000); err != nil || count != 2 {
		t.Fatalf("second count = %d %v", count, err)
	}
	if count, err := repo.IncrementCardDailyCount(ctx, "codex-a", "2026-11-28", 3_000); err != nil || count != 1 {
		t.Fatalf("next day = %d %v", count, err)
	}
	counts, err := repo.CardDailyCounts(ctx, []string{"codex-a", "codex-b"}, "2026-11-27")
	if err != nil {
		t.Fatal(err)
	}
	if counts["codex-a"] != 2 || counts["codex-b"] != 0 {
		t.Fatalf("counts = %+v", counts)
	}
}

// The pool interval reads the shared write history, so a manual batch and a revert
// space out the loop's next write just like the loop's own batch does. A failed
// write does not: nothing changed, so there is nothing to wait for.
func TestLastLendingAdjustmentCoversEverySource(t *testing.T) {
	repo := openLendingRepository(t)
	ctx := context.Background()
	if at, err := repo.LastLendingAdjustmentAt(ctx, "codex:pro"); err != nil || at != nil {
		t.Fatalf("empty pool = %v %v", at, err)
	}
	for _, row := range []struct {
		batch  string
		source string
		action string
		atMS   int64
		result string
	}{
		{"batch-manual", "manual", "write", 1_000, "success"},
		{"batch-auto", "auto", "write", 2_000, "success"},
		{"batch-revert", "manual", "revert", 3_000, "success"},
		{"batch-failed", "auto", "write", 4_000, "failure"},
	} {
		id, err := repo.BeginLendingAdjustment(ctx, LendingAdjustmentRecord{
			BatchID: row.batch, OccurredAtMS: row.atMS, Source: row.source, Action: row.action,
			PoolID: "codex:pro", Provider: "codex", AuthIndex: "codex-a", Name: "codex-a.json",
			NewPriority: 10, Reason: "test",
		}, LendingAuditMeta{})
		if err != nil {
			t.Fatalf("begin %s: %v", row.batch, err)
		}
		if err := repo.CompleteLendingAdjustment(ctx, id, row.result, "", LendingAuditMeta{}, row.atMS+10); err != nil {
			t.Fatalf("complete %s: %v", row.batch, err)
		}
	}
	at, err := repo.LastLendingAdjustmentAt(ctx, "codex:pro")
	if err != nil {
		t.Fatal(err)
	}
	if at == nil || *at != 3_000 {
		t.Fatalf("last adjustment = %v, want the successful revert at 3_000", at)
	}
}
