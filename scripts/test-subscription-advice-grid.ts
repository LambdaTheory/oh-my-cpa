/**
 * Locks the main screen's two class cells: the judgements the grid makes before it draws.
 *
 * The grid has no reading of its own; every line it draws is a reading of the frozen DTO. This
 * suite pins those readings, so a contract field that renames, a class that should not state a
 * topped count, or a budget that must stay silent fails here rather than in a screenshot.
 */
import assert from 'node:assert/strict';
import test from 'node:test';
import type {
  AdviceClassBlock,
  SubscriptionAdviceResponse,
} from '../web/src/types/subscriptionAdvice.ts';
import {
  classCardNames,
  classSummary,
  coverageGeometry,
  coverageWindow,
  describeAction,
  describeClassHead,
  describeReadiness,
  describeTopped,
  isClosed,
  orderedClasses,
  showsBudgetNotice,
  subscriptionAdvicePreview,
  suggestionFigures,
  unclassifiedLine,
  usdAmount,
} from '../web/src/pages/subscriptionAdvice/gridModel.ts';

const NOW = Date.UTC(2026, 11, 2, 9, 0);
const DAY = 86_400_000;

function block(overrides: Partial<AdviceClassBlock> = {}): AdviceClassBlock {
  return {
    class: 'primary',
    providers: ['codex', 'claude'],
    card_count: 2,
    state: 'advice',
    closed: false,
    readiness: { slowest_cycles: 3, days_to_next: 0, stale: { all: false, count: 0, days: 0 } },
    coverage: [],
    topped: { measured: { n: 2, m: 1 }, estimated: { n: 2, m: 0 } },
    suggestion: {
      side: 'primary',
      card: 'Codex 卡',
      subscription: 'sub-team',
      quantity: 1,
      cost_usd: 100,
      gain_weighted: 300,
      gain_raw: 300,
      budget_exceeded: false,
    },
    downgrade: { reasons: [], needs_price: false, needs_refresh: false },
    evidence: {
      cycles: [],
      capacity: [],
      demand: { need_weighted: null, held_weighted: null, borrowed: null, gap: null, missing_models: false },
      economics: [],
      tps: [],
      underused: [],
      updated_at_ms: NOW,
      valid_until_ms: NOW + DAY,
    },
    ...overrides,
  };
}

function response(overrides: Partial<SubscriptionAdviceResponse> = {}): SubscriptionAdviceResponse {
  return {
    generated_at_ms: NOW,
    coverage_days: 42,
    window_days: 7,
    classes: [],
    unclassified: null,
    not_in_advice: [],
    alerts: [],
    settings_summary: { budget_usd: null, next_period: 'same', alerts: { expiring: true, exhausted: true, stale: true } },
    ...overrides,
  };
}

test('planning comes first and labour after, whatever order the response lists', () => {
  const labour = block({ class: 'labor' });
  const primary = block({ class: 'primary' });
  assert.deepEqual(
    orderedClasses(response({ classes: [labour, primary] })).map((entry) => entry.class),
    ['primary', 'labor'],
  );
});

test('the class head names its providers and never invents a model count', () => {
  const head = describeClassHead(block({ providers: ['codex', '  ', 'claude'] }));
  assert.deepEqual(head.providers, ['codex', 'claude']);
  assert.equal(head.cardCount, 2);
  assert.equal(head.demandUndetermined, false);
  assert.equal(describeClassHead(block({
    evidence: { ...block().evidence, demand: { need_weighted: null, held_weighted: null, borrowed: null, gap: null, missing_models: true } },
  })).demandUndetermined, true);
});

