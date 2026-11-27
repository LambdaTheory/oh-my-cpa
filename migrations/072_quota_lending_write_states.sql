-- A snapshot needs three write states, not a boolean: a PATCH that timed out
-- may already have changed CPA, and that card must stay revertible even though
-- nobody can say yet whether it was written. `uncertain` is that state; a
-- revert then compares the live value instead of assuming the batch never wrote.
--
-- A batch also needs two outcomes the first schema could not express:
-- `interrupted` for a run the process never finished (a restart closes it on
-- startup) and `needs_review` for a batch that wrote cards but could not record
-- their snapshot state, so an operator has to check those cards.
--
-- SQLite cannot widen a CHECK constraint in place, so both tables are rebuilt.
-- Rows written by the previous schema are carried over with their state.

CREATE TABLE quota_lending_write_batches_next (
    id TEXT PRIMARY KEY,
    pool_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    plan_type TEXT NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('manual', 'auto')),
    action TEXT NOT NULL CHECK (action IN ('write', 'revert')),
    reason TEXT NOT NULL,
    result TEXT NOT NULL CHECK (result IN
        ('running', 'success', 'partial', 'nothing_written', 'interrupted', 'needs_review')),
    reason_code TEXT NOT NULL DEFAULT '',
    revert_of_batch_id TEXT NOT NULL DEFAULT '',
    requested_count INTEGER NOT NULL,
    applied_count INTEGER NOT NULL DEFAULT 0,
    failed_count INTEGER NOT NULL DEFAULT 0,
    skipped_count INTEGER NOT NULL DEFAULT 0,
    not_attempted_count INTEGER NOT NULL DEFAULT 0,
    created_at_ms INTEGER NOT NULL,
    completed_at_ms INTEGER,
    revert_expires_at_ms INTEGER NOT NULL DEFAULT 0
);

INSERT INTO quota_lending_write_batches_next (id, pool_id, provider, plan_type, source,
    action, reason, result, reason_code, revert_of_batch_id, requested_count, applied_count,
    failed_count, skipped_count, not_attempted_count, created_at_ms, completed_at_ms,
    revert_expires_at_ms)
SELECT id, pool_id, provider, plan_type, source, action, reason, result, reason_code,
    revert_of_batch_id, requested_count, applied_count, failed_count, skipped_count,
    not_attempted_count, created_at_ms, completed_at_ms, revert_expires_at_ms
FROM quota_lending_write_batches;

DROP TABLE quota_lending_write_batches;
ALTER TABLE quota_lending_write_batches_next RENAME TO quota_lending_write_batches;

CREATE INDEX idx_quota_lending_batches_pool
    ON quota_lending_write_batches(pool_id, created_at_ms DESC);
CREATE INDEX idx_quota_lending_batches_created
    ON quota_lending_write_batches(created_at_ms DESC);
CREATE INDEX idx_quota_lending_batches_revert_of
    ON quota_lending_write_batches(revert_of_batch_id);

CREATE TABLE quota_lending_write_snapshots_next (
    batch_id TEXT NOT NULL,
    auth_index TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    old_priority INTEGER,
    new_priority INTEGER NOT NULL,
    write_state TEXT NOT NULL DEFAULT 'pending'
        CHECK (write_state IN ('pending', 'written', 'uncertain')),
    PRIMARY KEY (batch_id, auth_index)
);

INSERT INTO quota_lending_write_snapshots_next (batch_id, auth_index, name, display_name,
    old_priority, new_priority, write_state)
SELECT batch_id, auth_index, name, display_name, old_priority, new_priority,
    CASE WHEN written != 0 THEN 'written' ELSE 'pending' END
FROM quota_lending_write_snapshots;

DROP TABLE quota_lending_write_snapshots;
ALTER TABLE quota_lending_write_snapshots_next RENAME TO quota_lending_write_snapshots;

CREATE INDEX idx_quota_lending_snapshots_auth_index
    ON quota_lending_write_snapshots(auth_index);
-- The adjustment row (and its audit event) records the outcome of one card.
-- `uncertain` is a third outcome beside success and failure: a write that timed
-- out or whose readback was unavailable may have landed, and calling it a
-- failure would tell the operator the opposite of what CPA might hold.
CREATE TABLE quota_lending_adjustments_next (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    batch_id TEXT NOT NULL,
    occurred_at_ms INTEGER NOT NULL,
    completed_at_ms INTEGER,
    source TEXT NOT NULL CHECK (source IN ('manual', 'auto')),
    action TEXT NOT NULL CHECK (action IN ('write', 'revert')),
    pool_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    auth_index TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    old_priority INTEGER,
    new_priority INTEGER NOT NULL,
    reason TEXT NOT NULL,
    result TEXT NOT NULL CHECK (result IN ('attempt', 'success', 'failure', 'uncertain')),
    error_code TEXT NOT NULL DEFAULT ''
);

INSERT INTO quota_lending_adjustments_next (id, batch_id, occurred_at_ms, completed_at_ms,
    source, action, pool_id, provider, auth_index, name, display_name, old_priority,
    new_priority, reason, result, error_code)
SELECT id, batch_id, occurred_at_ms, completed_at_ms, source, action, pool_id, provider,
    auth_index, name, display_name, old_priority, new_priority, reason, result, error_code
FROM quota_lending_adjustments;

DROP TABLE quota_lending_adjustments;
ALTER TABLE quota_lending_adjustments_next RENAME TO quota_lending_adjustments;

CREATE INDEX idx_quota_lending_adjustments_time
    ON quota_lending_adjustments(occurred_at_ms DESC, id DESC);
CREATE INDEX idx_quota_lending_adjustments_pool
    ON quota_lending_adjustments(pool_id, occurred_at_ms DESC);
CREATE INDEX idx_quota_lending_adjustments_auth_index
    ON quota_lending_adjustments(auth_index, occurred_at_ms DESC);
