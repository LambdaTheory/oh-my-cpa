import type { TFunc } from '../../../i18n';
import type { LendingManagedState, LendingOverview, LendingPool } from '../../../types/quota';
import type { LendingManagedAdjustmentCard, LendingManagedCardRequest } from '../../../api/lendingManaged';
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
 * The reason codes the status bar states in words. `reason` from the backend is a supplement; a code
 * this console does not know yet falls back to that supplement rather than to nothing.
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
};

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
 * The pause or failure sentence, with the backend's own reason as the supplement it is specified to
 * be. The state's label already says "paused" or "error"; this answers "why".
 */
export function managedReasonText(reasonCode: string | undefined, reason: string | undefined, t: TFunc): string | undefined {
  const key = reasonCode ? MANAGED_REASON_KEYS[reasonCode] : undefined;
  if (key) {
    const stated = t(key);
    return reason && reason !== stated ? `${stated} · ${reason}` : stated;
  }
  return reason || undefined;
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

/**
 * The one case where "join" is refused before it is pressed: every card of the provider is held
 * back for the same reason, and no refresh can change that (PRD 6.2, antigravity).
 *
 * A card held for any other reason - a stale reading, a cooldown - may become eligible again, so it
 * does not disable the button.
 */
export function isJoinDisabledByWindow(pools: LendingPool[]): boolean {
  const cards = pools.flatMap((pool) => pool.cards);
  return cards.length > 0 && cards.every((card) => (
    card.role === 'hold'
    && card.reason_codes.length > 0
    && card.reason_codes.every((code) => code === 'no_long_window')
  ));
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
      && card.suggested_priority !== undefined
    ))
    .map((card) => ({
      auth_index: card.auth_index,
      name: card.name,
      current_priority: card.priority_known ? (card.priority ?? null) : null,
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
    from: lendingPriorityText(line.oldPriority ?? undefined),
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
