package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

// lendingStore adapts the repository's row types to the engine's domain types.
// The engine never sees SQL and the repository never imports the engine, so the
// conversion lives here, in one place, and a schema change breaks the adapter
// rather than a business rule.
type lendingStore struct {
	repo *repository.Repository
}

func (s lendingStore) CreateBatch(ctx context.Context, batch lending.Batch, snapshots []lending.Snapshot) error {
	records := make([]repository.LendingSnapshotRecord, 0, len(snapshots))
	for _, snapshot := range snapshots {
		records = append(records, repository.LendingSnapshotRecord{
			BatchID:     snapshot.BatchID,
			AuthIndex:   snapshot.AuthIndex,
			Name:        snapshot.Name,
			DisplayName: snapshot.DisplayName,
			OldPriority: snapshot.OldPriority,
			NewPriority: snapshot.NewPriority,
			WriteState:  snapshot.WriteState,
		})
	}
	return storeFailure(s.repo.CreateLendingBatch(ctx, lendingBatchRecord(batch), records))
}

func (s lendingStore) CompleteBatch(ctx context.Context, id string, summary lending.BatchSummary, completedAtMS int64) error {
	return storeFailure(s.repo.CompleteLendingBatch(ctx, id, summary.Result, summary.ReasonCode,
		summary.Applied, summary.Failed, summary.Skipped, summary.NotAttempted, completedAtMS))
}

func (s lendingStore) Batch(ctx context.Context, id string) (lending.Batch, error) {
	record, err := s.repo.LendingBatch(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return lending.Batch{}, lending.ErrBatchNotFound
	}
	if err != nil {
		return lending.Batch{}, storeFailure(err)
	}
	return lendingBatchFromRecord(record), nil
}

func (s lendingStore) Snapshots(ctx context.Context, batchID string) ([]lending.Snapshot, error) {
	records, err := s.repo.LendingSnapshots(ctx, batchID)
	if err != nil {
		return nil, storeFailure(err)
	}
	snapshots := make([]lending.Snapshot, 0, len(records))
	for _, record := range records {
		snapshots = append(snapshots, lending.Snapshot{
			BatchID:     record.BatchID,
			AuthIndex:   record.AuthIndex,
			Name:        record.Name,
			DisplayName: record.DisplayName,
			OldPriority: record.OldPriority,
			NewPriority: record.NewPriority,
			WriteState:  record.WriteState,
		})
	}
	return snapshots, nil
}

func (s lendingStore) SetSnapshotWriteState(ctx context.Context, batchID, authIndex, state string) error {
	return storeFailure(s.repo.SetLendingSnapshotWriteState(ctx, batchID, authIndex, state))
}

func (s lendingStore) RunningBatches(ctx context.Context) ([]lending.Batch, error) {
	records, err := s.repo.RunningLendingBatches(ctx)
	if err != nil {
		return nil, storeFailure(err)
	}
	batches := make([]lending.Batch, 0, len(records))
	for _, record := range records {
		batches = append(batches, lendingBatchFromRecord(record))
	}
	return batches, nil
}

func (s lendingStore) InterruptAdjustments(ctx context.Context, batchID string, completedAtMS int64, errorCode string) error {
	return storeFailure(s.repo.InterruptLendingAdjustments(ctx, batchID, completedAtMS, errorCode))
}

func (s lendingStore) BeginAdjustment(ctx context.Context, adjustment lending.Adjustment, meta lending.AuditMeta) (int64, error) {
	id, err := s.repo.BeginLendingAdjustment(ctx, lendingAdjustmentRecord(adjustment), lendingAuditMeta(meta))
	if err != nil {
		return 0, storeFailure(err)
	}
	return id, nil
}

// storeFailure keeps a persistence failure distinct from a CPA failure: the
// console must not tell the operator CPA refused when the row could not be read
// or written.
func storeFailure(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %v", lending.ErrStoreUnavailable, err)
}

func (s lendingStore) RecordSettledAdjustment(ctx context.Context, adjustment lending.Adjustment, meta lending.AuditMeta) error {
	return storeFailure(s.repo.RecordLendingSettlement(ctx, lendingAdjustmentRecord(adjustment), lendingAuditMeta(meta)))
}

func (s lendingStore) CompleteAdjustment(ctx context.Context, id int64, result, errorCode string, meta lending.AuditMeta, completedAtMS int64) error {
	return storeFailure(s.repo.CompleteLendingAdjustment(ctx, id, result, errorCode, lendingAuditMeta(meta), completedAtMS))
}

func (s lendingStore) LatestRevertableBatch(ctx context.Context, poolID string, nowMS int64) (*lending.Batch, error) {
	record, err := s.repo.LatestRevertableLendingBatch(ctx, poolID, nowMS)
	if err != nil || record == nil {
		return nil, storeFailure(err)
	}
	batch := lendingBatchFromRecord(*record)
	return &batch, nil
}

func (s lendingStore) Adjustments(ctx context.Context, query lending.AdjustmentQuery) (lending.AdjustmentPage, error) {
	page, err := s.repo.LendingAdjustments(ctx, repository.LendingAdjustmentQuery{
		Limit:    query.Limit,
		Cursor:   query.Cursor,
		Source:   string(query.Source),
		Provider: query.Provider,
		PoolID:   query.PoolID,
	})
	if err != nil {
		if errors.Is(err, repository.ErrInvalidCursor) {
			return lending.AdjustmentPage{}, fmt.Errorf("%w: invalid cursor", lending.ErrInvalidRequest)
		}
		return lending.AdjustmentPage{}, storeFailure(err)
	}
	items := make([]lending.Adjustment, 0, len(page.Items))
	for _, record := range page.Items {
		items = append(items, lendingAdjustmentFromRecord(record))
	}
	return lending.AdjustmentPage{Items: items, NextCursor: page.NextCursor}, nil
}

