/**
 * Locks the managed-lending projections that decide what the operator sees and may press.
 *
 * The backend owns the state and the reason code; this suite pins the console's reading of them: an
 * absent field means "not managed", a halted provider is the entry's orange marker, the join button
 * appears only where it can act, and the configure-first list contains exactly the cards the write
 * request may name.
 */
import assert from 'node:assert/strict';
import test from 'node:test';
import type { TFunc } from '../web/src/i18n/index.tsx';
import type { LendingCard, LendingOverview, LendingPool } from '../web/src/types/quota.ts';
import {
  collectJoinCards,
  isHaltedState,
  isManagedState,
  joinButtonVisibility,
  joinRowText,
  managedErrorText,
  managedReasonText,
  managedStateLabel,
  managedStateOf,
  overviewManagedMarker,
} from '../web/src/pages/quota/managed/managedCopy.ts';

const NOW = Date.UTC(2026, 10, 27, 10, 0);

const t = ((key: string, params?: Record<string, unknown>) => (
  params
    ? `${key}(${Object.keys(params).map((name) => `${name}=${String(params[name])}`).join(',')})`
    : key
)) as TFunc;

function makeCard(overrides: Partial<LendingCard> & Pick<LendingCard, 'auth_index' | 'name'>): LendingCard {
  return {
    display_name: overrides.name,
    role: 'suggested',
    reason_codes: [],
    is_comparable: true,
    remaining_percent: 50,
    reset_at_ms: NOW + 4 * 86_400_000,
    reset_accuracy: 'exact',
    window_id: 'weekly',
    window_kind: 'weekly',
    observed_at_ms: NOW,
    fresh_until_ms: NOW + 7 * 86_400_000,
    priority: 0,
    priority_known: true,
    priority_is_default: true,
    can_edit_priority: true,
    suggested_priority: 0,
    needs_change: false,
    ...overrides,
  };
}

function makePool(cards: LendingCard[], overrides: Partial<LendingPool> = {}): LendingPool {
  return {
    id: 'codex:pro',
    provider: 'codex',
    plan_type: 'pro',
    plan_label: 'Pro',
    window_kind: 'weekly',
    state: 'advised',
    is_reference: false,
    is_balanced: false,
    needs_change_count: cards.filter((card) => card.needs_change === true).length,
    hold_count: cards.filter((card) => card.role === 'hold').length,
    reason_codes: [],
    cards,
    outside_cards: [],
    ...overrides,
  };
}

function makeOverview(pools: LendingPool[], overrides: Partial<LendingOverview> = {}): LendingOverview {
  return { generated_at_ms: NOW, pools, unpooled_count: 0, unpooled: [], ...overrides };
}

test('an absent managed state reads as not managed, and only a stated state counts as managed', () => {
  assert.equal(managedStateOf(makePool([])), 'not_managed');
  assert.equal(isManagedState('not_managed'), false);
  for (const state of ['running', 'idle', 'paused', 'failed'] as const) {
    assert.equal(isManagedState(state), true, state);
  }
  assert.equal(isHaltedState('paused'), true);
  assert.equal(isHaltedState('failed'), true);
  assert.equal(isHaltedState('running'), false);
  assert.equal(isHaltedState('idle'), false);
  assert.equal(managedStateLabel('not_managed', t), null);
  assert.equal(managedStateLabel('running', t), 'quota.lending.managed.state_running');
  assert.equal(managedStateLabel('failed', t), 'quota.lending.managed.state_failed');
});

test('the OAuth entry marks management only when something is managed, and turns orange for any halt', () => {
  assert.equal(overviewManagedMarker(null), null);
  assert.equal(overviewManagedMarker(makeOverview([])), null);
  assert.equal(overviewManagedMarker(makeOverview([makePool([])])), null);
  assert.equal(
    overviewManagedMarker(makeOverview([
      makePool([], { managed_state: 'running' }),
      makePool([], { id: 'codex:team', managed_state: 'idle' }),
    ])),
    'running',
  );
  assert.equal(
    overviewManagedMarker(makeOverview([
      makePool([], { managed_state: 'running' }),
      makePool([], { id: 'claude:max', provider: 'claude', managed_state: 'paused' }),
    ])),
    'paused',
  );
  assert.equal(overviewManagedMarker(makeOverview([makePool([], { managed_state: 'failed' })])), 'paused');
});

