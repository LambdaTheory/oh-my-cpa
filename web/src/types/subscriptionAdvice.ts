/**
 * Wire types for the subscription advice section.
 *
 * These mirror the Go DTO allowlist field for field. Two conventions matter
 * when reading them:
 *
 * - A number that is unknown is `null`, never `0`. Zero is a real reading -
 *   no cost, no remaining quota - and letting it stand in for "we do not know"
 *   would show an operator a confident figure they never supplied.
 * - Amounts are dollars and carry `_usd` in the name. The granted amount's
 *   unit and period belong to its own subscription, so they travel with the
 *   row rather than in a global setting.
 */

export type AdviceClass = 'primary' | 'labor';
export type AdviceState = 'unknown' | 'direction' | 'advice' | 'enough';
export type AdviceEvidenceKind = 'measured' | 'estimated' | 'operator';
export type AdviceGapSide = 'primary' | 'labor';

/** A card that is outside both classes, with why. */
export type AdviceNotInAdviceReason = 'metered' | 'no_reading' | 'personal';

export interface AdviceCountPair {
  /** Cards in the class or group. */
  n: number;
  /** Cards among them that are topped: measured to 100% or estimated to run dry. */
  m: number;
}

export interface AdviceStale {
  all: boolean;
  /** Cards whose newest reading is older than the stale limit. */
  count: number;
  /** Days since the newest stale reading; 0 when none is stale. */
  days: number;
}

export interface AdviceReadiness {
  /** Complete cycles counted on the class's slowest card. */
  slowest_cycles: number;
  /** Days until the class next meets the cycle threshold; 0 once it has. */
  days_to_next: number;
  stale: AdviceStale;
}

/** One span of the class's coverage bar. */
export interface AdviceCoverageSpan {
  from_ms: number;
  to_ms: number;
  kind: 'covered' | 'gap' | 'labor_covers';
  evidence: AdviceEvidenceKind;
}

export interface AdviceSuggestion {
  side: AdviceGapSide;
  /** The card whose subscription is bought from; absent when only a direction is given. */
  card: string | null;
  subscription: string | null;
  quantity: number | null;
  cost_usd: number | null;
  /** Added quota after the quality factor, compared against the weighted gap. */
  gain_weighted: number | null;
  /** Added quota before the quality factor; shown beside the weighted figure. */
  gain_raw: number | null;
  budget_exceeded: boolean;
}

export interface AdviceDowngrade {
  reasons: string[];
  needs_price: boolean;
  needs_refresh: boolean;
}

export interface AdviceCycleRow {
  period: string;
  ends_at_ms: number;
  used_percent: number | null;
  topped: AdviceCountPair;
}

export interface AdviceCapacityRow {
  auth_index: string;
  window: string;
  /** Estimated tokens for the whole window; null when it cannot be estimated. */
  tokens: number | null;
  error_percent: number | null;
  /** A reason code when the window cannot be estimated, empty otherwise. */
  reason: string;
}

export interface AdviceDemand {
  need_weighted: number | null;
  held_weighted: number | null;
  /** Quota the planning class may draw from labour's surplus; null for labour. */
  borrowed: number | null;
  gap: number | null;
  missing_models: boolean;
}

export interface AdviceEconomicsRow {
  auth_index: string;
  price_usd: number | null;
  grant: number | null;
  grant_unit: string;
  grant_period: string;
  quality: number | null;
  /** Granted amount divided by price. */
  ratio: number | null;
  /** Ratio times quality; the sort key within a class. */
  effective: number | null;
  selected: boolean;
}

export interface AdviceTPSRow {
  auth_index: string;
  model: string;
  tps: number;
  samples: number;
}

export type AdviceLowUseReason =
  | 'disabled'
  | 'exhausted'
  | 'cooling'
  | 'failed'
  | 'not_turned'
  | 'not_called'
  | 'undetermined';

export interface AdviceUnderusedRow {
  auth_index: string;
  /** Used percent at the end of each of the last complete cycles. */
  uses: number[];
  reason: AdviceLowUseReason;
  detail: string;
  /** True only when the reason is "not turned"; the row then links to lending. */
  lending_link: boolean;
}

