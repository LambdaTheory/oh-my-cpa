import type { TFunc } from '../../../i18n';
import type { LendingManagedState, LendingOverview, LendingPool } from '../../../types/quota';
import type {
  LendingManagedAdjustmentCard,
  LendingManagedCardRequest,
  LendingManagedReasonValues,
} from '../../../api/lendingManaged';
import { lendingCardName, lendingPriorityText } from '../lendingAdvice';

/**
 * The managed-lending vocabulary, kept in one leaf module so the join dialog, the status bar, the
 * records list, the OAuth entry and the credential drawer all read the same state and the same
 * reason. The backend decides the state; this module only names it and decides what the operator can
 * do from it.
 */

const MANAGED_STATE_KEYS: Record<LendingManagedState, string | null> = {
  not_managed: null,
  running: 'quota.lending.managed.state_running',
  idle: 'quota.lending.managed.state_idle',
  paused: 'quota.lending.managed.state_paused',
  failed: 'quota.lending.managed.state_failed',
};

/**
 * The reason codes the status bar states in words. A code this console does not know yet says
 * nothing rather than surfacing the backend's free-text `reason`, which is never shown in any
 * language (F-4).
 */
const MANAGED_REASON_KEYS: Record<string, string> = {
  not_managed: 'quota.lending.managed.reason.not_managed',
  no_advice: 'quota.lending.managed.reason.no_advice',
  reading_stale: 'quota.lending.managed.reason.reading_stale',
  pool_too_small: 'quota.lending.managed.reason.pool_too_small',
  awaiting_next_reading: 'quota.lending.managed.reason.awaiting_next_reading',
  pool_interval: 'quota.lending.managed.reason.pool_interval',
  write_busy: 'quota.lending.managed.reason.write_busy',
  manual_priority_change: 'quota.lending.managed.reason.manual_priority_change',
  operator_paused: 'quota.lending.managed.reason.operator_paused',
  operator_pause_all: 'quota.lending.managed.reason.operator_pause_all',
  master_switch_off: 'quota.lending.managed.reason.master_switch_off',
  write_failed: 'quota.lending.managed.reason.write_failed',
  daily_limit: 'quota.lending.managed.reason.daily_limit',
  joined: 'quota.lending.managed.reason.joined',
  restart_unverified: 'quota.lending.managed.reason.restart_unverified',
  adjusted: 'quota.lending.managed.reason.adjusted',
};

/**
 * A refused managed call's sentence. Every code the contract names has one, so a 409/503/400 from
 * the managed endpoints is spoken rather than surfaced as a blank toast.
 */
const MANAGED_ERROR_KEYS: Record<string, string> = {
  lending_disabled: 'quota.lending.managed.master_switch_off_notice',
  lending_env_forced: 'quota.lending.managed.env_forced',
  lending_already_managed: 'quota.lending.managed.already_managed',
  lending_provider_not_manageable: 'quota.lending.managed.provider_not_manageable',
  lending_engine_unavailable: 'quota.lending.managed.engine_unavailable',
  lending_advice_unavailable: 'quota.lending.managed.advice_unavailable',
  lending_not_managed: 'quota.lending.managed.not_managed_error',
  write_busy: 'quota.lending.managed.write_busy',
  lending_batch_busy: 'quota.lending.managed.write_busy',
};

/**
 * The managed loop normalizes every failure into this closed set before writing it to
 * `reason_values.error_code` (contract, error codes). The engine's own `cpa_rejected` and
 * `write_unknown` stop at the engine and never reach the status bar, so this console does not
 * classify them; an unknown value keeps the generic sentence.
 */
const UNKNOWN_WRITE_ERROR_CODE = 'unknown';
const REFUSED_WRITE_ERROR_CODE = 'refused';
const READBACK_MISMATCH_ERROR_CODE = 'readback_mismatch';
const INTERNAL_ERROR_WRITE_ERROR_CODE = 'internal_error';

/**
 * Definite failures where nothing reached CPA: the connector could not be reached, or the record
 * that must precede a write could not be saved. Both say "no card was changed", which a refaced
 * per-card sentence would wrongly narrow to one card.
 */
const NO_WRITE_ERROR_COPY: Record<string, string> = {
  gateway_unavailable: 'quota.lending.managed.reason.gateway_unavailable',
  record_unavailable: 'quota.lending.managed.reason.record_unavailable',
  needs_review: 'quota.lending.managed.reason.needs_review',
};

export function managedErrorText(code: string, t: TFunc): string | null {
  const key = MANAGED_ERROR_KEYS[code];
  return key ? t(key) : null;
}