test('the join button follows the backend eligibility verdict', () => {
  assert.deepEqual(joinButtonVisibility([makePool([], { managed_eligible: true })]), { visibility: 'shown' });
  assert.deepEqual(
    joinButtonVisibility([makePool([], { managed_eligible: false, managed_eligibility_reason: 'no_long_window' })]),
    { visibility: 'disabled', reason: 'no_long_window' },
  );
  assert.deepEqual(
    joinButtonVisibility([makePool([], { managed_eligible: false, managed_eligibility_reason: 'no_pool' })]),
    { visibility: 'hidden', reason: 'no_pool' },
  );
  assert.deepEqual(
    joinButtonVisibility([makePool([], { managed_eligible: false })]),
    { visibility: 'disabled', reason: 'no_long_window' },
    'an ineligible provider without a stated reason still shows the disabled button',
  );
  assert.deepEqual(joinButtonVisibility([]), { visibility: 'hidden', reason: 'no_pool' });
  assert.deepEqual(
    joinButtonVisibility([makePool([])]),
    { visibility: 'shown' },
    'an old payload without the field reads as eligible; write_enabled already gates the button',
  );
});

test('the configure-first list names only cards that need a change and may be changed', () => {
  const pool = makePool([
    makeCard({ auth_index: 'change', name: 'change.json', display_name: 'ops@example', needs_change: true, priority: 0, suggested_priority: 10 }),
    makeCard({ auth_index: 'same', name: 'same.json', needs_change: false }),
    makeCard({ auth_index: 'cannot', name: 'cannot.json', needs_change: true, can_edit_priority: false, suggested_priority: 10 }),
    makeCard({
      auth_index: 'hold', name: 'hold.json', role: 'hold', reason_codes: ['reading_stale'],
      priority_known: false, priority_is_default: false, suggested_priority: undefined, needs_change: undefined,
    }),
    // A suggested card with no readable current priority. `NeedsChange` is only ever set when the
    // priority is known (internal/quota/lending.go sets it inside `if card.PriorityKnown`), so this
    // card could not carry `needs_change: true` on a real payload; raise the flag to prove the
    // console's own guard still refuses to name a number it cannot confirm (AC-20 / AC-21).
    makeCard({ auth_index: 'unknown', name: 'unknown.json', needs_change: true, priority_known: false, priority: undefined, suggested_priority: 20 }),
  ]);
  const cards = collectJoinCards([pool]);
  // F-1: each entry names its pool and the numbers the sheet shows; R-4: an unset, known priority
  // goes out as 0 rather than null, the number the reader sees.
  assert.deepEqual(cards, [
    { pool_id: 'codex:pro', auth_index: 'change', name: 'change.json', current_priority: 0, target_priority: 10 },
  ]);
  assert.equal(
    cards.some((card) => card.auth_index === 'unknown'),
    false,
    'a card whose current priority cannot be read is not named, so a null can never reach the request',
  );
});