export interface AdviceEvidence {
  cycles: AdviceCycleRow[];
  capacity: AdviceCapacityRow[];
  demand: AdviceDemand;
  economics: AdviceEconomicsRow[];
  tps: AdviceTPSRow[];
  underused: AdviceUnderusedRow[];
  updated_at_ms: number;
  valid_until_ms: number;
}

export interface AdviceClassBlock {
  class: AdviceClass;
  /** Every provider contributing cards to this class. */
  providers: string[];
  card_count: number;
  state: AdviceState;
  /** Null while the class is not judged yet. */
  closed: boolean | null;
  readiness: AdviceReadiness;
  coverage: AdviceCoverageSpan[];
  topped: { measured: AdviceCountPair; estimated: AdviceCountPair };
  suggestion: AdviceSuggestion | null;
  downgrade: AdviceDowngrade;
  evidence: AdviceEvidence;
}

export interface AdviceUnclassified {
  providers: string[];
  card_count: number;
}

export interface AdviceNotInAdvice {
  auth_index: string;
  reason: AdviceNotInAdviceReason;
}

export interface AdviceAlert {
  kind: 'expiring' | 'exhausted' | 'stale';
  /** The group's display name; never a credential file name or key. */
  group: string;
  data: {
    n?: number;
    m?: number;
    /** ISO date for the expiring alert. */
    date?: string;
    days?: number;
  };
}

export interface AdviceSettingsSummary {
  budget_usd: number | null;
  next_period: 'same' | 'more' | 'double';
  alerts: { expiring: boolean; exhausted: boolean; stale: boolean };
}

/** GET /api/v1/management/subscription-advice */
export interface SubscriptionAdviceResponse {
  generated_at_ms: number;
  /** Days from the earliest usable reading to now; null when there is no reading. */
  coverage_days: number | null;
  window_days: number;
  classes: AdviceClassBlock[];
  unclassified: AdviceUnclassified | null;
  not_in_advice: AdviceNotInAdvice[];
  alerts: AdviceAlert[];
  settings_summary: AdviceSettingsSummary;
}

export type AdviceVacuumLaneState = 'ok' | 'exhausted' | 'estimated' | 'rolling' | 'stale';

export interface AdviceVacuumSegment {
  from_ms: number;
  to_ms: number;
  kind: 'available' | 'exhausted' | 'exhausted_estimated' | 'rolling';
  /** The reset instant, or the hour, rendered beside the segment. */
  label: string;
}

export interface AdviceVacuumLane {
  auth_index: string;
  state: AdviceVacuumLaneState;
  segments: AdviceVacuumSegment[];
}

export interface AdviceVacuumClass {
  class: AdviceClass;
  card_count: number;
  lanes: AdviceVacuumLane[];
  /** How many cards still had quota at each sample instant. */
  usable: { at_ms: number; count: number }[];
  /** Gaps nothing covers, including a planning gap labour also cannot cover. */
  gaps: { from_ms: number; to_ms: number; evidence: AdviceEvidenceKind }[];
  /** Planning gaps that labour's remaining quota covers. */
  labor_covers: { from_ms: number; to_ms: number; evidence: AdviceEvidenceKind }[];
  actions: ('stagger' | 'lending')[];
}

/** GET /api/v1/management/subscription-advice/vacuum */
export interface SubscriptionAdviceVacuumResponse {
  generated_at_ms: number;
  window_days: number;
  today_ms: number;
  classes: AdviceVacuumClass[];
}

/** GET /api/v1/management/subscription-advice/summary */
export interface SubscriptionAdviceSummaryResponse {
  needs_topup_classes: number;
  /** True when the advice could not be read; the OAuth header then shows no suffix. */
  unreadable: boolean;
}

/*
 * Write bodies.
 *
 * The three PUT routes change only OMC's own tables. Their field names are
 * frozen here for the same reason the read types are: the fill-price panel and
 * the catalog panel are separate packages, and a field spelled in two places is
 * a field that will eventually be spelled two ways.
 *
 * Every amount is a dollar figure or `null` for "not filled", and a cleared
 * field is sent as `null` rather than omitted, so a save says which fields the
 * operator emptied instead of leaving the old value standing.
 */

