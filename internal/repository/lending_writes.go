package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// LendingBatchRecord is one batch header. The API adapter converts it to and
// from internal/lending's domain type; this package only knows rows.
type LendingBatchRecord struct {
	ID                string
	PoolID            string
	Provider          string
	PlanType          string
	Source            string
	Action            string
	Reason            string
	Result            string
	ReasonCode        string
	RevertOfBatchID   string
	RequestedCount    int
	AppliedCount      int
	FailedCount       int
	SkippedCount      int
	NotAttemptedCount int
	CreatedAtMS       int64
	CompletedAtMS     *int64
	RevertExpiresAtMS int64
}

type LendingSnapshotRecord struct {
	BatchID     string
	AuthIndex   string
	Name        string
	DisplayName string
	OldPriority *int
	NewPriority int
	WriteState  string
}

type LendingAdjustmentRecord struct {
	ID            int64
	BatchID       string
	OccurredAtMS  int64
	CompletedAtMS *int64
	Source        string
	Action        string
	PoolID        string
	Provider      string
	AuthIndex     string
	Name          string
	DisplayName   string
	OldPriority   *int
	NewPriority   int
	Reason        string
	Result        string
	ErrorCode     string
}

type LendingBaselineRecord struct {
	AuthIndex   string
	Name        string
	Provider    string
	Priority    int
	Source      string
	BatchID     string
	UpdatedAtMS int64
}

type LendingAdjustmentQuery struct {
	Limit    int
	Cursor   string
	Source   string
	Provider string
	PoolID   string
}

type LendingAdjustmentPage struct {
	Items      []LendingAdjustmentRecord
	NextCursor string
}

// LendingAuditMeta carries the HTTP-only parts of the two audit rows a write
// produces. A background caller leaves them empty.
type LendingAuditMeta struct {
	RequestID       string
	SourceSummary   string
	ClientRequestID string
}

const lendingBatchColumns = `id, pool_id, provider, plan_type, source, action, reason,
	result, reason_code, revert_of_batch_id, requested_count, applied_count, failed_count,
	skipped_count, not_attempted_count, created_at_ms, completed_at_ms, revert_expires_at_ms`

func (r *Repository) CreateLendingBatch(ctx context.Context, batch LendingBatchRecord, snapshots []LendingSnapshotRecord) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	tx, err := r.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin lending batch: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO quota_lending_write_batches (id, pool_id, provider, plan_type, source,
			action, reason, result, reason_code, revert_of_batch_id, requested_count,
			applied_count, failed_count, skipped_count, not_attempted_count, created_at_ms,
			completed_at_ms, revert_expires_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		batch.ID, batch.PoolID, batch.Provider, batch.PlanType, batch.Source,
		batch.Action, batch.Reason, batch.Result, batch.ReasonCode, batch.RevertOfBatchID,
		batch.RequestedCount, batch.AppliedCount, batch.FailedCount, batch.SkippedCount,
		batch.NotAttemptedCount, batch.CreatedAtMS, nullableInt64(batch.CompletedAtMS),
		batch.RevertExpiresAtMS,
	); err != nil {
		return fmt.Errorf("insert lending batch: %w", err)
	}
	for _, snapshot := range snapshots {
		state := snapshot.WriteState
		if state == "" {
			state = "pending"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO quota_lending_write_snapshots (batch_id, auth_index, name, display_name,
				old_priority, new_priority, write_state)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			snapshot.BatchID, snapshot.AuthIndex, snapshot.Name, snapshot.DisplayName,
			nullableInt(snapshot.OldPriority), snapshot.NewPriority, state,
		); err != nil {
			return fmt.Errorf("insert lending snapshot: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit lending batch: %w", err)
	}
	return nil
}

