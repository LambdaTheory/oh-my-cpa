/**
 * Locks the write path's pure decisions.
 *
 * The page must show "set from advice" only when the backend says a write is allowed and the
 * pool holds a card this console can write; the confirmation sheet must fold away everything it
 * will not send; and after a batch the page must move only the numbers the server read back.
 * None of that should need a browser to prove, so the conditions, the request body and the
 * post-write projection live in `lendingWriteModel.ts` and are asserted here.
 */
import assert from 'node:assert/strict';
import test from 'node:test';
import type { LendingCard, LendingOverview, LendingPool } from '../web/src/types/quota.ts';
import type { LendingWriteCardResult, LendingWriteResponse } from '../web/src/api/lendingWrite.ts';
import {
  applyOutcomeKind,
  buildApplyRequest,
  canApplyPool,
  cardsBehindRetry,
  isPoolManagedActive,
  mergeApplyIntoOverview,
  mergeRevertIntoOverview,
  retryableCards,
  skippedRewriteCards,
  writableCards,
  writeFailureShape,
} from '../web/src/pages/quota/apply/lendingWriteModel.ts';

const NOW = Date.UTC(2026, 10, 27, 12, 0);

function card(overrides: Partial<LendingCard> & Pick<LendingCard, 'auth_index' | 'name'>): LendingCard {
  return {
    display_name: overrides.name,
    role: 'suggested',
    reason_codes: [],
    is_comparable: true,
    remaining_percent: 50,
    reset_at_ms: NOW + 86_400_000,
    reset_accuracy: 'exact',
    window_id: 'weekly',
    window_kind: 'weekly',
    observed_at_ms: NOW,
    fresh_until_ms: NOW + 604_800_000,
    priority: 0,
    priority_known: true,
    priority_is_default: true,
    can_edit_priority: true,
    suggested_priority: 0,
    needs_change: false,
    ...overrides,
  };
}

function hold(overrides: Partial<LendingCard> & Pick<LendingCard, 'auth_index' | 'name'>): LendingCard {
  return card({
    role: 'hold',
    suggested_priority: undefined,
    needs_change: undefined,
    priority_known: false,
    priority: undefined,
    ...overrides,
  });
}

function pool(cards: LendingCard[], overrides: Partial<LendingPool> = {}): LendingPool {
  return {
    id: 'codex:pro',
    provider: 'codex',
    plan_type: 'pro',
    plan_label: 'Pro 200',
    window_kind: 'weekly',
    state: 'advised',
    is_reference: false,
    is_balanced: false,
    needs_change_count: cards.filter((entry) => entry.needs_change === true).length,
    hold_count: cards.filter((entry) => entry.role === 'hold').length,
    reason_codes: [],
    cards,
    outside_cards: [],
    ...overrides,
  };
}

const change = (authIndex: string, from = 0, to = -10) => card({
  auth_index: authIndex, name: `synthetic-${authIndex}`, tier: 2,
  priority: from, priority_is_default: false, suggested_priority: to, needs_change: true,
});

const keep = (authIndex: string, value = 0) => card({
  auth_index: authIndex, name: `synthetic-${authIndex}`, tier: 1,
  priority: value, priority_is_default: false, suggested_priority: value, needs_change: false,
});

function overview(pools: LendingPool[], overrides: Partial<LendingOverview> = {}): LendingOverview {
  return { generated_at_ms: NOW, pools, unpooled_count: 0, unpooled: [], ...overrides };
}

test('a pool offers "set from advice" only when the switch is on, it is advised and a writable card needs a change', () => {
  const one = pool([keep('a'), change('b')]);
  assert.equal(canApplyPool(one, true), true);
  assert.equal(canApplyPool(one, false), false);
  assert.equal(canApplyPool(one, undefined), false);

  assert.equal(canApplyPool(pool([keep('a'), keep('b')]), true), false);
  assert.equal(canApplyPool(pool([hold({ auth_index: 'h', name: 'synthetic-h' })], { state: 'no_advice' }), true), false);
  assert.equal(canApplyPool(pool([card({ auth_index: 'x', name: 'x', suggested_priority: -10, needs_change: true, can_edit_priority: false })]), true), false);
  assert.equal(canApplyPool(pool([card({ auth_index: 'x', name: 'x', priority_known: false, priority: undefined, suggested_priority: -10, needs_change: true })]), true), false);
});