func (s lendingStore) UpsertBaseline(ctx context.Context, baseline lending.Baseline) error {
	return storeFailure(s.repo.UpsertLendingBaseline(ctx, repository.LendingBaselineRecord{
		AuthIndex:   baseline.AuthIndex,
		Name:        baseline.Name,
		Provider:    baseline.Provider,
		Priority:    baseline.Priority,
		Source:      string(baseline.Source),
		BatchID:     baseline.BatchID,
		UpdatedAtMS: baseline.UpdatedAtMS,
	}))
}

func (s lendingStore) Baseline(ctx context.Context, authIndex string) (lending.Baseline, bool, error) {
	record, found, err := s.repo.LendingBaseline(ctx, authIndex)
	if err != nil || !found {
		return lending.Baseline{}, found, storeFailure(err)
	}
	return lending.Baseline{
		AuthIndex:   record.AuthIndex,
		Name:        record.Name,
		Provider:    record.Provider,
		Priority:    record.Priority,
		Source:      lending.Source(record.Source),
		BatchID:     record.BatchID,
		UpdatedAtMS: record.UpdatedAtMS,
	}, true, nil
}

func (s lendingStore) LastAdjustmentAt(ctx context.Context, poolID string) (*int64, error) {
	return s.repo.LastLendingAdjustmentAt(ctx, poolID)
}

func (s lendingStore) AdjustmentCounts(ctx context.Context, authIndexes []string, sinceMS int64) (map[string]int, error) {
	return s.repo.LendingAdjustmentCounts(ctx, authIndexes, sinceMS)
}

func lendingBatchRecord(batch lending.Batch) repository.LendingBatchRecord {
	return repository.LendingBatchRecord{
		ID:                batch.ID,
		PoolID:            batch.PoolID,
		Provider:          batch.Provider,
		PlanType:          batch.PlanType,
		Source:            string(batch.Source),
		Action:            batch.Action,
		Reason:            batch.Reason,
		Result:            batch.Result,
		ReasonCode:        batch.ReasonCode,
		RevertOfBatchID:   batch.RevertOfBatchID,
		RequestedCount:    batch.RequestedCount,
		AppliedCount:      batch.AppliedCount,
		FailedCount:       batch.FailedCount,
		SkippedCount:      batch.SkippedCount,
		NotAttemptedCount: batch.NotAttemptedCount,
		CreatedAtMS:       batch.CreatedAtMS,
		CompletedAtMS:     batch.CompletedAtMS,
		RevertExpiresAtMS: batch.RevertExpiresAtMS,
	}
}

func lendingBatchFromRecord(record repository.LendingBatchRecord) lending.Batch {
	return lending.Batch{
		ID:                record.ID,
		PoolID:            record.PoolID,
		Provider:          record.Provider,
		PlanType:          record.PlanType,
		Source:            lending.Source(record.Source),
		Action:            record.Action,
		Reason:            record.Reason,
		Result:            record.Result,
		ReasonCode:        record.ReasonCode,
		RevertOfBatchID:   record.RevertOfBatchID,
		RequestedCount:    record.RequestedCount,
		AppliedCount:      record.AppliedCount,
		FailedCount:       record.FailedCount,
		SkippedCount:      record.SkippedCount,
		NotAttemptedCount: record.NotAttemptedCount,
		CreatedAtMS:       record.CreatedAtMS,
		CompletedAtMS:     record.CompletedAtMS,
		RevertExpiresAtMS: record.RevertExpiresAtMS,
	}
}

func lendingAdjustmentRecord(adjustment lending.Adjustment) repository.LendingAdjustmentRecord {
	return repository.LendingAdjustmentRecord{
		ID:            adjustment.ID,
		BatchID:       adjustment.BatchID,
		OccurredAtMS:  adjustment.OccurredAtMS,
		CompletedAtMS: adjustment.CompletedAtMS,
		Source:        string(adjustment.Source),
		Action:        adjustment.Action,
		PoolID:        adjustment.PoolID,
		Provider:      adjustment.Provider,
		AuthIndex:     adjustment.AuthIndex,
		Name:          adjustment.Name,
		DisplayName:   adjustment.DisplayName,
		OldPriority:   adjustment.OldPriority,
		NewPriority:   adjustment.NewPriority,
		Reason:        adjustment.Reason,
		Result:        adjustment.Result,
		ErrorCode:     adjustment.ErrorCode,
	}
}

func lendingAdjustmentFromRecord(record repository.LendingAdjustmentRecord) lending.Adjustment {
	return lending.Adjustment{
		ID:            record.ID,
		BatchID:       record.BatchID,
		OccurredAtMS:  record.OccurredAtMS,
		CompletedAtMS: record.CompletedAtMS,
		Source:        lending.Source(record.Source),
		Action:        record.Action,
		PoolID:        record.PoolID,
		Provider:      record.Provider,
		AuthIndex:     record.AuthIndex,
		Name:          record.Name,
		DisplayName:   record.DisplayName,
		OldPriority:   record.OldPriority,
		NewPriority:   record.NewPriority,
		Reason:        record.Reason,
		Result:        record.Result,
		ErrorCode:     record.ErrorCode,
	}
}

func lendingAuditMeta(meta lending.AuditMeta) repository.LendingAuditMeta {
	return repository.LendingAuditMeta{
		RequestID:       meta.RequestID,
		SourceSummary:   meta.SourceSummary,
		ClientRequestID: meta.ClientRequestID,
	}
}
