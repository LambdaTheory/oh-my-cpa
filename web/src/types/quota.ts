import { ManagementQuotaObservation } from './managementAuthFile';
import type { ResetAdvice } from './resetAdvice';

export interface QuotaWindow {
  id: string;
  label: string;
  kind?: 'five_hour' | 'weekly' | 'daily' | 'monthly' | 'rolling' | 'credit_usage' | 'model_scoped' | 'custom';
  /**
   * Which set of limits a window belongs to. `standard` is the credential's plan, `model` and
   * `group` are the per-model and per-family limits the provider publishes beside it, and
   * `code_review` is a separate allowance the provider meters outside the plan's windows.
   */
  scope: 'standard' | 'model' | 'group' | 'code_review';
  model?: string;
  model_families?: string[];
  has_mid_cycle_reset?: boolean;
  has_incomplete_history?: boolean;
  used?: number;
  limit?: number;
  used_percent?: number;
  remaining_percent?: number;
  reset_at_ms?: number;
  reset_label?: string;
  period_hours?: number;
  reset_accuracy?: 'exact' | 'derived' | 'approximate';
  /** The plugin returned its last successful reading for this window, not a fresh one. */
  stale?: boolean;
  /** Why the reading is cached or unusual, as the plugin stated it; absent when it stated none. */
  note?: string;
  /** What this deployment recorded for the credential in the window's current cycle, up to the observation. */
  usage?: QuotaWindowUsage;
  /** The estimated size of the whole window; absent when `capacity_unavailable` says why. */
  capacity?: QuotaWindowCapacity;
  capacity_unavailable?: QuotaCapacityUnavailableReason;
}

export interface QuotaWindowUsage {
  from_ms: number;
  to_ms: number;
  requests: number;
  priced_requests: number;
  tokens: number;
  cost_nanos: number;
}

export interface QuotaWindowCapacity {
  basis?: 'current_cycle' | 'previous_cycle';
  observed_at_ms?: number;
  from_ms?: number;
  reset_at_ms?: number;
  tokens: number;
  /** Absent when too much of the cycle's usage carries no price. */
  cost_nanos?: number;
  /** Relative uncertainty, in percent, from upstream reporting the used share in whole points. */
  error_percent: number;
}

export type QuotaCapacityUnavailableReason =
  | 'boundary_unknown'
  | 'expired'
  | 'stale'
  | 'no_reading'
  | 'low_usage'
  | 'no_traffic'
  | 'reset_mid_cycle'
  | 'scope_unknown'
  | 'history_unavailable'
  | 'usage_unavailable'
  | 'rolling_window';

/** Paid usage beyond the plan; reported when it is off too. Amounts are in minor units. */
export interface QuotaExtraUsage {
  is_enabled: boolean;
  monthly_limit_cents: number;
  used_credits_cents: number;
  utilization_percent?: number;
  /** ISO 4217 code; absent means USD. */
  currency?: string;
  disabled_reason?: string;
  user_disabled?: boolean;
  spend_limit_reached?: boolean;
}

/** A dollar allowance beside the plan's windows; spending it does not exhaust the plan. */
export interface QuotaBalance {
  /** Upstream key; known ones have a localized name. */
  id: string;
  limit_usd?: number;
  used_usd?: number;
  remaining_usd?: number;
  utilization_percent?: number;
  reset_at_ms?: number;
}

/** One product's share of a usage total the provider meters as a whole. */
export interface QuotaUsageShare {
  name: string;
  share_percent?: number;
}

export interface QuotaPlan {
  /** Whether the provider reports an active subscription; absent when unknown. */
  subscription_active?: boolean;
  plan_type: string;
  plan_label: string;
  tier: 'elite' | 'premium' | 'standard' | 'free' | 'unknown';
  expires_at_ms?: number;
  expires_label?: string;
  /** Where the expiry came from; absent on snapshots written before provenance was tracked. */
  expires_source?: 'live_subscription' | 'credential_snapshot';
  /** Whether upstream says the plan renews; absent when the source does not expose it. */
  auto_renews?: boolean;
  extra_usage?: QuotaExtraUsage;
  /** Prepaid credit standing; absent when the provider reports none. */
  credits?: QuotaCredits;
  balances?: QuotaBalance[];
  usage_breakdown?: QuotaUsageShare[];
}

export interface QuotaCredits {
  /** Upstream's decimal text; absent when credits are unlimited. */
  balance?: string;
  unlimited?: boolean;
  /** The plugin returned its last successful reading of the balance, not a fresh one. */
  stale?: boolean;
}

export interface CodexResetCredit {
  id: string;
  status: string;
  granted_at_ms?: number;
  expires_at_ms?: number;
}

export interface CodexResetCreditsInfo {
  available_count: number;
  applicable_available_count: number;
  credits?: CodexResetCredit[];
  error?: string;
}

