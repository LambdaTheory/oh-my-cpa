package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"
)

// LifecycleKind says how long a table's rows live.
type LifecycleKind string

const (
	// LifecyclePermanent rows are never deleted by age. They are history other
	// rows are explained by, or they grow with configuration rather than traffic.
	LifecyclePermanent LifecycleKind = "permanent"
	// LifecycleRolling rows are deleted by RunLifecycle once they pass their
	// policy's horizon.
	LifecycleRolling LifecycleKind = "rolling"
	// LifecycleOwnerBounded rows are kept bounded by the code that writes them, in
	// the same transaction as the write, because their bound is a count or an
	// invariant of that write rather than an age.
	LifecycleOwnerBounded LifecycleKind = "owner_bounded"
	// LifecycleReplaced rows are current state: rewritten in place or replaced
	// whole, so the table does not grow with time.
	LifecycleReplaced LifecycleKind = "replaced"
)

// Rolling policy names. A policy is the retention setting a rule follows; several
// tables can follow one policy and are then deleted to the same horizon.
const (
	// LifecycleUsageInbox rolls captured payloads once they have been decoded.
	LifecycleUsageInbox = "usage_inbox"
	// LifecycleQuotaObservations rolls passive quota observations at their own
	// fixed horizon, which is longer than request-record retention.
	LifecycleQuotaObservations = "quota_observations"
	// LifecycleLendingSnapshots rolls lending batches and their snapshots after
	// the snapshot retention. A batch is deleted only when both its creation and
	// its revert expiry are past that horizon, so a revertible batch survives.
	LifecycleLendingSnapshots = "lending_snapshots"
)

// LifecycleRule deletes one kind of row from a rolling table.
type LifecycleRule struct {
	// Policy names the horizon the rule deletes to.
	Policy string
	// Expired is a SQL predicate over the table with one `?` for the horizon in
	// epoch milliseconds. A row is deleted when it holds.
	Expired string
	// IsGatedByUsageFacts keeps a request record until the usage facts have
	// absorbed it. The facts are the only thing left once the record is gone, so
	// deleting first would lose its usage for good.
	IsGatedByUsageFacts bool
}

// TableLifecycle is one table's declared lifetime.
type TableLifecycle struct {
	Kind LifecycleKind
	// Reason records why, for whoever adds the next table or questions this one.
	Reason string
	// Rules are the deletions RunLifecycle performs; only a rolling table has any.
	Rules []LifecycleRule
}