test('a reason code is named in words, with reason_values carrying the numbers', () => {
  // F-4: the sentence is chosen from the stable code alone; the backend's free-text reason is no
  // longer an argument and is never appended, so every call here takes (code, values, switch, t).
  assert.equal(
    managedReasonText('manual_priority_change', undefined, true, t),
    'quota.lending.managed.reason.manual_priority_change',
  );
  assert.equal(
    managedReasonText('manual_priority_change', { card_name: 'codex-a.json', current_priority: 10, last_set_priority: 20 }, true, t),
    'quota.lending.managed.reason.manual_priority_change_card(name=codex-a.json,current=10,last=20)',
  );
  assert.equal(
    managedReasonText('operator_paused', undefined, true, t),
    'quota.lending.managed.reason.operator_paused',
    'the backend sentence is not appended to a known code',
  );
  assert.equal(managedReasonText('master_switch_off', undefined, false, t), 'quota.lending.managed.reason.master_switch_off');
  assert.equal(managedReasonText('master_switch_off', undefined, true, t), 'quota.lending.managed.reason.master_switch_off_was');
  assert.equal(managedReasonText('restart_unverified', undefined, true, t), 'quota.lending.managed.reason.restart_unverified');
  assert.equal(
    managedReasonText('daily_limit', { card_name: 'codex-b.json', daily_count: 3, daily_limit: 3 }, true, t),
    'quota.lending.managed.reason.daily_limit_card(name=codex-b.json,count=3,limit=3)',
  );
  assert.equal(
    managedReasonText('daily_limit', { card_name: 'codex-b.json', daily_count: 3 }, true, t),
    'quota.lending.managed.reason.daily_limit_card_no_limit(name=codex-b.json,count=3)',
    'a payload stored before the cap travelled with the pause names the count without inventing a limit',
  );
  assert.equal(
    managedReasonText('daily_limit', { card_name: 'codex-b.json' }, true, t),
    'quota.lending.managed.reason.daily_limit',
    'a payload without the count keeps the generic sentence instead of inventing 3',
  );
  assert.equal(
    managedReasonText('write_failed', { card_name: 'codex-a.json', error_code: 'readback_mismatch' }, true, t),
    'quota.lending.managed.reason.write_failed_card(name=codex-a.json)',
  );
  assert.equal(
    managedReasonText('write_failed', { card_name: 'codex-a.json', error_code: 'unknown' }, true, t),
    'quota.lending.managed.reason.write_failed_uncertain(name=codex-a.json)',
    'an unreadable outcome is not worded as a failed write',
  );
  assert.equal(
    managedReasonText('write_failed', { card_name: 'codex-a.json', error_code: 'refused' }, true, t),
    'quota.lending.managed.reason.write_failed_refused(name=codex-a.json)',
    'a CPA refusal is not the same sentence as a read-back mismatch',
  );
  assert.equal(
    managedReasonText('write_failed', { error_code: 'gateway_unavailable' }, true, t),
    'quota.lending.managed.reason.gateway_unavailable',
    'a connector outage says no card was changed, not one card failed',
  );
  assert.equal(
    managedReasonText('write_failed', { error_code: 'record_unavailable' }, true, t),
    'quota.lending.managed.reason.record_unavailable',
  );
  assert.equal(
    managedReasonText('write_failed', { error_code: 'internal_error' }, true, t),
    'quota.lending.managed.reason.write_failed_internal',
    'an internal error states its own whole sentence',
  );
  // `needs_review` is a batch result, not a reason code: the bar reaches its sentence through
  // `write_failed` and the closed error code, so a bare code of that name stays unnamed (O-2).
  assert.equal(
    managedReasonText('write_failed', { error_code: 'needs_review' }, true, t),
    'quota.lending.managed.reason.needs_review',
  );
  assert.equal(managedReasonText('needs_review', undefined, true, t), undefined);
  // F-14: without a card name each class still speaks its own sentence, only unnamed.
  for (const [code, key] of [
    ['unknown', 'quota.lending.managed.reason.write_failed_uncertain_anonymous'],
    ['refused', 'quota.lending.managed.reason.write_failed_refused_anonymous'],
    ['readback_mismatch', 'quota.lending.managed.reason.write_failed_card_anonymous'],
  ] as const) {
    assert.equal(managedReasonText('write_failed', { error_code: code }, true, t), key, `${code} without a card name`);
  }
  // F-4 / F-14: a code outside the closed set is never classified by guess, and the backend's own
  // sentence is never shown - the bar falls back to a generic line that names no class.
  for (const code of ['uncertain', 'batch_timeout', 'interrupted', 'timeout', 'record_failed', 'cpa_rejected']) {
    assert.equal(
      managedReasonText('write_failed', { card_name: 'codex-a.json', error_code: code }, true, t),
      'quota.lending.managed.reason.write_failed',
      `${code} is not in the closed set and must not be classified`,
    );
  }
  assert.equal(managedReasonText('write_failed', undefined, true, t), 'quota.lending.managed.reason.write_failed');
  assert.equal(managedReasonText('a_new_code', undefined, true, t), undefined);
  assert.equal(managedReasonText(undefined, undefined, true, t), undefined);
});

test('a refused call resolves to its own sentence', () => {
  assert.equal(managedErrorText('lending_env_forced', t), 'quota.lending.managed.env_forced');
  assert.equal(managedErrorText('lending_already_managed', t), 'quota.lending.managed.already_managed');
  assert.equal(managedErrorText('lending_batch_busy', t), 'quota.lending.managed.write_busy');
  assert.equal(managedErrorText('unknown_code', t), null);
});

test('a configure row shows the friendly name, the current number and the target', () => {
  const pool = makePool([
    makeCard({ auth_index: 'a', name: 'a.json', display_name: 'ops@example', priority: 0, suggested_priority: 10 }),
  ]);
  assert.equal(
    joinRowText(pool, 'a', t),
    'quota.lending.managed.configure_row(name=ops@example,now=0,to=10)',
  );
});
