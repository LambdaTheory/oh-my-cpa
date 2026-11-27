package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
)

// Managed lending persists the decisions the loop cannot re-derive from a quota
// reading: the operator's join, the reason a provider stopped, and the pending
// second-reading confirmation. The write engine owns quota_lending_priority_baseline;
// reads and writes here go through the same rows so there is one definition of
// "what OMC last set".

const managedProviderColumns = `provider, state, reason_code, reason, reason_values_json,
	since_ms, last_adjustment_json, next_earliest_ms, daily_limit_reached, rebaseline, updated_at_ms`

func (r *Repository) ListManagedProviders(ctx context.Context) ([]managed.ProviderState, error) {
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.SQL().QueryContext(ctx, `SELECT `+managedProviderColumns+` FROM quota_lending_managed_providers ORDER BY provider`)
	if err != nil {
		return nil, fmt.Errorf("list managed lending providers: %w", err)
	}
	defer rows.Close()
	states := make([]managed.ProviderState, 0)
	for rows.Next() {
		state, err := scanManagedProvider(rows)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list managed lending providers: %w", err)
	}
	return states, nil
}

func (r *Repository) GetManagedProvider(ctx context.Context, provider string) (managed.ProviderState, bool, error) {
	if r == nil || r.SQL() == nil {
		return managed.ProviderState{}, false, errors.New("repository is not initialized")
	}
	row := r.SQL().QueryRowContext(ctx, `SELECT `+managedProviderColumns+` FROM quota_lending_managed_providers WHERE provider = ?`, provider)
	state, err := scanManagedProvider(row)
	if errors.Is(err, sql.ErrNoRows) {
		return managed.ProviderState{}, false, nil
	}
	if err != nil {
		return managed.ProviderState{}, false, err
	}
	return state, true, nil
}

type managedScanner interface {
	Scan(dest ...any) error
}

func scanManagedProvider(scanner managedScanner) (managed.ProviderState, error) {
	var state managed.ProviderState
	var reasonValuesJSON, adjustmentJSON string
	var nextEarliest sql.NullInt64
	var dailyLimit, rebaseline int
	if err := scanner.Scan(
		&state.Provider, &state.State, &state.ReasonCode, &state.Reason, &reasonValuesJSON,
		&state.SinceMS, &adjustmentJSON, &nextEarliest, &dailyLimit, &rebaseline, &state.UpdatedAtMS,
	); err != nil {
		return managed.ProviderState{}, err
	}
	if reasonValuesJSON != "" && reasonValuesJSON != "{}" {
		if err := json.Unmarshal([]byte(reasonValuesJSON), &state.ReasonValues); err != nil {
			return managed.ProviderState{}, fmt.Errorf("decode managed lending reason values: %w", err)
		}
	}
	if adjustmentJSON != "" {
		var adjustment managed.Adjustment
		if err := json.Unmarshal([]byte(adjustmentJSON), &adjustment); err != nil {
			return managed.ProviderState{}, fmt.Errorf("decode managed lending adjustment: %w", err)
		}
		state.LastAdjustment = &adjustment
	}
	if nextEarliest.Valid {
		value := nextEarliest.Int64
		state.NextEarliestMS = &value
	}
	state.DailyLimitReached = dailyLimit != 0
	state.Rebaseline = rebaseline != 0
	return state, nil
}