// TABLE_LIFECYCLES declares how long the rows of every table live.
//
// Tables are opt-in the same way QUERY_READABLE_TABLES is: a table a migration
// adds has no lifetime until it is declared here, and
// TestEveryTableDeclaresItsLifecycle fails until that decision is made. A feature
// whose rows should roll declares a rule and is deleted by the same batched,
// horizon-publishing engine as everything else; it does not write its own loop.
var TABLE_LIFECYCLES = map[string]TableLifecycle{
	"reset_announcements":        {Kind: LifecyclePermanent, Reason: "operator-registered external evidence remains queryable after expiration"},
	"model_groups":               {Kind: LifecyclePermanent, Reason: "operator-owned model groups, created and removed only by the operator"},
	"model_group_members":        {Kind: LifecyclePermanent, Reason: "a group's ordered members, deleted with the group in the same statement"},
	"channel_model_prices":       {Kind: LifecycleReplaced, Reason: "operator prices keyed by the usage channel and upstream model; history lives in model_price_versions"},
	"credential_warmup_policies": {Kind: LifecyclePermanent, Reason: "operator-approved scheduling policies, bound to instance and exact credential identity"},
	"credential_warmup_state":    {Kind: LifecycleOwnerBounded, Reason: "one scheduling record per credential; preserved for restart deduplication"},
	"credential_warmup_runs":     {Kind: LifecycleOwnerBounded, Reason: "newest 100 request receipts per credential, trimmed on write"},
	"usage_events": {Kind: LifecycleRolling, Reason: "request records; their usage survives in the facts",
		Rules: []LifecycleRule{{Policy: LifecycleUsageDetail, Expired: `timestamp_ms < ?`, IsGatedByUsageFacts: true}}},
	"error_events": {Kind: LifecycleRolling, Reason: "error detail shown beside request records",
		Rules: []LifecycleRule{{Policy: LifecycleUsageDetail, Expired: `timestamp_ms < ?`}}},
	"ingest_gaps": {Kind: LifecycleRolling, Reason: "coverage notes about request records of the same age",
		Rules: []LifecycleRule{{Policy: LifecycleUsageDetail, Expired: `ended_at_ms < ?`}}},
	"usage_inboxes": {Kind: LifecycleRolling, Reason: "captured payloads, only needed to decode or replay a record",
		Rules: []LifecycleRule{
			{Policy: LifecycleUsageInbox, Expired: `status = '` + InboxProcessed + `' AND processed_at < ?`},
			// A payload that could not be decoded is evidence of a decoder gap, so
			// it is kept as long as the records around it rather than a few days.
			{Policy: LifecycleUsageDetail, Expired: `status = '` + InboxDiscarded + `' AND popped_at < ?`},
		}},

	"quota_lending_managed_providers": {Kind: LifecyclePermanent, Reason: "the operator's hosting decision and the state each provider stopped in; removed only by exit"},
	"quota_lending_managed_pools":     {Kind: LifecycleReplaced, Reason: "one row per pool, rewritten by the last automatic adjustment"},
	"quota_lending_managed_proposals": {Kind: LifecycleOwnerBounded, Reason: "one pending confirmation per pool, deleted when it is written, paused or exited"},
	"quota_lending_daily_counts":      {Kind: LifecyclePermanent, Reason: "one row per card per calendar day, the evidence behind the per-card cap"},
	"quota_lending_settings":          {Kind: LifecycleReplaced, Reason: "the single settings row, rewritten in place"},

	// Subscription advice. Every row is operator-owned and rewritten in place,
	// except the two daily records, which exist because they cannot be rebuilt:
	// a verdict has to hold for several days before it replaces the last one, and
	// the exhausted-quota failure count outlives the request details behind it.
	"advice_subscriptions":      {Kind: LifecyclePermanent, Reason: "operator-entered purchase price and granted quota; removed only by the operator"},
	"advice_card_subscriptions": {Kind: LifecycleReplaced, Reason: "the operator's subscription link for one card, rewritten when it changes"},
	"advice_catalog":            {Kind: LifecycleReplaced, Reason: "one row per type with the official default and the operator's corrections, rewritten in place"},
	"advice_settings":           {Kind: LifecycleReplaced, Reason: "the single settings row, rewritten in place"},
	"advice_daily_results":      {Kind: LifecyclePermanent, Reason: "one verdict per class per day; the stability rule reads the recent ones"},
	"advice_daily_failures":     {Kind: LifecyclePermanent, Reason: "exhausted-quota failures per card per day; the request details behind them expire"},
	"quota_observations": {Kind: LifecycleRolling, Reason: "passive quota windows, read as history beside request records",
		Rules: []LifecycleRule{{Policy: LifecycleQuotaObservations, Expired: `observed_at_ms < ?`}}},
	"usage_facts_15m":         {Kind: LifecyclePermanent, Reason: "the dashboard's history; about one row per active dimension tuple per quarter hour"},
	"usage_facts_daily":       {Kind: LifecyclePermanent, Reason: "the dashboard's history at the daily grain"},
	"usage_facts_local_daily": {Kind: LifecyclePermanent, Reason: "derived local-day grain; rebuilt from usage_facts_15m when the time zone changes"},
	"audit_events":            {Kind: LifecyclePermanent, Reason: "the audit trail grows with operator actions, not traffic"},
	// The platform outbox is one row per audit_events row, so its growth is the same
	// rate and already bounded by the trail beside it. Sent rows are kept because the
	// last successful delivery time is what answers "is the platform receiving these".
	"audit_push_events": {Kind: LifecyclePermanent, Reason: "one platform copy per audit record, with its delivery state"},
	"repo_key_bindings": {Kind: LifecyclePermanent, Reason: "which repository owns a key, kept after the key stops so its usage stays attributable"},
	"repo_key_callers":  {Kind: LifecycleReplaced, Reason: "one registration per agent and device, rewritten in place when the public key changes"},
	"repo_key_recipients": {Kind: LifecyclePermanent,
		Reason: "which callers were accepted for a repository; this is the approval history a later auto-approval refers to"},
	"repo_key_applications":         {Kind: LifecyclePermanent, Reason: "the approval record of every request for a key, which outlives the key itself"},
	"repo_key_stops":                {Kind: LifecyclePermanent, Reason: "every stop of a key with its category, reason and operator, kept across re-enables"},
	"repo_key_deliveries":           {Kind: LifecyclePermanent, Reason: "who received a key and when; the only record of delivery"},
	"account_automation_accounts":   {Kind: LifecyclePermanent, Reason: "the adopted roster and its plan, removed only by the operator"},
	"account_automation_batches":    {Kind: LifecyclePermanent, Reason: "one-time adoption snapshots, kept as audit history"},
	"ollama_accounts":               {Kind: LifecyclePermanent, Reason: "operator-owned Ollama accounts and their newest safe reading, removed only by the operator"},
	"model_price_versions":          {Kind: LifecyclePermanent, Reason: "every stored request cost references the version it was locked against"},
	"pricing_channel_versions":      {Kind: LifecyclePermanent, Reason: "every stored request cost references the multiplier it was locked against"},
	"schema_migrations":             {Kind: LifecyclePermanent, Reason: "the record of applied migrations"},
	"client_key_aliases":            {Kind: LifecyclePermanent, Reason: "requests keep their client key fingerprint, so its name must stay resolvable"},
	"connections":                   {Kind: LifecyclePermanent, Reason: "operator-owned identity"},
	"cpa_bindings":                  {Kind: LifecyclePermanent, Reason: "operator-owned identity; upstream removal marks a binding missing"},
	"cpa_instances":                 {Kind: LifecyclePermanent, Reason: "configured gateways"},
	"discovered_resources":          {Kind: LifecyclePermanent, Reason: "one row per upstream resource ever seen"},
	"resource_overrides":            {Kind: LifecyclePermanent, Reason: "operator-owned naming"},
	"custom_icons":                  {Kind: LifecyclePermanent, Reason: "operator uploads, removed only by the operator"},
	"fonts":                         {Kind: LifecyclePermanent, Reason: "the operator's font library, removed only by the operator"},
	"font_faces":                    {Kind: LifecyclePermanent, Reason: "the files of a library family, deleted with it"},
	"model_prices":                  {Kind: LifecyclePermanent, Reason: "the price book"},
	"pricing_channels":              {Kind: LifecyclePermanent, Reason: "the channel multipliers"},
	"pricing_model_links":           {Kind: LifecyclePermanent, Reason: "operator-owned price links"},
	"pricing_match_reviews":         {Kind: LifecyclePermanent, Reason: "operator answers, one per priced model"},
	"quota_snapshots":               {Kind: LifecycleOwnerBounded, Reason: "trimmed to the newest observations per credential on every write"},
	"cpa_config_backups":            {Kind: LifecycleOwnerBounded, Reason: "trimmed to the operator's retention in the transaction that stores a copy"},
	"agent_documents":               {Kind: LifecycleOwnerBounded, Reason: "sessions are capped by turns; terminal operations expire lazily on agent requests"},
	"cpa_config_backup_settings":    {Kind: LifecycleReplaced, Reason: "one settings row"},
	"data_lifecycle_state":          {Kind: LifecycleReplaced, Reason: "one row per rolling policy"},
	"usage_retention_settings":      {Kind: LifecycleReplaced, Reason: "one settings row"},
	"pricing_catalog_state":         {Kind: LifecycleReplaced, Reason: "current catalog state"},
	"pricing_model_catalog":         {Kind: LifecycleReplaced, Reason: "replaced whole on reconciliation"},
	"pricing_sync_state":            {Kind: LifecycleReplaced, Reason: "current sync state"},
	"pricing_upstream_catalog":      {Kind: LifecycleReplaced, Reason: "replaced whole on every successful sync"},
	"release_check_state":           {Kind: LifecycleReplaced, Reason: "current release-check state"},
	"release_index":                 {Kind: LifecycleReplaced, Reason: "replaced per product on every check"},
	"ui_preferences":                {Kind: LifecycleReplaced, Reason: "one row per preference key"},
	"account_automation_settings":   {Kind: LifecycleReplaced, Reason: "one web switch row"},
	"feishu_settings":               {Kind: LifecycleReplaced, Reason: "one non-secret settings row"},
	"feishu_secrets":                {Kind: LifecycleReplaced, Reason: "one encrypted app secret row"},
	"feishu_state":                  {Kind: LifecycleReplaced, Reason: "one module-memory row"},
	"feishu_channel_tracks":         {Kind: LifecycleReplaced, Reason: "one monitor_down track per provider, upserted in place"},
	"feishu_account_signals":        {Kind: LifecycleReplaced, Reason: "one enum-only collection outcome per credential, upserted in place"},
	"reauth_jobs":                   {Kind: LifecyclePermanent, Reason: "credential recovery receipts and invalid-cycle deduplication"},
	"quota_refresh_attempts":        {Kind: LifecycleReplaced, Reason: "latest bounded refresh result per credential, upserted in place"},
	"feishu_pending_items":          {Kind: LifecycleOwnerBounded, Reason: "one row per ongoing or recently resolved problem, reconciled in place by the module"},
	"feishu_notifications":          {Kind: LifecycleOwnerBounded, Reason: "the delivery outbox, trimmed by the module's own prune after it is sent or expires"},
	"usage_aggregation_checkpoints": {Kind: LifecycleReplaced, Reason: "one watermark row"},
	"quota_lending_write_batches": {Kind: LifecycleRolling, Reason: "a batch is only useful while its revert window is open; the adjustment rows keep the record",
		Rules: []LifecycleRule{{Policy: LifecycleLendingSnapshots, Expired: "MAX(created_at_ms, revert_expires_at_ms) <= ?"}}},
	"quota_lending_write_snapshots": {Kind: LifecycleRolling, Reason: "captured values of one batch, needed only while that batch is revertible",
		Rules: []LifecycleRule{{Policy: LifecycleLendingSnapshots, Expired: "batch_id NOT IN (SELECT id FROM quota_lending_write_batches) OR batch_id IN (SELECT id FROM quota_lending_write_batches WHERE MAX(created_at_ms, revert_expires_at_ms) <= ?)"}}},
	"quota_lending_adjustments":       {Kind: LifecyclePermanent, Reason: "the value-level write record the console and the audit trail read"},
	"quota_lending_priority_baseline": {Kind: LifecycleReplaced, Reason: "the newest written priority per credential, upserted in place"},
}

