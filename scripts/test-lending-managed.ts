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
  isJoinDisabledByWindow,
  isManagedState,
  joinRowText,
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

test('join is disabled only when every card is held for lacking a long window', () => {
  const noWindow = () => makeCard({
    auth_index: 'a', name: 'a.json', role: 'hold', reason_codes: ['no_long_window'],
    priority_known: false, priority_is_default: false, suggested_priority: undefined, needs_change: undefined,
  });
  assert.equal(isJoinDisabledByWindow([makePool([noWindow()])]), true);
  assert.equal(isJoinDisabledByWindow([makePool([noWindow(), makeCard({ auth_index: 'b', name: 'b.json' })])]), false);
  assert.equal(
    isJoinDisabledByWindow([makePool([makeCard({
      auth_index: 'c', name: 'c.json', role: 'hold', reason_codes: ['no_long_window', 'reading_stale'],
      priority_known: false, priority_is_default: false, suggested_priority: undefined, needs_change: undefined,
    })])]),
    false,
    'a second reason means a later reading may make the card eligible',
  );
  assert.equal(isJoinDisabledByWindow([makePool([])]), false);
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
    makeCard({ auth_index: 'unknown', name: 'unknown.json', needs_change: true, priority_known: false, priority: undefined, suggested_priority: 20 }),
  ]);
  const cards = collectJoinCards([pool]);
  assert.deepEqual(cards, [
    { auth_index: 'change', name: 'change.json', current_priority: 0, target_priority: 10 },
    { auth_index: 'unknown', name: 'unknown.json', current_priority: null, target_priority: 20 },
  ]);
});

test('a reason code is named in words, with the backend reason kept as a supplement', () => {
  assert.equal(
    managedReasonText('manual_priority_change', '', t),
    'quota.lending.managed.reason.manual_priority_change',
  );
  assert.equal(
    managedReasonText('operator_paused', 'codex-a is 10', t),
    'quota.lending.managed.reason.operator_paused · codex-a is 10',
  );
  assert.equal(managedReasonText('a_new_code', 'backend sentence', t), 'backend sentence');
  assert.equal(managedReasonText(undefined, undefined, t), undefined);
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
