package api

import (
	"context"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/feishu"
	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

func priorityPtr(value int) *int { return &value }

// The lending payload is what the morning card says happened. It must survive a
// restart exactly, including each card's old and new priority, so a queued night
// of adjustments still reads the same after the process comes back.
func TestFeishuLendingPayloadSurvivesSQLiteReload(t *testing.T) {
	_, repo, _, _ := newFeishuAPITest(t)
	store := feishuStore{repo: repo}
	now := time.Date(2026, 11, 27, 23, 30, 0, 0, time.UTC)
	next := now.Add(time.Hour).UnixMilli()
	state := feishu.EmptyState()
	state.Outbox = []feishu.Notification{
		{
			ID: "lending:adjusted:synthetic", Kind: feishu.KindLendingAdjusted, State: feishu.NotifyQueued,
			OccurredAt: now, CreatedAt: now,
			Lending: []lending.NotifyEvent{{
				ID: "synthetic", Kind: lending.NotifyAdjusted, Provider: "codex",
				PoolLabels: []string{"codex · Plus"}, OccurredAtMS: now.UnixMilli(),
				Source: lending.SourceAuto, ReasonCode: "all_changed",
				Cards: []lending.NotifyCard{
					{Name: "卡 A", OldPriority: priorityPtr(3), NewPriority: priorityPtr(5)},
					{Name: "卡 B", OldPriority: priorityPtr(5), NewPriority: priorityPtr(3)},
				},
				NextEarliestMS: &next, BatchID: "batch-synthetic",
			}},
		},
		{
			ID: "lending:failed:synthetic", Kind: feishu.KindLendingFailed, State: feishu.NotifyPending,
			OccurredAt: now, CreatedAt: now,
			Lending: []lending.NotifyEvent{{
				ID: "failed-synthetic", Kind: lending.NotifyFailed, Provider: "claude",
				OccurredAtMS: now.UnixMilli(), Source: lending.SourceAuto, ReasonCode: "write_failed",
				Cards:     []lending.NotifyCard{{Name: "卡 C", OldPriority: priorityPtr(7), NewPriority: priorityPtr(1)}},
				ErrorCode: lending.ErrorReadbackMismatch, Retried: 1, BatchID: "batch-synthetic",
			}},
		},
	}
	if err := store.Save(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Outbox) != 2 || len(loaded.Outbox[0].Lending) != 1 || len(loaded.Outbox[1].Lending) != 1 {
		t.Fatalf("lending payload lost: %+v", loaded.Outbox)
	}
	adjusted := loaded.Outbox[0].Lending[0]
	if adjusted.Kind != lending.NotifyAdjusted || adjusted.Provider != "codex" || adjusted.ReasonCode != "all_changed" {
		t.Fatalf("adjustment changed in transit: %+v", adjusted)
	}
	if len(adjusted.PoolLabels) != 1 || adjusted.PoolLabels[0] != "codex · Plus" {
		t.Fatalf("pool labels changed in transit: %+v", adjusted.PoolLabels)
	}
	if adjusted.Source != lending.SourceAuto || len(adjusted.Cards) != 2 {
		t.Fatalf("adjustment provenance or cards changed in transit: %+v", adjusted)
	}
	if adjusted.Cards[0].Name != "卡 A" || *adjusted.Cards[0].OldPriority != 3 || *adjusted.Cards[0].NewPriority != 5 {
		t.Fatalf("card change changed in transit: %+v", adjusted.Cards[0])
	}
	if adjusted.NextEarliestMS == nil || *adjusted.NextEarliestMS != next {
		t.Fatalf("next earliest changed in transit: %+v", adjusted.NextEarliestMS)
	}
	failed := loaded.Outbox[1].Lending[0]
	if failed.Kind != lending.NotifyFailed || failed.ErrorCode != lending.ErrorReadbackMismatch || failed.Retried != 1 {
		t.Fatalf("failure detail changed in transit: %+v", failed)
	}
	if len(failed.Cards) != 1 || *failed.Cards[0].OldPriority != 7 || *failed.Cards[0].NewPriority != 1 {
		t.Fatalf("failed card changed in transit: %+v", failed.Cards)
	}
	if failed.BatchID != "batch-synthetic" || failed.OccurredAtMS != now.UnixMilli() {
		t.Fatalf("failure identity changed in transit: %+v", failed)
	}
}