func (r *Repository) CompleteLendingBatch(ctx context.Context, id, result, reasonCode string, applied, failed, skipped, notAttempted int, completedAtMS int64) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	tx, err := r.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin lending batch completion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	update, err := tx.ExecContext(ctx, `
		UPDATE quota_lending_write_batches
		SET result = ?, reason_code = ?, applied_count = ?, failed_count = ?,
			skipped_count = ?, not_attempted_count = ?, completed_at_ms = ?
		WHERE id = ?`,
		result, reasonCode, applied, failed, skipped, notAttempted, completedAtMS, id,
	)
	if err != nil {
		return fmt.Errorf("complete lending batch: %w", err)
	}
	if affected, _ := update.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	batch, err := lendingBatchTx(ctx, tx, id)
	if err != nil {
		return err
	}
	details := map[string]any{
		"pool_id":       batch.PoolID,
		"provider":      batch.Provider,
		"source":        batch.Source,
		"action":        batch.Action,
		"reason":        batch.Reason,
		"result":        result,
		"reason_code":   reasonCode,
		"applied":       applied,
		"failed":        failed,
		"skipped":       skipped,
		"not_attempted": notAttempted,
	}
	if _, err := insertAuditEvent(ctx, tx, AuditEvent{
		OccurredAtMS: completedAtMS,
		Action:       "lending.batch",
		TargetType:   "lending_batch",
		TargetID:     id,
		Result:       result,
		Details:      details,
	}); err != nil {
		return fmt.Errorf("record lending batch audit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit lending batch completion: %w", err)
	}
	return nil
}

func (r *Repository) LendingBatch(ctx context.Context, id string) (LendingBatchRecord, error) {
	if r == nil || r.SQL() == nil {
		return LendingBatchRecord{}, errors.New("repository is not initialized")
	}
	return lendingBatchTx(ctx, r.SQL(), id)
}

// lendingBatchTx is shared by the transaction and the plain read so the column
// list and scanning stay in one place.
func lendingBatchTx(ctx context.Context, queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) (LendingBatchRecord, error) {
	var batch LendingBatchRecord
	var completed sql.NullInt64
	err := queryer.QueryRowContext(ctx, `SELECT `+lendingBatchColumns+` FROM quota_lending_write_batches WHERE id = ?`, id).Scan(
		&batch.ID, &batch.PoolID, &batch.Provider, &batch.PlanType, &batch.Source,
		&batch.Action, &batch.Reason, &batch.Result, &batch.ReasonCode, &batch.RevertOfBatchID,
		&batch.RequestedCount, &batch.AppliedCount, &batch.FailedCount, &batch.SkippedCount,
		&batch.NotAttemptedCount, &batch.CreatedAtMS, &completed, &batch.RevertExpiresAtMS,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LendingBatchRecord{}, ErrNotFound
		}
		return LendingBatchRecord{}, fmt.Errorf("read lending batch: %w", err)
	}
	if completed.Valid {
		value := completed.Int64
		batch.CompletedAtMS = &value
	}
	return batch, nil
}

func (r *Repository) LendingSnapshots(ctx context.Context, batchID string) ([]LendingSnapshotRecord, error) {
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.SQL().QueryContext(ctx, `
		SELECT batch_id, auth_index, name, display_name, old_priority, new_priority, write_state
		FROM quota_lending_write_snapshots WHERE batch_id = ? ORDER BY auth_index`, batchID)
	if err != nil {
		return nil, fmt.Errorf("read lending snapshots: %w", err)
	}
	defer rows.Close()
	result := []LendingSnapshotRecord{}
	for rows.Next() {
		var snapshot LendingSnapshotRecord
		var oldPriority sql.NullInt64
		if err := rows.Scan(&snapshot.BatchID, &snapshot.AuthIndex, &snapshot.Name,
			&snapshot.DisplayName, &oldPriority, &snapshot.NewPriority, &snapshot.WriteState); err != nil {
			return nil, fmt.Errorf("scan lending snapshot: %w", err)
		}
		if oldPriority.Valid {
			value := int(oldPriority.Int64)
			snapshot.OldPriority = &value
		}
		result = append(result, snapshot)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lending snapshots: %w", err)
	}
	return result, nil
}

func (r *Repository) SetLendingSnapshotWriteState(ctx context.Context, batchID, authIndex, state string) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	if _, err := r.SQL().ExecContext(ctx, `
		UPDATE quota_lending_write_snapshots SET write_state = ?
		WHERE batch_id = ? AND auth_index = ?`, state, batchID, authIndex); err != nil {
		return fmt.Errorf("set lending snapshot state: %w", err)
	}
	return nil
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func lendingNullableIntValue(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	parsed := int(value.Int64)
	return &parsed
}

// lendingAuditAction keeps the two card-level event names in one place.
func lendingAuditAction(action string) string {
	if action == "revert" {
		return "lending.priority_revert"
	}
	return "lending.priority_write"
}

