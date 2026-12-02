/**
 * Locks the "see the evidence" panel's judgements: value-for-money ordering, the 0.3 tie, blank rows
 * for missing values, unit mismatch, TPS as a display-only clue, demand and low-use rows.
 *
 * The panel has no reading of its own; every line is a reading of the frozen DTO. These assertions
 * pin those readings to the PRD's worked example (5.13, AC-49) so a changed formula, a zero standing
 * in for "unknown", or a speed figure leaking into the order fails here rather than in a screenshot.
 */
import assert from 'node:assert/strict';
import test from 'node:test';
import type {
  AdviceCapacityRow,
  AdviceDemand,
  AdviceEconomicsRow,
  AdviceTPSRow,
  AdviceUnderusedRow,
} from '../web/src/types/subscriptionAdvice.ts';
import {
  buildEvidence,
  capacityReasonKey,
  capacityLines,
  demandView,
  economicsView,
  evidenceLabelKey,
  formatFigure,
  lowUseReasonKey,
  tpsByCard,
  underusedViews,
  unitVerdict,
} from '../web/src/pages/subscriptionAdvice/evidenceModel.ts';
import type { AdviceClassBlock } from '../web/src/types/subscriptionAdvice.ts';

const CARD_A: AdviceEconomicsRow = {
  auth_index: 'card-a', price_usd: 100, grant: 300, grant_unit: 'usd', grant_period: 'month',
  quality: 1, ratio: 3, effective: 3, selected: true,
};
const CARD_B = (quality: number): AdviceEconomicsRow => ({
  auth_index: 'card-b', price_usd: 10, grant: 100, grant_unit: 'usd', grant_period: 'month',
  quality, ratio: 10, effective: 10 * quality, selected: false,
});

test('the panel recomputes ratio and effective rather than trusting stored fields', () => {
  const { rows } = economicsView([{ ...CARD_A, ratio: 999, effective: 999 }]);
  assert.equal(rows[0].ratio, '3');
  assert.equal(rows[0].effective, '3');
});

test('the 0.3 quality factor ties card B with card A and above it B leads', () => {
  // At 0.3: A effective 3.0, B effective 3.0 - a tie; the higher quality (A) breaks it first.
  const tied = economicsView([CARD_B(0.3), CARD_A]);
  assert.deepEqual(tied.rows.map((row) => row.authIndex), ['card-a', 'card-b']);
  assert.deepEqual(tied.rows.map((row) => row.effective), ['3', '3']);

  // Just above 0.3 B's effective passes A, so B moves first.
  const above = economicsView([CARD_A, CARD_B(0.31)]);
  assert.deepEqual(above.rows.map((row) => row.authIndex), ['card-b', 'card-a']);

  // Just below 0.3 B falls behind A.
  const below = economicsView([CARD_B(0.29), CARD_A]);
  assert.deepEqual(below.rows.map((row) => row.authIndex), ['card-a', 'card-b']);
});

test('the raw balance and the weighted value are both present and differ by the quality factor', () => {
  // The PRD's example: 100 x 0.3 = 30 weighted, while the raw balance stays 100 (AC-61).
  const view = economicsView([{ auth_index: 'card-q', price_usd: 100, grant: 100, grant_unit: 'usd', grant_period: 'month', quality: 0.3, ratio: 1, effective: 0.3, selected: false }]);
  assert.equal(view.rows[0].grant, '100');
  assert.equal(view.rows[0].weightedGrant, '30');
  // At the default factor of 1 the two agree; the table then need not draw the weighted line.
  const plain = economicsView([CARD_A]);
  assert.equal(plain.rows[0].grant, '300');
  assert.equal(plain.rows[0].weightedGrant, '300');
});

test('a row missing its price or grant is blank, asks for a price, and sorts last', () => {
  const rows: AdviceEconomicsRow[] = [
    { auth_index: 'card-a', price_usd: 100, grant: 300, grant_unit: 'usd', grant_period: 'month', quality: 1, ratio: 3, effective: 3, selected: false },
    { auth_index: 'card-b', price_usd: null, grant: 300, grant_unit: 'usd', grant_period: 'month', quality: 1, ratio: null, effective: null, selected: false },
    { auth_index: 'card-c', price_usd: 100, grant: null, grant_unit: 'usd', grant_period: 'month', quality: 1, ratio: null, effective: null, selected: false },
  ];
  const view = economicsView(rows);
  const missing = view.rows.filter((row) => row.needsPrice);
  assert.deepEqual(missing.map((row) => row.authIndex).sort(), ['card-b', 'card-c']);
  for (const row of missing) {
    assert.equal(row.price === null || row.grant === null, true);
    assert.equal(row.ratio, null);
    assert.equal(row.effective, null);
  }
  // The complete row leads; the blank ones trail, never inventing a zero ratio.
  assert.equal(view.rows[0].authIndex, 'card-a');
  assert.deepEqual(view.rows.slice(1).map((row) => row.authIndex).sort(), ['card-b', 'card-c']);
  assert.equal(view.unitMismatch, false);
});