test('managed hosting hides the manual control only while the loop may write', () => {
  const one = pool([keep('a'), change('b')]);
  assert.equal(isPoolManagedActive({ ...one, managed_state: 'running' }), true);
  assert.equal(isPoolManagedActive({ ...one, managed_state: 'idle' }), true);
  assert.equal(isPoolManagedActive({ ...one, managed_state: 'paused' }), false);
  assert.equal(isPoolManagedActive({ ...one, managed_state: 'failed' }), false);
  assert.equal(isPoolManagedActive({ ...one, managed_state: 'not_managed' }), false);
  assert.equal(isPoolManagedActive(one), false);
  assert.equal(canApplyPool({ ...one, managed_state: 'running' }, true), false);
  assert.equal(canApplyPool({ ...one, managed_state: 'paused' }, true), true);
  assert.equal(canApplyPool({ ...one, managed_state: 'failed' }, true), true);
});

test('the folded "not written" list keeps held and unreadable cards and drops the already-right ones', () => {
  const poolValue = pool([
    keep('a'),
    change('b'),
    hold({ auth_index: 'h1', name: 'synthetic-h1' }),
    card({ auth_index: 'h2', name: 'h2', priority_known: false, priority: undefined, suggested_priority: 5, needs_change: undefined }),
    card({ auth_index: 'h3', name: 'h3', suggested_priority: -10, needs_change: true, can_edit_priority: false }),
  ]);
  assert.deepEqual(skippedRewriteCards(poolValue).map((entry) => [entry.card.auth_index, entry.reason]), [
    ['h1', 'hold'],
    ['h2', 'unknown'],
    ['h3', 'cannot_edit'],
  ]);
  assert.deepEqual(skippedRewriteCards(pool([keep('a'), change('b')])), []);
});

test('the request carries the numbers the sheet showed, in page order, and nothing else', () => {
  const poolValue = pool([keep('a'), change('b', 0, -10), change('c', 5, -10)], {
    id: 'claude:max',
  });
  assert.deepEqual(buildApplyRequest(poolValue), {
    pool_id: 'claude:max',
    cards: [
      { auth_index: 'b', name: 'synthetic-b', current_priority: 0, target_priority: -10 },
      { auth_index: 'c', name: 'synthetic-c', current_priority: 5, target_priority: -10 },
    ],
  });
});

test('the result screen classifies by card outcome, not by the batch label', () => {
  const cardResult = (status: LendingWriteCardResult['status'], auth = status): LendingWriteCardResult => ({
    auth_index: auth, name: auth, status, old_priority: 0, target_priority: -10,
    new_priority: null, error_code: '', message: '',
  });
  const response = (result: LendingWriteResponse['result'], cards: LendingWriteCardResult[]): LendingWriteResponse => ({
    batch_id: 'b1', pool_id: 'codex:pro', provider: 'codex', source: 'manual', result,
    counts: {
      requested: cards.length,
      applied: cards.filter((card) => card.status === 'applied' || card.status === 'already_applied').length,
      failed: cards.filter((card) => card.status === 'refused' || card.status === 'readback_mismatch'
        || card.status === 'record_failed' || card.status === 'unknown').length,
      skipped: cards.filter((card) => card.status.startsWith('skipped_')).length,
      not_attempted: cards.filter((card) => card.status === 'not_attempted').length,
    },
    cards,
  });
  assert.equal(applyOutcomeKind(response('success', [cardResult('applied')])), 'success');
  assert.equal(applyOutcomeKind(response('partial', [
    cardResult('applied'), cardResult('refused'),
  ])), 'partial');
  assert.equal(applyOutcomeKind(response('partial', [cardResult('unknown')])), 'unknown');
  // The first card may have landed even though the batch reports nothing written, so an
  // uncertain card never reads as "nothing was written" (PRD 6.3, AC-33 v1.0.1).
  assert.equal(applyOutcomeKind(response('nothing_written', [cardResult('unknown')])), 'unknown');
  assert.equal(applyOutcomeKind(response('nothing_written', [cardResult('refused')])), 'nothing');
  assert.equal(applyOutcomeKind(response('nothing_written', [cardResult('skipped_not_eligible')])), 'skipped');
  assert.equal(applyOutcomeKind(response('needs_review', [cardResult('applied')])), 'needs_review');
  assert.equal(applyOutcomeKind(response('interrupted', [cardResult('applied')])), 'interrupted');
  // A pre-write skip is not a failure: one card in effect and the rest skipped still reads as
  // written, whatever the batch label says (PRD v1.0.2, Q-6).
  assert.equal(applyOutcomeKind(response('success', [
    cardResult('applied'), cardResult('skipped_changed'), cardResult('skipped_advice_changed'),
  ])), 'success');
});