func lendingAdjustmentDetails(adjustment LendingAdjustmentRecord, meta LendingAuditMeta) map[string]any {
	details := map[string]any{
		"batch_id":     adjustment.BatchID,
		"pool_id":      adjustment.PoolID,
		"provider":     adjustment.Provider,
		"source":       adjustment.Source,
		"action":       adjustment.Action,
		"display_name": adjustment.DisplayName,
		"old_priority": nullableInt(adjustment.OldPriority),
		"new_priority": adjustment.NewPriority,
		"reason":       adjustment.Reason,
		"error_code":   adjustment.ErrorCode,
	}
	if meta.ClientRequestID != "" {
		details["client_request_id"] = meta.ClientRequestID
	}
	return details
}

func (r *Repository) BeginLendingAdjustment(ctx context.Context, adjustment LendingAdjustmentRecord, meta LendingAuditMeta) (int64, error) {
	if r == nil || r.SQL() == nil {
		return 0, errors.New("repository is not initialized")
	}
	tx, err := r.SQL().BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin lending adjustment: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO quota_lending_adjustments (batch_id, occurred_at_ms, source, action,
			pool_id, provider, auth_index, name, display_name, old_priority, new_priority,
			reason, result, error_code)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'attempt', '')`,
		adjustment.BatchID, adjustment.OccurredAtMS, adjustment.Source, adjustment.Action,
		adjustment.PoolID, adjustment.Provider, adjustment.AuthIndex, adjustment.Name,
		adjustment.DisplayName, nullableInt(adjustment.OldPriority), adjustment.NewPriority,
		adjustment.Reason,
	)
	if err != nil {
		return 0, fmt.Errorf("insert lending adjustment: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read lending adjustment id: %w", err)
	}
	if _, err := insertAuditEvent(ctx, tx, AuditEvent{
		OccurredAtMS:  adjustment.OccurredAtMS,
		Action:        lendingAuditAction(adjustment.Action),
		TargetType:    "auth_file",
		TargetID:      adjustment.Name,
		Result:        "attempt",
		RequestID:     meta.RequestID,
		SourceSummary: meta.SourceSummary,
		Details:       lendingAdjustmentDetails(adjustment, meta),
	}); err != nil {
		return 0, fmt.Errorf("record lending attempt audit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit lending adjustment: %w", err)
	}
	return id, nil
}

// RecordLendingSettlement appends one already-settled row: a retry that found
// the target in place did not write, so there is no attempt row and no PATCH,
// but the record must still say the card is effective. It is written in the
// same transaction as its one success audit event.
func (r *Repository) RecordLendingSettlement(ctx context.Context, adjustment LendingAdjustmentRecord, meta LendingAuditMeta) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	tx, err := r.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin lending settlement: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO quota_lending_adjustments (batch_id, occurred_at_ms, completed_at_ms, source,
			action, pool_id, provider, auth_index, name, display_name, old_priority,
			new_priority, reason, result, error_code)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'success', '')`,
		adjustment.BatchID, adjustment.OccurredAtMS, adjustment.OccurredAtMS, adjustment.Source,
		adjustment.Action, adjustment.PoolID, adjustment.Provider, adjustment.AuthIndex,
		adjustment.Name, adjustment.DisplayName, nullableInt(adjustment.OldPriority),
		adjustment.NewPriority, adjustment.Reason,
	); err != nil {
		return fmt.Errorf("insert lending settlement: %w", err)
	}
	if _, err := insertAuditEvent(ctx, tx, AuditEvent{
		OccurredAtMS:  adjustment.OccurredAtMS,
		Action:        lendingAuditAction(adjustment.Action),
		TargetType:    "auth_file",
		TargetID:      adjustment.Name,
		Result:        "success",
		RequestID:     meta.RequestID,
		SourceSummary: meta.SourceSummary,
		Details:       lendingAdjustmentDetails(adjustment, meta),
	}); err != nil {
		return fmt.Errorf("record lending settlement audit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit lending settlement: %w", err)
	}
	return nil
}
func (r *Repository) CompleteLendingAdjustment(ctx context.Context, id int64, result, errorCode string, meta LendingAuditMeta, completedAtMS int64) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	tx, err := r.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin lending adjustment completion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	adjustment, err := lendingAdjustmentTx(ctx, tx, id)
	if err != nil {
		return err
	}
	adjustment.ErrorCode = errorCode
	update, err := tx.ExecContext(ctx, `
		UPDATE quota_lending_adjustments SET result = ?, error_code = ?, completed_at_ms = ?
		WHERE id = ?`, result, errorCode, completedAtMS, id)
	if err != nil {
		return fmt.Errorf("complete lending adjustment: %w", err)
	}
	if affected, _ := update.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	if _, err := insertAuditEvent(ctx, tx, AuditEvent{
		OccurredAtMS:  completedAtMS,
		Action:        lendingAuditAction(adjustment.Action),
		TargetType:    "auth_file",
		TargetID:      adjustment.Name,
		Result:        result,
		RequestID:     meta.RequestID,
		SourceSummary: meta.SourceSummary,
		Details:       lendingAdjustmentDetails(adjustment, meta),
	}); err != nil {
		return fmt.Errorf("record lending outcome audit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit lending adjustment completion: %w", err)
	}
	return nil
}