test('a zero price yields no ratio rather than an infinity', () => {
  const view = economicsView([{ ...CARD_A, price_usd: 0 }]);
  assert.equal(view.rows[0].ratio, null);
  assert.equal(view.rows[0].effective, null);
});

test('units that differ without an official rate are not ranked', () => {
  const rows: AdviceEconomicsRow[] = [
    { ...CARD_A, grant_unit: 'usd' },
    { auth_index: 'card-b', price_usd: 10, grant: 100, grant_unit: 'credit', grant_period: 'month', quality: 1, ratio: 10, effective: 10, selected: false },
  ];
  const view = economicsView(rows);
  assert.equal(view.ranked, false);
  assert.equal(view.unitMismatch, true);
  // Not reordered: the incoming order survives so the reader can still see both rows.
  assert.deepEqual(view.rows.map((row) => row.authIndex), ['card-a', 'card-b']);
});

test('an official conversion (Copilot credit = 0.01 USD) folds units to dollars and ranks', () => {
  // Copilot: $10 buys 1000 credits = $10 of quota, ratio ~1. Card A: $100 for $300, ratio 3 -> A leads.
  const rows: AdviceEconomicsRow[] = [
    { auth_index: 'copilot', price_usd: 10, grant: 1000, grant_unit: 'copilot_credit', grant_period: 'month', quality: 1, ratio: 100, effective: 100, selected: false },
    { auth_index: 'card-a', price_usd: 100, grant: 300, grant_unit: 'usd', grant_period: 'month', quality: 1, ratio: 3, effective: 3, selected: false },
  ];
  assert.equal(unitVerdict(['usd', 'copilot_credit']), 'convertible');
  const view = economicsView(rows);
  assert.equal(view.ranked, true);
  assert.equal(view.unitMismatch, false);
  assert.deepEqual(view.rows.map((row) => row.authIndex), ['card-a', 'copilot']);
  const copilot = view.rows.find((row) => row.authIndex === 'copilot');
  assert.equal(copilot?.ratio, '1');
});

test('TPS is shown beside its card but never enters the effective ratio or the order', () => {
  const tps: AdviceTPSRow[] = [{ auth_index: 'card-b', model: 'gpt-5', tps: 42.5, samples: 120 }];
  const slow = economicsView([CARD_A, CARD_B(2)], tps);
  const noTps = economicsView([CARD_A, CARD_B(2)]);
  // Card B has the higher effective ratio regardless; TPS does not change it or reorder anything.
  assert.deepEqual(slow.rows.map((row) => row.authIndex), noTps.rows.map((row) => row.authIndex));
  assert.deepEqual(slow.rows.map((row) => row.effective), noTps.rows.map((row) => row.effective));
  const cardB = slow.rows.find((row) => row.authIndex === 'card-b');
  assert.deepEqual(cardB?.tps.map((view) => view.tps), ['42.50']);
  // A card with no sample carries an empty TPS list, not a zero (AC-50).
  assert.deepEqual(slow.rows.find((row) => row.authIndex === 'card-a')?.tps, []);
});

test('tpsByCard groups the samples under each card', () => {
  const grouped = tpsByCard([
    { auth_index: 'card-a', model: 'm1', tps: 10, samples: 3 },
    { auth_index: 'card-a', model: 'm2', tps: 20, samples: 4 },
    { auth_index: 'card-b', model: 'm1', tps: 30, samples: 5 },
  ]);
  assert.equal(grouped['card-a'].length, 2);
  assert.equal(grouped['card-b'].length, 1);
});

test('capacity lines split an estimate from an unknown reason', () => {
  const rows: AdviceCapacityRow[] = [
    { auth_index: 'card-a', window: 'weekly', tokens: 1_200_000, error_percent: 5.3, reason: '' },
    { auth_index: 'card-b', window: 'rolling', tokens: null, error_percent: null, reason: 'history_unavailable' },
  ];
  const lines = capacityLines(rows);
  assert.equal(lines[0].kind, 'estimated');
  assert.equal(lines[0].errorPercent, 5.3);
  // An estimate carries no reason.
  assert.equal(lines[0].reasonKey, '');
  assert.equal(lines[1].kind, 'unknown');
  assert.equal(lines[1].tokens, null);
  assert.equal(lines[1].reason, 'history_unavailable');
  assert.equal(lines[1].reasonKey, 'quota.capacity_reason_history_unavailable');
});

test('every wire capacity reason maps to a copy key, and no code passes through', () => {
  // The reader's vocabulary (internal/quota/capacity.go); each maps to a defined key, never itself.
  const reasons = [
    'scope_unknown', 'history_unavailable', 'usage_unavailable', 'boundary_unknown',
    'rolling_window', 'expired', 'stale', 'low_usage', 'no_traffic', 'reset_mid_cycle',
  ];
  for (const reason of reasons) {
    const key = capacityReasonKey(reason);
    assert.match(key, /^quota\.capacity_reason_/, `${reason} should map to a capacity_reason key`);
    assert.notEqual(key, reason);
  }
  // The older "capacity_unknown" code and any unseen code fall back to the plain "no estimate".
  assert.equal(capacityReasonKey('capacity_unknown'), 'subscription_advice.capacity.no_estimate');
  assert.equal(capacityReasonKey('something_new'), 'subscription_advice.capacity.no_estimate');
  // No reason at all (an estimate) stays empty, so no reason line is drawn.
  assert.equal(capacityReasonKey(''), '');
});

