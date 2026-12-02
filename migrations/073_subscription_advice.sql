-- Subscription advice: the operator's own price, granted quota and subscription
-- links, plus the two daily records the daily task keeps.
--
-- Nothing here duplicates what OMC already reads from the gateway. A card's
-- provider, its display name and its quota readings stay where they are; these
-- tables hold only the facts OMC cannot observe - what a subscription costs, how
-- much quota it grants, which cards share one purchase - and the verdicts derived
-- from them.
--
-- `advice_subscriptions` is the purchase, not the card. Price, shared grant and
-- any added quantity belong to it, so several cards pointing at one row are one
-- subscription and are counted once. `has_own_pools` marks a subscription that
-- meters independent, non-communicating pools; those are counted separately, but
-- it is still one subscription with one price.
--
-- `advice_card_subscriptions` is the link an operator fills in. It is deliberately
-- not a foreign key: the link records what the operator said even if the
-- subscription row is removed, and the reader treats a dangling id as "unconfirmed"
-- rather than letting a cascade silently detach every card that shared it.
--
-- `advice_catalog` is one row per type (provider plus planId) with the vendor's
-- official default. `official_checked_on` and `official_source_url` travel with the
-- value so an operator can check it, and an empty amount means the official source
-- did not state one: it is left empty rather than filled from memory.
--
-- `advice_daily_results` and `advice_daily_failures` exist because two facts cannot
-- be recomputed later. A verdict has to hold for several days before it replaces
-- the last one, which needs yesterday's verdict; and the count of requests that
-- failed on exhausted quota outlives the request details that produced it, since
-- those expire.
--
-- Forward only. There is no rollback script: a defect is fixed by a later
-- migration, and a test database is rebuilt from scratch. Rolling a production
-- database back is not something this migration authorises.
CREATE TABLE IF NOT EXISTS advice_subscriptions (
    id TEXT PRIMARY KEY,
    label TEXT NOT NULL DEFAULT '',
    price_usd REAL,
    currency TEXT NOT NULL DEFAULT 'USD',
    billing_period_hours REAL NOT NULL DEFAULT 0 CHECK (billing_period_hours >= 0),
    grant_amount REAL,
    grant_unit TEXT NOT NULL DEFAULT '',
    grant_period_hours REAL NOT NULL DEFAULT 0 CHECK (grant_period_hours >= 0),
    grant_source TEXT NOT NULL DEFAULT 'operator'
        CHECK (grant_source IN ('official', 'operator')),
    price_status TEXT NOT NULL DEFAULT 'unset'
        CHECK (price_status IN ('unset', 'manual', 'verified')),
    verified_at_ms INTEGER,
    -- The operator's own ratio against their reference; 1 when they say nothing.
    quality_factor REAL NOT NULL DEFAULT 1 CHECK (quality_factor > 0),
    has_own_pools INTEGER NOT NULL DEFAULT 0 CHECK (has_own_pools IN (0, 1)),
    created_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS advice_card_subscriptions (
    auth_index TEXT PRIMARY KEY CHECK (length(auth_index) BETWEEN 1 AND 256),
    subscription_id TEXT NOT NULL DEFAULT '',
    updated_at_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_advice_card_subscriptions_subscription
    ON advice_card_subscriptions(subscription_id);

CREATE TABLE IF NOT EXISTS advice_catalog (
    provider TEXT NOT NULL,
    plan_id TEXT NOT NULL,
    plan_name TEXT NOT NULL DEFAULT '',
    window_kind TEXT NOT NULL DEFAULT '',
    period_hours REAL,
    official_price_usd REAL,
    official_grant REAL,
    grant_unit TEXT NOT NULL DEFAULT '',
    grant_period_hours REAL,
    official_source_url TEXT NOT NULL DEFAULT '',
    official_checked_on TEXT NOT NULL DEFAULT '',
    -- Recorded only; this version never suggests an upgrade.
    larger_tier TEXT NOT NULL DEFAULT '',
    renewal_at_ms INTEGER,
    ownership TEXT NOT NULL DEFAULT 'company' CHECK (ownership IN ('company', 'personal')),
    plan_name_override TEXT NOT NULL DEFAULT '',
    tier_override TEXT NOT NULL DEFAULT '',
    price_status TEXT NOT NULL DEFAULT 'unset'
        CHECK (price_status IN ('unset', 'manual', 'verified')),
    verified_at_ms INTEGER,
    updated_at_ms INTEGER NOT NULL,
    PRIMARY KEY (provider, plan_id)
);
CREATE INDEX IF NOT EXISTS idx_advice_catalog_ownership ON advice_catalog(ownership);

-- One row: the panel's three settings. A single row rather than a key-value table
-- because every field is read together and written together, and a missing row has
-- exactly one meaning - nobody has opened the panel - which the reader turns into
-- defaults. The thresholds a class is judged by do not live here: they are
-- compile-time limits, not settings.
CREATE TABLE IF NOT EXISTS advice_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    monthly_budget_usd REAL,
    next_period_factor REAL NOT NULL DEFAULT 1 CHECK (next_period_factor > 0),
    alert_expiring INTEGER NOT NULL DEFAULT 1 CHECK (alert_expiring IN (0, 1)),
    alert_exhausted INTEGER NOT NULL DEFAULT 1 CHECK (alert_exhausted IN (0, 1)),
    alert_stale INTEGER NOT NULL DEFAULT 1 CHECK (alert_stale IN (0, 1)),
    updated_at_ms INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS advice_daily_results (
    day TEXT NOT NULL,
    class TEXT NOT NULL CHECK (class IN ('primary', 'labor')),
    state TEXT NOT NULL CHECK (state IN ('unknown', 'direction', 'advice', 'enough')),
    closed INTEGER CHECK (closed IN (0, 1)),
    gap_side TEXT NOT NULL DEFAULT '' CHECK (gap_side IN ('', 'primary', 'labor')),
    pick_auth_index TEXT NOT NULL DEFAULT '',
    quantity INTEGER NOT NULL DEFAULT 0 CHECK (quantity >= 0),
    cost_usd REAL,
    gain_weighted REAL,
    basis_json BLOB,
    valid_until_ms INTEGER NOT NULL DEFAULT 0,
    recorded_at_ms INTEGER NOT NULL,
    PRIMARY KEY (day, class)
);
CREATE INDEX IF NOT EXISTS idx_advice_daily_results_class_day ON advice_daily_results(class, day DESC);

CREATE TABLE IF NOT EXISTS advice_daily_failures (
    day TEXT NOT NULL,
    auth_index TEXT NOT NULL,
    count INTEGER NOT NULL DEFAULT 0 CHECK (count >= 0),
    updated_at_ms INTEGER NOT NULL,
    PRIMARY KEY (day, auth_index)
);
CREATE INDEX IF NOT EXISTS idx_advice_daily_failures_day ON advice_daily_failures(day);
