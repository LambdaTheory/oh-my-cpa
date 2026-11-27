-- Managed lending keeps the operator's "join managed hosting" decision across
-- restarts: which providers are managed, why each is where it is, the pending
-- "changed once; wait for the next reading" decision, and the per-card daily cap.
-- Nothing here holds a secret: rows name credentials the console already shows.

CREATE TABLE IF NOT EXISTS quota_lending_managed_providers (
	provider TEXT PRIMARY KEY,
	state TEXT NOT NULL,
	reason_code TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	reason_values_json TEXT NOT NULL DEFAULT '{}',
	since_ms INTEGER NOT NULL,
	last_adjustment_json TEXT NOT NULL DEFAULT '',
	next_earliest_ms INTEGER,
	daily_limit_reached INTEGER NOT NULL DEFAULT 0,
	rebaseline INTEGER NOT NULL DEFAULT 0,
	updated_at_ms INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS quota_lending_managed_pools (
	pool_id TEXT PRIMARY KEY,
	provider TEXT NOT NULL,
	last_adjustment_at_ms INTEGER,
	last_batch_id TEXT NOT NULL DEFAULT '',
	updated_at_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quota_lending_managed_pools_provider
ON quota_lending_managed_pools(provider);

CREATE TABLE IF NOT EXISTS quota_lending_managed_proposals (
	pool_id TEXT PRIMARY KEY,
	provider TEXT NOT NULL,
	cards_json TEXT NOT NULL,
	confirmed INTEGER NOT NULL DEFAULT 0,
	created_at_ms INTEGER NOT NULL,
	updated_at_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quota_lending_managed_proposals_provider
ON quota_lending_managed_proposals(provider);

CREATE TABLE IF NOT EXISTS quota_lending_daily_counts (
	auth_index TEXT NOT NULL,
	day TEXT NOT NULL,
	count INTEGER NOT NULL DEFAULT 0,
	updated_at_ms INTEGER NOT NULL,
	PRIMARY KEY (auth_index, day)
);

CREATE TABLE IF NOT EXISTS quota_lending_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	web_enabled INTEGER NOT NULL DEFAULT 0,
	notification_level TEXT NOT NULL DEFAULT 'all',
	updated_at_ms INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO quota_lending_settings (id, web_enabled, notification_level, updated_at_ms)
VALUES (1, 0, 'all', 0);

-- The write engine owns quota_lending_priority_baseline in migration 069. Declaring
-- the same table here with IF NOT EXISTS keeps the managed slice runnable and its
-- tests meaningful before that migration lands; on a database that has 069 this is a
-- no-op, and 069 remains the authority on the columns.
CREATE TABLE IF NOT EXISTS quota_lending_priority_baseline (
	auth_index TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	provider TEXT NOT NULL,
	priority INTEGER NOT NULL,
	source TEXT NOT NULL,
	batch_id TEXT NOT NULL,
	updated_at_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quota_lending_priority_baseline_provider
ON quota_lending_priority_baseline(provider);