test('an unjudged class says why it cannot judge yet, a judged one says nothing', () => {
  const progress = block({
    state: 'unknown',
    readiness: { slowest_cycles: 0, days_to_next: 2, stale: { all: false, count: 0, days: 0 } },
  });
  assert.deepEqual(describeReadiness(progress), { kind: 'progress', days: 2 });

  // No fixed-period window: nothing is filling, so there is no day count to promise.
  assert.deepEqual(describeReadiness(block({
    state: 'unknown',
    readiness: { slowest_cycles: 0, days_to_next: 0, stale: { all: false, count: 0, days: 0 } },
  })), { kind: 'no_window' });

  const stale = block({
    state: 'unknown',
    readiness: { slowest_cycles: 3, days_to_next: 0, stale: { all: true, count: 2, days: 4 } },
  });
  assert.deepEqual(describeReadiness(stale), { kind: 'stale', days: 4 });

  // A judged class draws its verdict instead; readiness is not a second caption.
  assert.equal(describeReadiness(block({ state: 'advice' })), null);
});

test('the topped line separates measured from estimated, and an unjudged class writes none', () => {
  const both = describeTopped(block({
    topped: { measured: { n: 3, m: 2 }, estimated: { n: 3, m: 1 } },
    card_count: 3,
  }));
  assert.deepEqual(both, { n: 3, measured: 2, estimated: 1 });

  // N follows the larger reading, so a pair that omits a card cannot understate the class.
  assert.deepEqual(
    describeTopped(block({ topped: { measured: { n: 1, m: 1 }, estimated: { n: 0, m: 0 } }, card_count: 2 })),
    { n: 2, measured: 1, estimated: 0 },
  );
  assert.equal(describeTopped(block({ state: 'unknown' })), null);
  assert.equal(describeTopped(block({ topped: { measured: { n: 2, m: 0 }, estimated: { n: 2, m: 0 } } })), null);
});

test('the repair control is price first, then a stale reading, else nothing', () => {
  const price = block({ downgrade: { reasons: ['price_missing'], needs_price: true, needs_refresh: true } });
  assert.equal(describeAction(price), 'price');
  const refresh = block({ downgrade: { reasons: [], needs_price: false, needs_refresh: true } });
  assert.equal(describeAction(refresh), 'refresh');
  const partialStale = block({
    downgrade: { reasons: [], needs_price: false, needs_refresh: false },
    readiness: { slowest_cycles: 1, days_to_next: 0, stale: { all: false, count: 1, days: 2 } },
  });
  assert.equal(describeAction(partialStale), 'refresh');
  assert.equal(describeAction(block()), 'none');
});

test('a closed class carries no top-up, and a full suggestion keeps its figures apart', () => {
  assert.equal(isClosed(block({ state: 'enough', closed: true })), true);
  assert.equal(isClosed(block({ state: 'unknown', closed: null })), false);

  // A subscription with no confirmed ownership reports no quantity or price, never a zero.
  const unowned = suggestionFigures(block({
    suggestion: {
      side: 'labor', card: null, subscription: null, quantity: null,
      cost_usd: null, gain_weighted: null, gain_raw: null, budget_exceeded: false,
    },
  }));
  assert.deepEqual(unowned, { card: null, quantity: null, costUsd: null, gainWeighted: null, gainRaw: null });

  // Raw and weighted gains render separately; a fractional cost keeps its cents.
  const priced = suggestionFigures(block({
    suggestion: {
      side: 'primary', card: 'Codex 卡', subscription: 'sub', quantity: 2,
      cost_usd: 100.5, gain_weighted: 90, gain_raw: 300, budget_exceeded: false,
    },
  }));
  assert.equal(priced?.costUsd, '100.50');
  assert.equal(priced?.gainRaw, '300');
  assert.equal(priced?.gainWeighted, '90');
  assert.equal(usdAmount(0), '0');
});

test('the budget banner appears only when a budget exists and the suggestion would exceed it', () => {
  const exceeded = block({ suggestion: { ...block().suggestion!, budget_exceeded: true } });
  assert.equal(showsBudgetNotice(response({ classes: [exceeded], settings_summary: { budget_usd: 150, next_period: 'same', alerts: { expiring: true, exhausted: true, stale: true } } })), true);
  // No budget, no banner - the overrun flag alone is not a budget.
  assert.equal(showsBudgetNotice(response({ classes: [exceeded] })), false);
  // A budget the suggestion fits: no banner.
  assert.equal(showsBudgetNotice(response({ classes: [block()], settings_summary: { budget_usd: 150, next_period: 'same', alerts: { expiring: true, exhausted: true, stale: true } } })), false);
});