export function managedStateOf(pool: LendingPool): LendingManagedState {
  return pool.managed_state ?? 'not_managed';
}

export function isManagedState(state: LendingManagedState): state is Exclude<LendingManagedState, 'not_managed'> {
  return state !== 'not_managed';
}

/** A managed provider that is not adjusting: paused by someone, or stopped by a failed write. */
export function isHaltedState(state: LendingManagedState): boolean {
  return state === 'paused' || state === 'failed';
}

/** The state's name, or null when the pool is not managed and there is nothing to show. */
export function managedStateLabel(state: LendingManagedState, t: TFunc): string | null {
  const key = MANAGED_STATE_KEYS[state];
  return key ? t(key) : null;
}

/**
 * The pause or failure sentence, chosen from the stable code alone. The state's label already says
 * "paused" or "error"; this answers "why", in copy this console owns rather than the backend's
 * free text (F-4).
 */
export function managedReasonText(
  reasonCode: string | undefined,
  values: LendingManagedReasonValues | undefined,
  writeEnabled: boolean,
  t: TFunc,
): string | undefined {
  if (reasonCode === 'master_switch_off') {
    // One code covers both "still off" and "turned back on, still paused"; the switch's current
    // state tells them apart, which is what AC-45 asks the bar to say.
    return t(writeEnabled
      ? 'quota.lending.managed.reason.master_switch_off_was'
      : 'quota.lending.managed.reason.master_switch_off');
  }
  if (reasonCode === 'manual_priority_change' && values?.card_name
    && values.current_priority != null && values.last_set_priority != null) {
    // The numbers come from reason_values; `reason` is only a fallback for a payload without them.
    return t('quota.lending.managed.reason.manual_priority_change_card', {
      name: values.card_name,
      current: lendingPriorityText(values.current_priority),
      last: lendingPriorityText(values.last_set_priority),
    });
  }
  if (reasonCode === 'daily_limit'
    && values?.card_name != null && values.daily_count != null && values.daily_limit != null) {
    // The cap is a deployment setting, so the sentence names the one this pause recorded, and it is
    // the same sentence Feishu sends. A payload without the cap predates it travelling with the
    // pause and keeps the older wording below rather than inventing a limit.
    return t('quota.lending.managed.reason.daily_limit_card', {
      name: values.card_name,
      count: values.daily_count,
      limit: values.daily_limit,
    });
  }
  if (reasonCode === 'daily_limit' && values?.card_name != null && values.daily_count != null) {
    // Only a pause stored before the cap travelled with it reaches this branch.
    return t('quota.lending.managed.reason.daily_limit_card_no_limit', {
      name: values.card_name,
      count: values.daily_count,
    });
  }
  if (reasonCode === 'write_failed') {
    const code = values?.error_code ?? '';
    const noWrite = NO_WRITE_ERROR_COPY[code];
    if (noWrite) return t(noWrite);
    if (code === INTERNAL_ERROR_WRITE_ERROR_CODE) {
      return t('quota.lending.managed.reason.write_failed_internal');
    }
    if (values?.card_name != null) {
      if (code === UNKNOWN_WRITE_ERROR_CODE) {
        return t('quota.lending.managed.reason.write_failed_uncertain', { name: values.card_name });
      }
      if (code === REFUSED_WRITE_ERROR_CODE) {
        return t('quota.lending.managed.reason.write_failed_refused', { name: values.card_name });
      }
      if (code === READBACK_MISMATCH_ERROR_CODE) {
        return t('quota.lending.managed.reason.write_failed_card', { name: values.card_name });
      }
    }
    // Without the card name each class still speaks its own sentence, only without the name: the
    // uncertainty sentence keeps "retried once" and still never says the card was not written.
    if (code === UNKNOWN_WRITE_ERROR_CODE) {
      return t('quota.lending.managed.reason.write_failed_uncertain_anonymous');
    }
    if (code === REFUSED_WRITE_ERROR_CODE) {
      return t('quota.lending.managed.reason.write_failed_refused_anonymous');
    }
    if (code === READBACK_MISMATCH_ERROR_CODE) {
      return t('quota.lending.managed.reason.write_failed_card_anonymous');
    }
    // A value this console does not know keeps a sentence that names no class at all. It is never
    // forced into one by guess, and the backend's own sentence is not shown (F-4, F-14).
    return t('quota.lending.managed.reason.write_failed');
  }
  const key = reasonCode ? MANAGED_REASON_KEYS[reasonCode] : undefined;
  return key ? t(key) : undefined;
}