func (r *Repository) SaveManagedProvider(ctx context.Context, state managed.ProviderState) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	reasonValuesJSON, err := json.Marshal(state.ReasonValues)
	if err != nil {
		return fmt.Errorf("encode managed lending reason values: %w", err)
	}
	adjustmentJSON := ""
	if state.LastAdjustment != nil {
		encoded, err := json.Marshal(state.LastAdjustment)
		if err != nil {
			return fmt.Errorf("encode managed lending adjustment: %w", err)
		}
		adjustmentJSON = string(encoded)
	}
	_, err = r.SQL().ExecContext(ctx, `
		INSERT INTO quota_lending_managed_providers (`+managedProviderColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider) DO UPDATE SET
			state = excluded.state,
			reason_code = excluded.reason_code,
			reason = excluded.reason,
			reason_values_json = excluded.reason_values_json,
			since_ms = excluded.since_ms,
			last_adjustment_json = excluded.last_adjustment_json,
			next_earliest_ms = excluded.next_earliest_ms,
			daily_limit_reached = excluded.daily_limit_reached,
			rebaseline = excluded.rebaseline,
			updated_at_ms = excluded.updated_at_ms`,
		state.Provider, state.State, state.ReasonCode, state.Reason, string(reasonValuesJSON),
		state.SinceMS, adjustmentJSON, nullableInt64(state.NextEarliestMS), boolToInt(state.DailyLimitReached),
		boolToInt(state.Rebaseline), state.UpdatedAtMS)
	if err != nil {
		return fmt.Errorf("save managed lending provider: %w", err)
	}
	return nil
}

// RemoveManagedProvider forgets the join, its per-pool history and any pending
// confirmation in one transaction. The write engine's baseline rows stay: they
// record what was written, not who is managing it now.
func (r *Repository) RemoveManagedProvider(ctx context.Context, provider string) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	tx, err := r.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin managed lending exit: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, statement := range []string{
		`DELETE FROM quota_lending_managed_proposals WHERE provider = ?`,
		`DELETE FROM quota_lending_managed_pools WHERE provider = ?`,
		`DELETE FROM quota_lending_managed_providers WHERE provider = ?`,
	} {
		if _, err := tx.ExecContext(ctx, statement, provider); err != nil {
			return fmt.Errorf("remove managed lending provider: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit managed lending exit: %w", err)
	}
	return nil
}

func (r *Repository) GetManagedPool(ctx context.Context, poolID string) (managed.PoolState, bool, error) {
	if r == nil || r.SQL() == nil {
		return managed.PoolState{}, false, errors.New("repository is not initialized")
	}
	var state managed.PoolState
	var lastAdjusted sql.NullInt64
	err := r.SQL().QueryRowContext(ctx, `
		SELECT pool_id, provider, last_adjustment_at_ms, last_batch_id
		FROM quota_lending_managed_pools WHERE pool_id = ?`, poolID).
		Scan(&state.PoolID, &state.Provider, &lastAdjusted, &state.LastBatchID)
	if errors.Is(err, sql.ErrNoRows) {
		return managed.PoolState{}, false, nil
	}
	if err != nil {
		return managed.PoolState{}, false, fmt.Errorf("read managed lending pool: %w", err)
	}
	if lastAdjusted.Valid {
		value := lastAdjusted.Int64
		state.LastAdjustmentAtMS = &value
	}
	return state, true, nil
}

func (r *Repository) SaveManagedPool(ctx context.Context, state managed.PoolState) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	_, err := r.SQL().ExecContext(ctx, `
		INSERT INTO quota_lending_managed_pools (pool_id, provider, last_adjustment_at_ms, last_batch_id, updated_at_ms)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(pool_id) DO UPDATE SET
			provider = excluded.provider,
			last_adjustment_at_ms = excluded.last_adjustment_at_ms,
			last_batch_id = excluded.last_batch_id,
			updated_at_ms = excluded.updated_at_ms`,
		state.PoolID, state.Provider, nullableInt64(state.LastAdjustmentAtMS), state.LastBatchID, state.UpdatedAtMS)
	if err != nil {
		return fmt.Errorf("save managed lending pool: %w", err)
	}
	return nil
}

func (r *Repository) GetManagedProposal(ctx context.Context, poolID string) (managed.Proposal, bool, error) {
	if r == nil || r.SQL() == nil {
		return managed.Proposal{}, false, errors.New("repository is not initialized")
	}
	var proposal managed.Proposal
	var cardsJSON string
	err := r.SQL().QueryRowContext(ctx, `
		SELECT pool_id, provider, cards_json, confirmed, created_at_ms, updated_at_ms
		FROM quota_lending_managed_proposals WHERE pool_id = ?`, poolID).
		Scan(&proposal.PoolID, &proposal.Provider, &cardsJSON, &proposal.Confirmed, &proposal.CreatedAtMS, &proposal.UpdatedAtMS)
	if errors.Is(err, sql.ErrNoRows) {
		return managed.Proposal{}, false, nil
	}
	if err != nil {
		return managed.Proposal{}, false, fmt.Errorf("read managed lending proposal: %w", err)
	}
	if err := json.Unmarshal([]byte(cardsJSON), &proposal.Cards); err != nil {
		return managed.Proposal{}, false, fmt.Errorf("decode managed lending proposal: %w", err)
	}
	return proposal, true, nil
}

func (r *Repository) SaveManagedProposal(ctx context.Context, proposal managed.Proposal) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	cardsJSON, err := json.Marshal(proposal.Cards)
	if err != nil {
		return fmt.Errorf("encode managed lending proposal: %w", err)
	}
	_, err = r.SQL().ExecContext(ctx, `
		INSERT INTO quota_lending_managed_proposals (pool_id, provider, cards_json, confirmed, created_at_ms, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(pool_id) DO UPDATE SET
			provider = excluded.provider,
			cards_json = excluded.cards_json,
			confirmed = excluded.confirmed,
			updated_at_ms = excluded.updated_at_ms`,
		proposal.PoolID, proposal.Provider, string(cardsJSON), boolToInt(proposal.Confirmed), proposal.CreatedAtMS, proposal.UpdatedAtMS)
	if err != nil {
		return fmt.Errorf("save managed lending proposal: %w", err)
	}
	return nil
}

func (r *Repository) DeleteManagedProposal(ctx context.Context, poolID string) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	if _, err := r.SQL().ExecContext(ctx, `DELETE FROM quota_lending_managed_proposals WHERE pool_id = ?`, poolID); err != nil {
		return fmt.Errorf("delete managed lending proposal: %w", err)
	}
	return nil
}

func (r *Repository) DeleteManagedProposals(ctx context.Context, provider string) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	if _, err := r.SQL().ExecContext(ctx, `DELETE FROM quota_lending_managed_proposals WHERE provider = ?`, provider); err != nil {
		return fmt.Errorf("delete managed lending proposals: %w", err)
	}
	return nil
}

func (r *Repository) GetManagedSettings(ctx context.Context) (managed.Settings, error) {
	if r == nil || r.SQL() == nil {
		return managed.Settings{}, errors.New("repository is not initialized")
	}
	var settings managed.Settings
	var enabled int
	err := r.SQL().QueryRowContext(ctx, `
		SELECT web_enabled, notification_level, updated_at_ms FROM quota_lending_settings WHERE id = 1`).
		Scan(&enabled, &settings.NotificationLevel, &settings.UpdatedAtMS)
	if errors.Is(err, sql.ErrNoRows) {
		return managed.Settings{NotificationLevel: string(lending.NotifyLevelAll)}, nil
	}
	if err != nil {
		return managed.Settings{}, fmt.Errorf("read managed lending settings: %w", err)
	}
	settings.WebEnabled = enabled != 0
	if settings.NotificationLevel == "" {
		settings.NotificationLevel = string(lending.NotifyLevelAll)
	}
	return settings, nil
}

func (r *Repository) SaveManagedSettings(ctx context.Context, settings managed.Settings) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	level := settings.NotificationLevel
	if level == "" {
		level = string(lending.NotifyLevelAll)
	}
	_, err := r.SQL().ExecContext(ctx, `
		INSERT INTO quota_lending_settings (id, web_enabled, notification_level, updated_at_ms)
		VALUES (1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			web_enabled = excluded.web_enabled,
			notification_level = excluded.notification_level,
			updated_at_ms = excluded.updated_at_ms`,
		boolToInt(settings.WebEnabled), level, settings.UpdatedAtMS)
	if err != nil {
		return fmt.Errorf("save managed lending settings: %w", err)
	}
	return nil
}

func (r *Repository) ListPriorityBaselines(ctx context.Context, authIndexes []string) (map[string]managed.Baseline, error) {
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	indexes := uniqueStrings(authIndexes)
	out := make(map[string]managed.Baseline, len(indexes))
	if len(indexes) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(indexes)), ",")
	args := make([]any, 0, len(indexes))
	for _, index := range indexes {
		args = append(args, index)
	}
	rows, err := r.SQL().QueryContext(ctx, `
		SELECT auth_index, name, provider, priority, source, batch_id, updated_at_ms
		FROM quota_lending_priority_baseline WHERE auth_index IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("list lending priority baselines: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var baseline managed.Baseline
		if err := rows.Scan(&baseline.AuthIndex, &baseline.Name, &baseline.Provider, &baseline.Priority, &baseline.Source, &baseline.BatchID, &baseline.UpdatedAtMS); err != nil {
			return nil, fmt.Errorf("scan lending priority baseline: %w", err)
		}
		out[baseline.AuthIndex] = baseline
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list lending priority baselines: %w", err)
	}
	return out, nil
}

func (r *Repository) UpsertPriorityBaseline(ctx context.Context, baseline managed.Baseline) error {
	if r == nil || r.SQL() == nil {
		return errors.New("repository is not initialized")
	}
	_, err := r.SQL().ExecContext(ctx, `
		INSERT INTO quota_lending_priority_baseline (auth_index, name, provider, priority, source, batch_id, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(auth_index) DO UPDATE SET
			name = excluded.name,
			provider = excluded.provider,
			priority = excluded.priority,
			source = excluded.source,
			batch_id = excluded.batch_id,
			updated_at_ms = excluded.updated_at_ms`,
		baseline.AuthIndex, baseline.Name, baseline.Provider, baseline.Priority, baseline.Source, baseline.BatchID, baseline.UpdatedAtMS)
	if err != nil {
		return fmt.Errorf("save lending priority baseline: %w", err)
	}
	return nil
}

func (r *Repository) CardDailyCounts(ctx context.Context, authIndexes []string, day string) (map[string]int, error) {
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	indexes := uniqueStrings(authIndexes)
	out := make(map[string]int, len(indexes))
	if len(indexes) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(indexes)), ",")
	args := make([]any, 0, len(indexes)+1)
	for _, index := range indexes {
		args = append(args, index)
	}
	args = append(args, day)
	rows, err := r.SQL().QueryContext(ctx, `
		SELECT auth_index, count FROM quota_lending_daily_counts
		WHERE auth_index IN (`+placeholders+`) AND day = ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("read managed lending daily counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var authIndex string
		var count int
		if err := rows.Scan(&authIndex, &count); err != nil {
			return nil, fmt.Errorf("scan managed lending daily count: %w", err)
		}
		out[authIndex] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read managed lending daily counts: %w", err)
	}
	return out, nil
}

func (r *Repository) IncrementCardDailyCount(ctx context.Context, authIndex, day string, nowMS int64) (int, error) {
	if r == nil || r.SQL() == nil {
		return 0, errors.New("repository is not initialized")
	}
	var count int
	err := r.SQL().QueryRowContext(ctx, `
		INSERT INTO quota_lending_daily_counts (auth_index, day, count, updated_at_ms)
		VALUES (?, ?, 1, ?)
		ON CONFLICT(auth_index, day) DO UPDATE SET
			count = count + 1,
			updated_at_ms = excluded.updated_at_ms
		RETURNING count`, authIndex, day, nowMS).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("increment managed lending daily count: %w", err)
	}
	return count, nil
}

func nullableInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