test('a one-card retry counts the later cards it leaves untouched', () => {
  const cardResult = (auth: string, status: LendingWriteCardResult['status']): LendingWriteCardResult => ({
    auth_index: auth, name: auth, status, old_priority: 0, target_priority: -10,
    new_priority: null, error_code: '', message: '',
  });
  const response: LendingWriteResponse = {
    batch_id: 'b1', pool_id: 'codex:pro', provider: 'codex', source: 'manual', result: 'partial',
    counts: { requested: 4, applied: 1, failed: 1, skipped: 0, not_attempted: 2 },
    cards: [
      cardResult('a', 'applied'), cardResult('b', 'unknown'),
      cardResult('c', 'not_attempted'), cardResult('d', 'not_attempted'),
    ],
  };
  assert.equal(cardsBehindRetry(response, response.cards[1]), 2);
  assert.equal(cardsBehindRetry(response, response.cards[0]), 3);
  assert.equal(cardsBehindRetry({ ...response, cards: [cardResult('a', 'applied'), cardResult('b', 'unknown')] }, {
    ...response.cards[1],
  }), 0);
});

test('a retry re-sends only the cards whose write was attempted and failed', () => {
  const response: LendingWriteResponse = {
    batch_id: 'b1', pool_id: 'codex:pro', provider: 'codex', source: 'manual', result: 'partial',
    counts: { requested: 5, applied: 2, failed: 2, skipped: 1, not_attempted: 0 },
    cards: [
      { auth_index: 'a', name: 'a', status: 'applied', old_priority: 0, target_priority: 10, new_priority: 10, error_code: '', message: '' },
      { auth_index: 'a2', name: 'a2', status: 'already_applied', old_priority: 10, target_priority: 10, new_priority: 10, error_code: '', message: '' },
      { auth_index: 'b', name: 'b', status: 'refused', old_priority: 0, target_priority: 20, new_priority: null, error_code: '', message: '' },
      { auth_index: 'c', name: 'c', status: 'skipped_changed', old_priority: 0, target_priority: 30, new_priority: null, error_code: '', message: '' },
      { auth_index: 'd', name: 'd', status: 'readback_mismatch', old_priority: 0, target_priority: 40, new_priority: 0, error_code: '', message: '' },
      { auth_index: 'e', name: 'e', status: 'unknown', old_priority: 0, target_priority: 50, new_priority: null, error_code: '', message: '' },
    ],
  };
  assert.deepEqual(retryableCards(response).map((entry) => entry.auth_index), ['b', 'd', 'e']);
});