// lifecycleBatchRows bounds one delete transaction. The pool has a single
// connection, so a delete holds every other statement back for as long as it
// runs; a few thousand rows keeps that to milliseconds, and the engine returns
// the connection between batches.
const lifecycleBatchRows = 2000

// LifecycleReport is what one RunLifecycle pass did.
type LifecycleReport struct {
	// Deleted counts rows removed per table.
	Deleted map[string]int64
	// IsComplete is false when the pass stopped at its batch budget with expired
	// rows still present; the next pass continues where it stopped.
	IsComplete bool
}

// Total sums the rows the pass removed.
func (report LifecycleReport) Total() int64 {
	var total int64
	for _, deleted := range report.Deleted {
		total += deleted
	}
	return total
}

// RunLifecycle deletes the rows every rolling policy has let expire.
//
// cutoffs maps a policy to the instant before which its rows should go; a policy
// that is absent or not positive keeps everything. maxBatches bounds the full
// delete batches of the pass so
// a long-overdue deletion (a retention that was just shortened) is spread over
// several passes instead of holding the database for one long transaction.
//
// Deletion is two-phase per policy. A pass deletes below the horizon an earlier
// pass published, then publishes this pass's cutoff as the new horizon. A read
// that planned itself against the old horizon moments ago therefore still finds
// every row it expected: nothing above that horizon is deleted until the next
// pass, by which time the read is long finished.
func (r *Repository) RunLifecycle(ctx context.Context, cutoffs map[string]int64, maxBatches int) (LifecycleReport, error) {
	report := LifecycleReport{Deleted: map[string]int64{}, IsComplete: true}
	if r == nil || r.SQL() == nil {
		return report, errors.New("repository is not initialized")
	}
	if maxBatches <= 0 {
		maxBatches = 1
	}
	tables := make([]string, 0, len(TABLE_LIFECYCLES))
	for table, lifecycle := range TABLE_LIFECYCLES {
		if lifecycle.Kind == LifecycleRolling {
			tables = append(tables, table)
		}
	}
	// A fixed order keeps a pass deterministic, which is what lets its tests say
	// exactly what one batch removes.
	sort.Strings(tables)

	batches := 0
	deletedByPolicy := map[string]int64{}
	for _, table := range tables {
		for _, rule := range TABLE_LIFECYCLES[table].Rules {
			cutoffMS := cutoffs[rule.Policy]
			if cutoffMS <= 0 {
				continue
			}
			horizonMS, err := r.LifecycleHorizonMS(ctx, rule.Policy)
			if err != nil {
				return report, err
			}
			if horizonMS <= 0 {
				continue
			}
			// A published horizon cannot move back, but a newly lengthened policy
			// must protect rows that have not yet been deleted below it.
			horizonMS = min(horizonMS, cutoffMS)
			for {
				if batches >= maxBatches {
					report.IsComplete = false
					break
				}
				if err := ctx.Err(); err != nil {
					return report, err
				}
				deleted, err := r.deleteExpiredBatch(ctx, table, rule, horizonMS)
				if err != nil {
					return report, err
				}
				report.Deleted[table] += deleted
				deletedByPolicy[rule.Policy] += deleted
				if deleted < lifecycleBatchRows {
					break
				}
				// Only a full batch spends the budget: finding nothing to delete
				// is an index probe, and charging for it would let the tables that
				// sort first starve the ones behind them.
				batches++
			}
		}
	}

	// A policy with no cutoff this pass still records what was deleted under the
	// horizon it published earlier.
	published := map[string]int64{}
	for policy := range deletedByPolicy {
		published[policy] = 0
	}
	for policy, cutoffMS := range cutoffs {
		published[policy] = max(cutoffMS, 0)
	}
	nowMS := time.Now().UnixMilli()
	for policy, cutoffMS := range published {
		if cutoffMS == 0 && deletedByPolicy[policy] == 0 {
			continue
		}
		// The horizon only ever advances: rows below it are already gone, so a
		// retention that was lengthened cannot bring it back.
		if _, err := r.SQL().ExecContext(ctx, `
			INSERT INTO data_lifecycle_state (policy, horizon_ms, deleted_rows, last_run_at_ms)
			VALUES (?1, ?2, ?3, ?4)
			ON CONFLICT(policy) DO UPDATE SET
				horizon_ms = MAX(horizon_ms, excluded.horizon_ms),
				deleted_rows = deleted_rows + excluded.deleted_rows,
				last_run_at_ms = excluded.last_run_at_ms`,
			policy, cutoffMS, deletedByPolicy[policy], nowMS); err != nil {
			return report, fmt.Errorf("publish lifecycle horizon %s: %w", policy, err)
		}
	}
	return report, nil
}