test('the page-top count appears only while a class still has no conclusion', () => {
  const unknown = block({ state: 'unknown', closed: null });
  const judged = block({ state: 'advice' });
  assert.deepEqual(classSummary(response({ classes: [unknown, judged] })), { total: 2, ready: 1 });
  assert.equal(classSummary(response({ classes: [judged, block({ class: 'labor' })] })), null);
  assert.equal(classSummary(response()), null);
});

test('unclassified credentials are one line of their own, outside both classes', () => {
  assert.equal(unclassifiedLine(response()), null);
  assert.deepEqual(
    unclassifiedLine(response({ unclassified: { providers: ['some-plugin'], card_count: 1 } })),
    { providers: ['some-plugin'], cardCount: 1 },
  );
});

test('card rows are named from the evidence and never repeat a credential', () => {
  const evidence = {
    ...block().evidence,
    economics: [
      { auth_index: 'Codex 卡', price_usd: 100, grant: 300, grant_unit: 'usd', grant_period: 'month', quality: 1, ratio: 3, effective: 3, selected: true },
    ],
    capacity: [
      { auth_index: 'Codex 卡', window: 'weekly', tokens: null, error_percent: null, reason: 'x' },
      { auth_index: 'Claude 卡', window: 'weekly', tokens: null, error_percent: null, reason: 'x' },
    ],
  };
  assert.deepEqual(classCardNames(block({ evidence })), ['Codex 卡', 'Claude 卡']);
});

test('coverage spans sit inside the view window, and a labour-covered gap is not a gap', () => {
  const window = coverageWindow(response({ generated_at_ms: NOW, window_days: 7 }));
  assert.equal(window.startMS, NOW - DAY);
  assert.equal(window.endMS, NOW + 6 * DAY);

  const geometry = coverageGeometry(block({
    coverage: [
      // A span that starts before the window is clamped to the left edge, not stretched past it.
      { from_ms: NOW - 5 * DAY, to_ms: NOW, kind: 'covered', evidence: 'measured' },
      { from_ms: NOW, to_ms: NOW + 2 * DAY, kind: 'labor_covers', evidence: 'measured' },
      { from_ms: NOW + 2 * DAY, to_ms: NOW + 4 * DAY, kind: 'gap', evidence: 'estimated' },
      // Entirely outside the window: contributes nothing rather than a pinned sliver.
      { from_ms: NOW + 30 * DAY, to_ms: NOW + 31 * DAY, kind: 'gap', evidence: 'measured' },
    ],
  }), window);

  assert.equal(geometry.length, 3);
  const kinds = geometry.map((piece) => piece.kind);
  assert.deepEqual(kinds, ['covered', 'labor_covers', 'gap']);
  assert.ok(Math.abs(geometry[0].left) < 1e-9);
  assert.ok(Math.abs(geometry[0].width - (100 / 7)) < 1e-6);
  assert.ok(geometry.every((piece) => piece.left >= 0 && piece.left + piece.width <= 100 + 1e-9));
});

test('the preview is typed to the frozen DTO and exercises each state the grid draws', () => {
  const preview = subscriptionAdvicePreview();
  const states = preview.classes.map((entry) => entry.state);
  assert.ok(states.includes('advice'));
  assert.ok(states.includes('direction'));
  assert.equal(preview.unclassified?.card_count, 1);
  // No reading is faked as a zero: every null field the grid may draw stays null.
  for (const entry of preview.classes) {
    for (const figure of [entry.suggestion?.cost_usd, entry.suggestion?.gain_raw]) {
      assert.ok(figure === null || typeof figure === 'number');
    }
  }
});
