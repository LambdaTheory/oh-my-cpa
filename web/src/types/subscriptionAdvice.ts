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