export type NextPeriod = 'same' | 'more' | 'double';

/** PUT /api/v1/management/subscription-advice/settings */
export interface SettingsPutRequest {
  /** Calendar-month ceiling; null lifts the ceiling and the over-budget notice. */
  monthly_budget_usd: number | null;
  next_period: NextPeriod;
  alerts: { expiring: boolean; exhausted: boolean; stale: boolean };
}

/**
 * One card's price, granted amount and subscription link.
 *
 * The granted amount carries its own unit and period: a monthly dollar grant
 * and a weekly credit grant are both real, and a global unit setting would
 * silently reinterpret one of them.
 */
export interface PriceCardInput {
  auth_index: string;
  /** Dollars; null when unfilled. */
  price_usd: number | null;
  currency: string;
  /** Billing period in hours; 0 means the default monthly cycle. */
  billing_period_hours: number;
  grant_amount: number | null;
  grant_unit: string;
  grant_period_hours: number;
  /** The operator's quality ratio against their own reference; null means 1. */
  quality_factor: number | null;
  /** The OMC-generated subscription id this card belongs to; null when unlinked. */
  subscription_id: string | null;
}

/**
 * One subscription's price and grant, saved once however many cards share it.
 *
 * A subscription is created by the panel with an OMC-generated id and a free
 * text label, so two cards can be linked to the same purchase without the
 * operator inventing an identifier that has to match exactly.
 */
export interface SubscriptionInput {
  id: string | null;
  label: string;
  price_usd: number | null;
  currency: string;
  billing_period_hours: number;
  grant_amount: number | null;
  grant_unit: string;
  grant_period_hours: number;
  quality_factor: number | null;
  price_status: 'unset' | 'manual' | 'verified';
  verified_at_ms: number | null;
}

/** PUT /api/v1/management/subscription-advice/prices */
export interface PricesPutRequest {
  subscriptions: SubscriptionInput[];
  cards: PriceCardInput[];
  /** Cards whose operator chose "new subscription" in this save. */
  new_subscriptions: SubscriptionInput[];
}

/** One catalog row's corrections; official defaults are not sent back. */
export interface CatalogEntryInput {
  provider: string;
  plan_id: string;
  /** Operator-corrected plan name; empty means keep the read name. */
  plan_name_override: string;
  /** Operator-set tier label when the provider does not say (e.g. 5x / 20x). */
  tier_override: string;
  /** Recorded only; this version never suggests an upgrade. */
  larger_tier: string;
  renewal_at_ms: number | null;
  ownership: 'company' | 'personal';
  /** Operator price overriding the official default; null keeps the default. */
  price_usd: number | null;
  grant_amount: number | null;
  grant_unit: string;
  grant_period_hours: number;
  price_status: 'unset' | 'manual' | 'verified';
  verified_at_ms: number | null;
}

/** PUT /api/v1/management/subscription-advice/catalog */
export interface CatalogPutRequest {
  entries: CatalogEntryInput[];
}

/**
 * GET /api/v1/management/subscription-advice/catalog
 *
 * One row is a type (provider + plan) with the official default merged under the
 * operator's corrections. It is read-only here: the write body above is
 * `CatalogEntryInput`, and the panel that edits it is a later package.
 */
export interface AdviceCatalogEntry {
  provider: string;
  plan_id: string;
  plan_name: string;
  window_kind: string;
  period_hours: number | null;
  official_price_usd: number | null;
  official_grant: number | null;
  grant_unit: string;
  grant_period_hours: number | null;
  official_source_url: string;
  official_checked_on: string;
  larger_tier: string;
  renewal_at_ms: number | null;
  ownership: 'company' | 'personal';
  plan_name_override: string;
  tier_override: string;
  price_status: 'unset' | 'manual' | 'verified';
  verified_at_ms: number | null;
}

/** GET /api/v1/management/subscription-advice/catalog */
export interface SubscriptionAdviceCatalogResponse {
  generated_at_ms: number;
  entries: AdviceCatalogEntry[];
}