// deleteExpiredBatch removes at most one batch of a rule's expired rows.
func (r *Repository) deleteExpiredBatch(ctx context.Context, table string, rule LifecycleRule, horizonMS int64) (int64, error) {
	predicate := rule.Expired
	if rule.IsGatedByUsageFacts {
		predicate += ` AND id <= (SELECT last_usage_event_id FROM usage_aggregation_checkpoints WHERE name = '` + CheckpointFacts + `')`
	}
	result, err := r.SQL().ExecContext(ctx, `
		DELETE FROM `+table+` WHERE rowid IN (
			SELECT rowid FROM `+table+` WHERE `+predicate+` LIMIT ?)`,
		horizonMS, lifecycleBatchRows)
	if err != nil {
		return 0, fmt.Errorf("delete expired %s rows: %w", table, err)
	}
	deleted, _ := result.RowsAffected()
	return deleted, nil
}

// LifecycleState is what a rolling policy has removed so far.
type LifecycleState struct {
	Policy      string
	HorizonMS   int64
	DeletedRows int64
	LastRunAtMS *int64
}

// ListLifecycleStates reports every rolling policy that has run.
func (r *Repository) ListLifecycleStates(ctx context.Context) ([]LifecycleState, error) {
	if r == nil || r.SQL() == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.SQL().QueryContext(ctx, `
		SELECT policy, horizon_ms, deleted_rows, last_run_at_ms FROM data_lifecycle_state ORDER BY policy ASC`)
	if err != nil {
		return nil, fmt.Errorf("list lifecycle states: %w", err)
	}
	defer rows.Close()
	states := []LifecycleState{}
	for rows.Next() {
		var state LifecycleState
		var lastRun sql.NullInt64
		if err := rows.Scan(&state.Policy, &state.HorizonMS, &state.DeletedRows, &lastRun); err != nil {
			return nil, fmt.Errorf("scan lifecycle state: %w", err)
		}
		if lastRun.Valid {
			state.LastRunAtMS = &lastRun.Int64
		}
		states = append(states, state)
	}
	return states, rows.Err()
}