func lendingAdjustmentTx(ctx context.Context, queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64) (LendingAdjustmentRecord, error) {
	var adjustment LendingAdjustmentRecord
	var oldPriority sql.NullInt64
	err := queryer.QueryRowContext(ctx, `
		SELECT id, batch_id, occurred_at_ms, source, action, pool_id, provider, auth_index,
			name, display_name, old_priority, new_priority, reason
		FROM quota_lending_adjustments WHERE id = ?`, id).Scan(
		&adjustment.ID, &adjustment.BatchID, &adjustment.OccurredAtMS, &adjustment.Source,
		&adjustment.Action, &adjustment.PoolID, &adjustment.Provider, &adjustment.AuthIndex,
		&adjustment.Name, &adjustment.DisplayName, &oldPriority, &adjustment.NewPriority,
		&adjustment.Reason,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LendingAdjustmentRecord{}, ErrNotFound
		}
		return LendingAdjustmentRecord{}, fmt.Errorf("read lending adjustment: %w", err)
	}
	adjustment.OldPriority = lendingNullableIntValue(oldPriority)
	return adjustment, nil
}
func nullableInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func (r *Repository) LatestRevertableLendingBatch(ctx context.Context, poolID string, nowMS int64) (*LendingBatchRecord, error) {
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	batch, err := scanLendingBatch(r.SQL().QueryRowContext(ctx, `SELECT `+lendingBatchColumns+`
		FROM quota_lending_write_batches
		-- A batch is revertible whether an operator or the managed loop wrote it:
		-- the console offers the newest one, and the response says which source.
		WHERE pool_id = ? AND action = 'write'
			AND revert_expires_at_ms > ?
			-- A card that was written or may have been written is revertible even when
			-- the batch never completed: applied_count is only set by CompleteBatch, so
			-- an interrupted batch would otherwise lose its revert entry point. A
			-- needs_review batch may hold a pending snapshot for a card CPA already
			-- changed (the snapshot write itself failed), so its pending rows count as
			-- possibly written and the revert compares the live value.
			AND EXISTS (SELECT 1 FROM quota_lending_write_snapshots AS written
				WHERE written.batch_id = quota_lending_write_batches.id
					AND (written.write_state IN ('written', 'uncertain')
						OR (written.write_state = 'pending'
							AND quota_lending_write_batches.result = 'needs_review')))
			AND NOT EXISTS (
				SELECT 1 FROM quota_lending_write_batches AS reverted
				WHERE reverted.action = 'revert' AND reverted.revert_of_batch_id = quota_lending_write_batches.id
					AND reverted.result = 'success')
		ORDER BY created_at_ms DESC, id DESC LIMIT 1`, poolID, nowMS))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &batch, nil
}

func scanLendingBatch(row *sql.Row) (LendingBatchRecord, error) {
	var batch LendingBatchRecord
	var completed sql.NullInt64
	err := row.Scan(
		&batch.ID, &batch.PoolID, &batch.Provider, &batch.PlanType, &batch.Source,
		&batch.Action, &batch.Reason, &batch.Result, &batch.ReasonCode, &batch.RevertOfBatchID,
		&batch.RequestedCount, &batch.AppliedCount, &batch.FailedCount, &batch.SkippedCount,
		&batch.NotAttemptedCount, &batch.CreatedAtMS, &completed, &batch.RevertExpiresAtMS,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LendingBatchRecord{}, ErrNotFound
		}
		return LendingBatchRecord{}, fmt.Errorf("read lending batch: %w", err)
	}
	if completed.Valid {
		value := completed.Int64
		batch.CompletedAtMS = &value
	}
	return batch, nil
}