// One Anthropic rate-limit reset grant, display-only. OMC lists grants beside
// the Claude quota; claiming one spends an entitlement and is not implemented.
export interface ClaudeResetGrant {
  id: string;
  label?: string;
  resets_total: number;
  resets_left: number;
  ends_at_ms?: number;
  clears?: string[];
}

export interface ActiveCooldown {
  is_active: boolean;
  reason?: string;
  recover_at_ms?: number;
  retry_after_seconds?: number;
  correlated_at_ms?: number;
}

export interface QuotaRecommendation {
  status: 'healthy' | 'warning' | 'exhausted' | 'cooldown' | 'needs_reauth' | 'credits_available' | 'idle' | 'unpublished';
  priority: 'critical' | 'high' | 'medium' | 'low' | 'none';
  action: 'refresh' | 'clear_cooldown' | 'redeem_credit' | 'reauth' | 'none';
  reason: string;
}

export interface QuotaCapabilities {
  refresh_supported: boolean;
  clear_cooldown_supported: boolean;
  reset_credit_supported: boolean;
}

export type OllamaCreditsSource = 'settings_usage_credits' | 'balance_api';

export interface QuotaItem {
  ollama_credits?: {
    source: OllamaCreditsSource;
    remaining_cents?: number;
    used_cents?: number;
    total_cents?: number;
    used_percent?: number;
    refill_text?: string;
    models?: { model: string; requests: number }[];
  };
  last_refresh?: { outcome: 'success' | 'failed' | 'rate_limited'; attempted_at_ms: number; http_status?: number; retry_at_ms?: number; reason?: 'timeout' | 'network' | 'auth' | 'http' | 'parse' | 'unknown'; reason_summary?: string };
  last_success_at_ms?: number;
  reset_advice?: ResetAdvice;
  auth_index: string;
  name: string;
  type: string;
  provider: string;
  disabled: boolean;
  status: 'idle' | 'loading' | 'healthy' | 'warning' | 'exhausted' | 'cooldown' | 'error' | 'stale' | 'unpublished';
  observed_at_ms: number;
  plan?: QuotaPlan;
  windows: QuotaWindow[];
  reset_credits?: CodexResetCreditsInfo;
  reset_grants?: ClaudeResetGrant[];
  reset_grants_status?: 'available' | 'unavailable' | 'failed';
  active_cooldown?: ActiveCooldown;
  recommendation: QuotaRecommendation;
  capabilities: QuotaCapabilities;
  raw_signals?: Record<string, string>;
  error?: string;

  // Backwards compatibility fields
  quota?: ManagementQuotaObservation;
  model_quotas?: Record<string, ManagementQuotaObservation>;
  quota_exceeded: boolean;
  quota_reason?: string;
  next_recover_at_ms?: number;
  next_retry_after_ms?: number;
}

export type NormalizedQuota = QuotaItem;

export interface QuotaSnapshotHistoryItem {
  id: string;
  auth_index: string;
  provider: string;
  status: string;
  plan_type: string;
  plan_tier: string;
  windows_json: string;
  reset_credits_json?: string;
  observed_at_ms: number;
  created_at_ms: number;
}

export interface QuotaOverviewSummary {
  total_credentials: number;
  healthy_count: number;
  warning_count: number;
  exhausted_count: number;
  cooldown_count: number;
  attention_count: number;
  soonest_recovery_ms?: number;
}

export interface QuotaOverviewResponse {
  summary: QuotaOverviewSummary;
  quotas: QuotaItem[];
  total: number;
  /**
   * Read-only same-pool advice from the same projection. Absent on a gateway that predates the
   * field; null when a snapshot or cooldown read failed, so no advice was projected from an
   * incomplete batch.
   */
  lending?: LendingOverview | null;
}

interface QuotaRefreshResultBase {
  auth_index: string;
  name: string;
}

export type QuotaRefreshResult = QuotaRefreshResultBase & (
  | { outcome: 'success'; quota: QuotaItem }
  | { outcome: 'rate_limited'; retry_at_ms: number; retry_after_ms: number }
  | { outcome: 'failed'; error: string; quota?: QuotaItem }
);

export interface QuotaBatchRefreshResponse {
  status: string;
  quotas: QuotaItem[];
  results: QuotaRefreshResult[];
  total: number;
}

export interface CredentialQuotaDetailResponse {
  quota: QuotaItem;
  history: QuotaSnapshotHistoryItem[];
  model_quotas?: Record<string, ManagementQuotaObservation>;
  /**
   * The pool this credential belongs to; `pool` is null when it belongs to none. Null when a
   * snapshot or cooldown read failed, so the drawer shows no advice rather than a partial one.
   */
  lending?: LendingDetail | null;
}

/** `advised` carries a ranking; `no_advice` is a pool where no credential could be ranked. */
export type LendingPoolState = 'advised' | 'no_advice';

