-- The quota-lending write engine's own tables. One batch names what one click
-- or one managed pass set out to do; one snapshot keeps each card's pre-write
-- value so the batch can be reverted; one adjustment row keeps the value-level
-- record that the batch, the console and the audit trail all read.
--
-- Batches and snapshots are kept only while they can still be reverted or
-- reviewed. Adjustments are the long-lived record and are never pruned by the
-- snapshot cleanup.

CREATE TABLE quota_lending_write_batches (
    id TEXT PRIMARY KEY,
    pool_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    plan_type TEXT NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('manual', 'auto')),
    action TEXT NOT NULL CHECK (action IN ('write', 'revert')),
    reason TEXT NOT NULL,
    result TEXT NOT NULL CHECK (result IN ('running', 'success', 'partial', 'nothing_written')),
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

CREATE INDEX idx_quota_lending_batches_pool
    ON quota_lending_write_batches(pool_id, created_at_ms DESC);
CREATE INDEX idx_quota_lending_batches_created
    ON quota_lending_write_batches(created_at_ms DESC);
CREATE INDEX idx_quota_lending_batches_revert_of
    ON quota_lending_write_batches(revert_of_batch_id);

CREATE TABLE quota_lending_write_snapshots (
    batch_id TEXT NOT NULL,
    auth_index TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    -- NULL means the credential had no explicit priority before the write; CPA
    -- stores that as zero, and a revert writes zero back.
    old_priority INTEGER,
    new_priority INTEGER NOT NULL,
    written INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (batch_id, auth_index)
);

CREATE INDEX idx_quota_lending_snapshots_auth_index
    ON quota_lending_write_snapshots(auth_index);

CREATE TABLE quota_lending_adjustments (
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
    result TEXT NOT NULL CHECK (result IN ('attempt', 'success', 'failure')),
    error_code TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_quota_lending_adjustments_time
    ON quota_lending_adjustments(occurred_at_ms DESC, id DESC);
CREATE INDEX idx_quota_lending_adjustments_pool
    ON quota_lending_adjustments(pool_id, occurred_at_ms DESC);
CREATE INDEX idx_quota_lending_adjustments_auth_index
    ON quota_lending_adjustments(auth_index, occurred_at_ms DESC);

CREATE TABLE quota_lending_priority_baseline (
    auth_index TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    provider TEXT NOT NULL,
    priority INTEGER NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('manual', 'auto')),
    batch_id TEXT NOT NULL,
    updated_at_ms INTEGER NOT NULL
);