/**
 * The OAuth entry's marker from the pools it already holds: orange when any managed provider is
 * halted, otherwise the running marker. Null when nothing is managed, which means no marker at all.
 */
export function overviewManagedMarker(lending: LendingOverview | null | undefined): 'running' | 'paused' | null {
  if (!lending) return null;
  const states = lending.pools.map(managedStateOf).filter(isManagedState);
  if (states.length === 0) return null;
  return states.some(isHaltedState) ? 'paused' : 'running';
}

/** Every pool under one provider, in the order the overview listed them. */
export function providerPools(lending: LendingOverview | null | undefined, provider: string): LendingPool[] {
  return lending?.pools.filter((pool) => pool.provider === provider) ?? [];
}

/** Whether the operator can join at all; false when the feature is off on this deployment. */
export function canShowManagedControls(lending: LendingOverview | null | undefined): boolean {
  return Boolean(lending) && lending?.write_enabled === true;
}

export type JoinVisibility = 'shown' | 'disabled' | 'hidden';

/**
 * Whether the join button is present, from the backend's eligibility fields (AC-39). The console no
 * longer recomputes this from card reasons: `no_pool` has nothing to join, `no_long_window` shows a
 * disabled button with its reason, and an absent field reads as eligible because the button is
 * already gated on `write_enabled`.
 */
export function joinButtonVisibility(pools: LendingPool[]): {
  visibility: JoinVisibility;
  reason?: 'no_pool' | 'no_long_window';
} {
  if (pools.length === 0) return { visibility: 'hidden', reason: 'no_pool' };
  const reason = pools.find((pool) => pool.managed_eligibility_reason)?.managed_eligibility_reason;
  if (reason === 'no_pool') return { visibility: 'hidden', reason: 'no_pool' };
  const isIneligible = pools.every((pool) => pool.managed_eligible === false);
  if (isIneligible) return { visibility: 'disabled', reason: reason ?? 'no_long_window' };
  return { visibility: 'shown' };
}

/**
 * The cards the configure-first step writes: every "needs change and can be changed" card under the
 * provider, across its pools. The request names the CPA file, because that is what the gateway
 * addresses; the page's friendly name is only what the dialog shows.
 */
export function collectJoinCards(pools: LendingPool[]): LendingManagedCardRequest[] {
  return pools.flatMap((pool) => pool.cards
    .filter((card) => (
      card.role === 'suggested'
      && card.needs_change === true
      && card.can_edit_priority
      && card.priority_known
      && card.suggested_priority !== undefined
    ))
    .map((card) => ({
      pool_id: pool.id,
      auth_index: card.auth_index,
      name: card.name,
      // The sheet shows an unset priority as 0 (AC-20). A card whose priority could not be read is
      // filtered out above rather than sent, because 0 would claim a current value the page cannot
      // confirm; the write endpoint skips such a card anyway (contract 5.3).
      current_priority: card.priority ?? 0,
      target_priority: card.suggested_priority as number,
    })));
}

/** The card name pairs the dialog and the status bar show. */
export interface ManagedCardLine {
  auth_index?: string;
  name: string;
  oldPriority: number | null;
  newPriority: number | null;
}

export function managedCardLine(card: LendingManagedAdjustmentCard & { auth_index?: string }): ManagedCardLine {
  return {
    auth_index: card.auth_index,
    name: card.name,
    oldPriority: card.old_priority,
    newPriority: card.new_priority,
  };
}

export function managedCardLineText(line: ManagedCardLine, t: TFunc): string {
  return t('quota.lending.managed.card_move', {
    name: line.name,
    from: lendingPriorityText(line.oldPriority ?? 0),
    to: lendingPriorityText(line.newPriority ?? undefined),
  });
}

/** The join dialog's row: the page's friendly name, then "now -> target". */
export function joinRowText(pool: LendingPool, authIndex: string, t: TFunc): string {
  const card = pool.cards.find((entry) => entry.auth_index === authIndex);
  if (!card) return authIndex;
  return t('quota.lending.managed.configure_row', {
    name: lendingCardName(card),
    now: card.priority_known ? lendingPriorityText(card.priority) : t('quota.lending.value.missing'),
    to: lendingPriorityText(card.suggested_priority),
  });
}

/** Which pool a card belongs to, for the configure-first list. */
export function findJoinCardPool(pools: LendingPool[], authIndex: string): LendingPool | undefined {
  return pools.find((pool) => pool.cards.some((card) => card.auth_index === authIndex));
}