test('a retry that finds the number already set moves the held page and offers no undo', () => {
  const before = overview([pool([keep('a'), change('b')])]);
  const response: LendingWriteResponse = {
    batch_id: 'batch-1b', pool_id: 'codex:pro', provider: 'codex', source: 'manual', result: 'success',
    counts: { requested: 1, applied: 1, failed: 0, skipped: 0, not_attempted: 0 },
    cards: [
      { auth_index: 'b', name: 'synthetic-b', status: 'already_applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
    ],
    revert: null,
  };
  const target = mergeApplyIntoOverview(before, response)?.pools.find((entry) => entry.id === 'codex:pro');
  assert.equal(target?.cards.find((entry) => entry.auth_index === 'b')?.priority, -10);
  assert.equal(target?.cards.find((entry) => entry.auth_index === 'b')?.needs_change, false);
});

test('a completed batch moves only the read-back numbers and makes the revert bar appear', () => {
  const before = overview([
    pool([keep('a'), change('b')]),
    pool([keep('x')], { id: 'claude:max' }),
  ]);
  const response: LendingWriteResponse = {
    batch_id: 'batch-1', pool_id: 'codex:pro', provider: 'codex', source: 'manual', result: 'success',
    counts: { requested: 1, applied: 1, failed: 0, skipped: 0, not_attempted: 0 },
    cards: [
      { auth_index: 'b', name: 'synthetic-b', status: 'applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
    ],
    revert: { available: true, batch_id: 'batch-1', expires_at_ms: NOW + 604_800_000 },
  };
  const after = mergeApplyIntoOverview(before, response);
  const target = after?.pools.find((entry) => entry.id === 'codex:pro');
  assert.equal(target?.cards.find((entry) => entry.auth_index === 'b')?.priority, -10);
  assert.equal(target?.cards.find((entry) => entry.auth_index === 'b')?.needs_change, false);
  assert.equal(target?.needs_change_count, 0);
  assert.equal(target?.revert_batch_id, 'batch-1');
  assert.equal(target?.revert_available, true);
  assert.equal(after?.pools.find((entry) => entry.id === 'claude:max')?.revert_available, undefined);
});

test('a refused or skipped row keeps its old number and its set-it path', () => {
  const before = overview([pool([keep('a'), change('b')])]);
  const response: LendingWriteResponse = {
    batch_id: 'batch-2', pool_id: 'codex:pro', provider: 'codex', source: 'manual', result: 'nothing_written',
    reason_code: 'refused',
    counts: { requested: 1, applied: 0, failed: 1, skipped: 0, not_attempted: 0 },
    cards: [
      { auth_index: 'b', name: 'synthetic-b', status: 'refused', old_priority: 0, target_priority: -10, new_priority: null, error_code: '', message: '' },
    ],
  };
  assert.equal(mergeApplyIntoOverview(before, response), before);
});

test('a revert moves the restored numbers back and leaves the rest alone', () => {
  const before = overview([pool([keep('a'), change('b', -10, -10)], {
    revert_batch_id: 'batch-1', revert_available: true, revert_expires_at_ms: NOW + 1000,
  })]);
  const response: LendingWriteResponse = {
    batch_id: 'batch-3', revert_of_batch_id: 'batch-1', pool_id: 'codex:pro', provider: 'codex',
    source: 'manual', result: 'success',
    counts: { requested: 1, applied: 1, failed: 0, skipped: 0, not_attempted: 0 },
    cards: [
      { auth_index: 'b', name: 'synthetic-b', status: 'applied', old_priority: -10, target_priority: 0, new_priority: 0, error_code: '', message: '' },
    ],
  };
  const after = mergeRevertIntoOverview(before, response);
  const target = after?.pools[0];
  assert.equal(target?.cards.find((entry) => entry.auth_index === 'b')?.priority, 0);
  assert.equal(target?.needs_change_count, 1);
  assert.equal(mergeRevertIntoOverview(null, response), null);
});

test('each refusal code carries its own copy key and retry answer', () => {
  const cases: Array<[string, number, string, boolean]> = [
    ['write_busy', 503, 'quota.lending.apply.error.busy', true],
    ['lending_batch_busy', 409, 'quota.lending.apply.error.batch_busy', true],
    ['lending_disabled', 409, 'quota.lending.apply.error.disabled', false],
    ['lending_managed_active', 409, 'quota.lending.apply.error.managed_active', false],
    ['lending_record_failed', 500, 'quota.lending.apply.error.record_failed', true],
    ['revert_expired', 409, 'quota.lending.revert.expired', false],
    ['revert_not_allowed', 409, 'quota.lending.apply.error.batch_gone', false],
    ['lending_batch_not_found', 404, 'quota.lending.apply.error.batch_gone', false],
    ['invalid_request', 400, 'quota.lending.apply.error.invalid', false],
    ['', 0, 'quota.lending.apply.error.network', true],
    ['', 500, 'quota.lending.apply.error.unknown', true],
    ['unheard_of', 418, 'quota.lending.apply.error.unknown', true],
  ];
  for (const [code, status, key, canRetry] of cases) {
    assert.deepEqual(writeFailureShape(code, status), { code, messageKey: key, canRetry }, code || String(status));
  }
});

test('a null overview stays null for both folds', () => {
  const response: LendingWriteResponse = {
    batch_id: 'b', pool_id: 'codex:pro', provider: 'codex', source: 'manual', result: 'success',
    counts: { requested: 0, applied: 0, failed: 0, skipped: 0, not_attempted: 0 }, cards: [],
  };
  assert.equal(mergeApplyIntoOverview(null, response), null);
  assert.equal(mergeRevertIntoOverview(undefined, response), undefined);
});

test('writable cards are the ones a write may name', () => {
  const poolValue = pool([
    keep('a'),
    change('b'),
    hold({ auth_index: 'h', name: 'synthetic-h' }),
    card({ auth_index: 'u', name: 'u', priority_known: false, priority: undefined, suggested_priority: 5, needs_change: undefined }),
    card({ auth_index: 'n', name: 'n', suggested_priority: -10, needs_change: true, can_edit_priority: false }),
  ]);
  assert.deepEqual(writableCards(poolValue).map((entry) => entry.auth_index), ['b']);
});