func (r *Repository) LendingAdjustments(ctx context.Context, query LendingAdjustmentQuery) (LendingAdjustmentPage, error) {
	if r == nil || r.SQL() == nil {
		return LendingAdjustmentPage{}, errors.New("repository is not initialized")
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	var conditions []string
	var args []any
	if query.Source != "" {
		conditions = append(conditions, "source = ?")
		args = append(args, query.Source)
	}
	if query.Provider != "" {
		conditions = append(conditions, "provider = ?")
		args = append(args, query.Provider)
	}
	if query.PoolID != "" {
		conditions = append(conditions, "pool_id = ?")
		args = append(args, query.PoolID)
	}
	if query.Cursor != "" {
		occurred, id, err := parseLendingCursor(query.Cursor)
		if err != nil {
			return LendingAdjustmentPage{}, err
		}
		conditions = append(conditions, "(occurred_at_ms < ? OR (occurred_at_ms = ? AND id < ?))")
		args = append(args, occurred, occurred, id)
	}
	statement := `SELECT id, batch_id, occurred_at_ms, completed_at_ms, source, action, pool_id,
		provider, auth_index, name, display_name, old_priority, new_priority, reason, result, error_code
		FROM quota_lending_adjustments`
	if len(conditions) > 0 {
		statement += " WHERE " + strings.Join(conditions, " AND ")
	}
	statement += " ORDER BY occurred_at_ms DESC, id DESC LIMIT ?"
	args = append(args, limit+1)
	rows, err := r.SQL().QueryContext(ctx, statement, args...)
	if err != nil {
		return LendingAdjustmentPage{}, fmt.Errorf("read lending adjustments: %w", err)
	}
	defer rows.Close()
	items := []LendingAdjustmentRecord{}
	for rows.Next() {
		var item LendingAdjustmentRecord
		var completed sql.NullInt64
		var oldPriority sql.NullInt64
		if err := rows.Scan(&item.ID, &item.BatchID, &item.OccurredAtMS, &completed,
			&item.Source, &item.Action, &item.PoolID, &item.Provider, &item.AuthIndex,
			&item.Name, &item.DisplayName, &oldPriority, &item.NewPriority, &item.Reason,
			&item.Result, &item.ErrorCode); err != nil {
			return LendingAdjustmentPage{}, fmt.Errorf("scan lending adjustment: %w", err)
		}
		if completed.Valid {
			value := completed.Int64
			item.CompletedAtMS = &value
		}
		item.OldPriority = lendingNullableIntValue(oldPriority)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return LendingAdjustmentPage{}, fmt.Errorf("iterate lending adjustments: %w", err)
	}
	page := LendingAdjustmentPage{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[len(page.Items)-1]
		page.NextCursor = strconv.FormatInt(last.OccurredAtMS, 10) + ":" + strconv.FormatInt(last.ID, 10)
	}
	return page, nil
}

func parseLendingCursor(cursor string) (int64, int64, error) {
	parts := strings.SplitN(strings.TrimSpace(cursor), ":", 2)
	if len(parts) != 2 {
		return 0, 0, ErrInvalidCursor
	}
	occurred, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, ErrInvalidCursor
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, 0, ErrInvalidCursor
	}
	return occurred, id, nil
}

func (r *Repository) UpsertLendingBaseline(ctx context.Context, baseline LendingBaselineRecord) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	_, err := r.SQL().ExecContext(ctx, `
		INSERT INTO quota_lending_priority_baseline (auth_index, name, provider, priority,
			source, batch_id, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(auth_index) DO UPDATE SET
			name = excluded.name,
			provider = excluded.provider,
			priority = excluded.priority,
			source = excluded.source,
			batch_id = excluded.batch_id,
			updated_at_ms = excluded.updated_at_ms`,
		baseline.AuthIndex, baseline.Name, baseline.Provider, baseline.Priority,
		baseline.Source, baseline.BatchID, baseline.UpdatedAtMS,
	)
	if err != nil {
		return fmt.Errorf("upsert lending baseline: %w", err)
	}
	return nil
}

func (r *Repository) LendingBaseline(ctx context.Context, authIndex string) (LendingBaselineRecord, bool, error) {
	if r == nil || r.SQL() == nil {
		return LendingBaselineRecord{}, false, errors.New("repository is not initialized")
	}
	var baseline LendingBaselineRecord
	err := r.SQL().QueryRowContext(ctx, `
		SELECT auth_index, name, provider, priority, source, batch_id, updated_at_ms
		FROM quota_lending_priority_baseline WHERE auth_index = ?`, authIndex).Scan(
		&baseline.AuthIndex, &baseline.Name, &baseline.Provider, &baseline.Priority,
		&baseline.Source, &baseline.BatchID, &baseline.UpdatedAtMS,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return LendingBaselineRecord{}, false, nil
	}
	if err != nil {
		return LendingBaselineRecord{}, false, fmt.Errorf("read lending baseline: %w", err)
	}
	return baseline, true, nil
}