/**
 * Whether this pool's provider is under managed hosting.
 *
 * `running` and `idle` mean OMC may write this pool's priorities on its own, so the page hides
 * its manual apply control; `paused` and `failed` mean the loop is stopped and it comes back.
 * Absent on a payload from before the feature; callers read that as `not_managed`.
 */
export type LendingManagedState = 'not_managed' | 'running' | 'idle' | 'paused' | 'failed';

/** `suggested` carries a priority; `hold` keeps whatever is configured now. */
export type LendingCardRole = 'suggested' | 'hold';

/**
 * One credential's line inside a lendable pool.
 *
 * The backend owns grouping, ordering, tiers and the suggested numbers; the console renders them
 * as given. `days_to_reset` and `daily_available_percent` are a snapshot at `generated_at_ms` and
 * no longer drive the order, so the console only formats the reset instant against the page clock.
 */
export interface LendingCard {
  auth_index: string;
  name: string;
  /**
   * Primary name, matching the large name the OAuth workspace shows for the same credential.
   * A payload from before the friendly name existed may omit it; the views then show `name`.
   */
  display_name?: string;
  role: LendingCardRole;
  /** Ranking tier inside the pool, from 1; present only for `suggested`. */
  tier?: number;
  window_id?: string;
  window_kind?: string;
  remaining_percent?: number;
  reset_at_ms?: number;
  reset_accuracy?: 'exact' | 'derived' | 'approximate';
  observed_at_ms?: number;
  fresh_until_ms?: number;
  days_to_reset?: number;
  daily_available_percent?: number;
  /** Current CPA priority; absent when the reading could not be obtained. */
  priority?: number;
  priority_known: boolean;
  priority_is_default: boolean;
  /** Whether the console can write this credential's priority at all; this feature never writes. */
  can_edit_priority: boolean;
  /** The priority to set; present only for `suggested`. Integers may be negative. */
  suggested_priority?: number;
  /** Absent for `hold`, and for a suggested card whose current priority cannot be read. */
  needs_change?: boolean;
  /** The first reason from the fixed vocabulary; present only for `hold`. */
  primary_reason?: string;
  reason_codes: string[];
  is_comparable: boolean;
}

/** A credential outside this pool that still serves one of the pool's models. */
export interface LendingOutsideCard {
  auth_index: string;
  name: string;
  /** Same optional friendly name as `LendingCard`; absent payloads fall back to `name`. */
  display_name?: string;
  provider: string;
  pool_id?: string;
  pool_label?: string;
  priority?: number;
  priority_known: boolean;
  priority_is_default: boolean;
}

/** Credentials of one provider and plan, compared on one long window. */
export interface LendingPool {
  id: string;
  provider: string;
  plan_type: string;
  plan_label?: string;
  window_kind?: string;
  state: LendingPoolState;
  /** The provider's managed state; absent on a gateway that predates the field. */
  managed_state?: LendingManagedState;
  /** Stable pause / idle / failure reason code, see the managed contract section 5.2. */
  managed_reason_code?: string;
  /**
   * The backend's verdict on whether this pool's provider can be managed (AC-39). The console does
   * not derive it from card reasons; absent on a gateway that predates the field.
   */
  managed_eligible?: boolean;
  /** Why it cannot be managed; present when `managed_eligible` is false and the reason is known. */
  managed_eligibility_reason?: 'no_pool' | 'no_long_window';
  valid_until_ms?: number;
  observed_at_ms?: number;
  fresh_until_ms?: number;
  is_reference: boolean;
  /** Every ranked card resets within a day of the others, so the order is not worth acting on. */
  is_balanced: boolean;
  needs_change_count: number;
  hold_count: number;
  reason_codes: string[];
  cards: LendingCard[];
  outside_cards: LendingOutsideCard[];
  /** The most recent manual batch that can still be reverted from this pool. */
  revert_batch_id?: string;
  revert_expires_at_ms?: number;
  /** How many credentials that batch wrote; present only with `revert_batch_id`. */
  revert_card_count?: number;
  /** Whether the revert bar may be shown now: inside the window and at least one card restorable. */
  revert_available?: boolean;
}

/** A credential that belongs to no pool, with the reasons it was left out. */
export interface LendingUnpooled {
  auth_index: string;
  name: string;
  reason_codes: string[];
}

export interface LendingOverview {
  generated_at_ms: number;
  /**
   * Both write controls may appear: the console's master switch is on and the deployment has
   * not forced it off. Absent on a payload from before the feature, which must show neither.
   */
  write_enabled?: boolean;
  /** The deployment allows managed hosting at all; absent means no. */
  managed_enabled?: boolean;
  pools: LendingPool[];
  unpooled_count: number;
  unpooled: LendingUnpooled[];
}

export interface LendingDetail {
  generated_at_ms: number;
  /** Same meaning as on the overview: the drawer never writes, but shares the payload. */
  write_enabled?: boolean;
  managed_enabled?: boolean;
  pool: LendingPool | null;
  unpooled_reason_codes: string[];
}