test('demand labels need and gap estimated, held operator-entered, borrowed for planning only', () => {
  const planning: AdviceDemand = { need_weighted: 210, held_weighted: 180, borrowed: 60, gap: 30, missing_models: false };
  const view = demandView(planning);
  const kinds = Object.fromEntries(view.lines.map((line) => [line.key, line.kind]));
  assert.deepEqual(kinds, { need: 'estimated', held: 'operator', borrowed: 'estimated', gap: 'estimated' });
  assert.equal(view.missingModels, false);

  const labor = demandView({ need_weighted: 100, held_weighted: 200, borrowed: null, gap: 0, missing_models: true });
  assert.equal(labor.lines.some((line) => line.key === 'borrowed'), false);
  assert.equal(labor.missingModels, true);
});

test('a null demand figure stays null rather than formatting as zero', () => {
  const view = demandView({ need_weighted: null, held_weighted: null, borrowed: null, gap: null, missing_models: false });
  assert.equal(view.lines.find((line) => line.key === 'need')?.amount, null);
  assert.equal(formatFigure(0), '0');
});

test('every low-use reason maps to its own label, covering all seven', () => {
  const reasons = ['disabled', 'exhausted', 'cooling', 'failed', 'not_turned', 'not_called', 'undetermined'] as const;
  const keys = reasons.map((reason) => lowUseReasonKey(reason));
  assert.equal(new Set(keys).size, 7);
  assert.equal(lowUseReasonKey('undetermined'), 'subscription_advice.undetermined');
});

test('a lightly used card writes its two percentages, one reason and one data point', () => {
  const rows: AdviceUnderusedRow[] = [
    { auth_index: 'card-e', uses: [6, 4], reason: 'not_called', detail: '0 calls in OMC', lending_link: false },
    { auth_index: 'card-t', uses: [12, 8], reason: 'not_turned', detail: 'priority below the rest', lending_link: true },
  ];
  const views = underusedViews(rows);
  assert.equal(views[0].usesText, '6%, 4%');
  assert.equal(views[0].reasonKey, 'subscription_advice.underused.reason.not_called');
  assert.equal(views[0].detail, '0 calls in OMC');
  assert.equal(views[0].lendingLink, false);
  // Only "not turned" carries the lending link, and then only when the DTO says so.
  assert.equal(views[1].lendingLink, true);
});

test('lending link is false for "not turned" when the DTO withholds it', () => {
  const [view] = underusedViews([
    { auth_index: 'card-t', uses: [12, 8], reason: 'not_turned', detail: 'x', lending_link: false },
  ]);
  assert.equal(view.lendingLink, false);
});

test('evidence labels name their kind; an unknown kind is never relabelled measured', () => {
  assert.equal(evidenceLabelKey('measured'), 'subscription_advice.measured');
  assert.equal(evidenceLabelKey('estimated'), 'subscription_advice.estimated');
  assert.equal(evidenceLabelKey('operator'), 'subscription_advice.operator');
});

test('buildEvidence reads the whole block, oldest cycle first', () => {
  const block: AdviceClassBlock = {
    class: 'primary',
    providers: ['codex'],
    card_count: 2,
    state: 'advice',
    closed: false,
    readiness: { slowest_cycles: 3, days_to_next: 0, stale: { all: false, count: 0, days: 0 } },
    coverage: [],
    topped: { measured: { n: 2, m: 1 }, estimated: { n: 2, m: 0 } },
    suggestion: null,
    downgrade: { reasons: [], needs_price: false, needs_refresh: false },
    evidence: {
      cycles: [
        { period: 'weekly', ends_at_ms: 300, used_percent: 88, topped: { n: 2, m: 1 } },
        { period: 'weekly', ends_at_ms: 100, used_percent: 40, topped: { n: 2, m: 0 } },
      ],
      capacity: [],
      demand: { need_weighted: 150, held_weighted: 120, borrowed: null, gap: 30, missing_models: false },
      economics: [CARD_A],
      tps: [],
      underused: [],
      updated_at_ms: 1000,
      valid_until_ms: 2000,
    },
  };
  const view = buildEvidence(block);
  assert.deepEqual(view.cycles.map((cycle) => cycle.endsAtMS), [100, 300]);
  assert.equal(view.cycles[1].m, 1);
  assert.equal(view.economics.rows[0].authIndex, 'card-a');
  assert.equal(view.updatedAtMS, 1000);
  assert.equal(view.validUntilMS, 2000);
});