func (r *Repository) LastLendingAdjustmentAt(ctx context.Context, poolID string) (*int64, error) {
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	var value sql.NullInt64
	err := r.SQL().QueryRowContext(ctx, `
		-- Any successful card write counts, manual or automatic, write or revert:
		-- the managed loop paces itself from the last time the pool actually moved.
		SELECT MAX(occurred_at_ms) FROM quota_lending_adjustments
		WHERE pool_id = ? AND result = 'success'`, poolID).Scan(&value)
	if err != nil {
		return nil, fmt.Errorf("read last lending adjustment: %w", err)
	}
	if !value.Valid {
		return nil, nil
	}
	return &value.Int64, nil
}

func (r *Repository) LendingAdjustmentCounts(ctx context.Context, authIndexes []string, sinceMS int64) (map[string]int, error) {
	result := make(map[string]int, len(authIndexes))
	if len(authIndexes) == 0 {
		return result, nil
	}
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	placeholders := make([]string, len(authIndexes))
	args := make([]any, 0, len(authIndexes)+1)
	args = append(args, sinceMS)
	for index, authIndex := range authIndexes {
		placeholders[index] = "?"
		args = append(args, authIndex)
	}
	rows, err := r.SQL().QueryContext(ctx, `
		SELECT auth_index, COUNT(1) FROM quota_lending_adjustments
		WHERE occurred_at_ms >= ? AND action = 'write' AND result = 'success'
			-- The daily per-card limit only counts automatic writes; an operator's
			-- manual write must not spend the managed loop's budget.
			AND source = 'auto'
			AND auth_index IN (`+strings.Join(placeholders, ",")+`)
		GROUP BY auth_index`, args...)
	if err != nil {
		return nil, fmt.Errorf("count lending adjustments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var authIndex string
		var count int
		if err := rows.Scan(&authIndex, &count); err != nil {
			return nil, fmt.Errorf("scan lending adjustment count: %w", err)
		}
		result[authIndex] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lending adjustment counts: %w", err)
	}
	return result, nil
}

// RunningLendingBatches lists batches a previous process never finished. The
// engine closes them on startup so their cards can still be reverted.
func (r *Repository) RunningLendingBatches(ctx context.Context) ([]LendingBatchRecord, error) {
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.SQL().QueryContext(ctx, `SELECT `+lendingBatchColumns+`
		FROM quota_lending_write_batches WHERE result = 'running'
		ORDER BY created_at_ms, id`)
	if err != nil {
		return nil, fmt.Errorf("read running lending batches: %w", err)
	}
	defer rows.Close()
	batches := []LendingBatchRecord{}
	for rows.Next() {
		var batch LendingBatchRecord
		var completed sql.NullInt64
		if err := rows.Scan(
			&batch.ID, &batch.PoolID, &batch.Provider, &batch.PlanType, &batch.Source,
			&batch.Action, &batch.Reason, &batch.Result, &batch.ReasonCode, &batch.RevertOfBatchID,
			&batch.RequestedCount, &batch.AppliedCount, &batch.FailedCount, &batch.SkippedCount,
			&batch.NotAttemptedCount, &batch.CreatedAtMS, &completed, &batch.RevertExpiresAtMS,
		); err != nil {
			return nil, fmt.Errorf("scan running lending batch: %w", err)
		}
		if completed.Valid {
			value := completed.Int64
			batch.CompletedAtMS = &value
		}
		batches = append(batches, batch)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate running lending batches: %w", err)
	}
	return batches, nil
}

// InterruptLendingAdjustments closes attempt rows left by an interrupted batch.
func (r *Repository) InterruptLendingAdjustments(ctx context.Context, batchID string, completedAtMS int64, errorCode string) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	if _, err := r.SQL().ExecContext(ctx, `
		UPDATE quota_lending_adjustments SET result = 'failure', error_code = ?, completed_at_ms = ?
		WHERE batch_id = ? AND result = 'attempt'`, errorCode, completedAtMS, batchID); err != nil {
		return fmt.Errorf("interrupt lending adjustments: %w", err)
	}
	return nil
}