// AutoVacuumIncremental is SQLite's value for `PRAGMA auto_vacuum = INCREMENTAL`.
const AutoVacuumIncremental = 2

// freePageBatch bounds one incremental_vacuum statement for the same reason
// lifecycleBatchRows bounds a delete: it holds the single connection while it
// moves pages, and 2048 pages is a few megabytes.
const freePageBatch = 2048

// FreePageRelease is what one ReleaseFreePages call did.
type FreePageRelease struct {
	// IsIncremental is false when the database is not in incremental auto-vacuum
	// mode yet; such a file only shrinks when it is rebuilt.
	IsIncremental bool
	ReleasedPages int64
	// IsComplete is false when free pages remain after the batch budget.
	IsComplete bool
}

// ReleaseFreePages truncates the database file by the pages deletions left free,
// at most maxBatches batches at a time.
//
// Without it a retention pass makes room inside the file and the file stays at
// its peak; on a small disk that peak is the problem retention was meant to solve.
// It only works in incremental auto-vacuum mode, which a database created by this
// build is in and an older one enters at its next rebuild.
func (r *Repository) ReleaseFreePages(ctx context.Context, maxBatches int) (FreePageRelease, error) {
	release := FreePageRelease{IsComplete: true}
	if r == nil || r.SQL() == nil {
		return release, errors.New("repository is not initialized")
	}
	var mode int64
	if err := r.SQL().QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&mode); err != nil {
		return release, fmt.Errorf("read auto_vacuum: %w", err)
	}
	if mode != AutoVacuumIncremental {
		return release, nil
	}
	release.IsIncremental = true
	if maxBatches <= 0 {
		maxBatches = 1
	}
	for batch := 0; batch < maxBatches; batch++ {
		if err := ctx.Err(); err != nil {
			return release, err
		}
		var before, after int64
		if err := r.SQL().QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&before); err != nil {
			return release, fmt.Errorf("read freelist_count: %w", err)
		}
		if before == 0 {
			return release, nil
		}
		// SQLite frees one page per step of this pragma, and an Exec steps once,
		// so it is read as a query and drained to step it to completion.
		rows, err := r.SQL().QueryContext(ctx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d)`, freePageBatch))
		if err != nil {
			return release, fmt.Errorf("release free pages: %w", err)
		}
		for rows.Next() {
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return release, fmt.Errorf("release free pages: %w", err)
		}
		if err := r.SQL().QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&after); err != nil {
			return release, fmt.Errorf("read freelist_count: %w", err)
		}
		release.ReleasedPages += before - after
		if after == 0 {
			return release, nil
		}
	}
	release.IsComplete = false
	return release, nil
}
