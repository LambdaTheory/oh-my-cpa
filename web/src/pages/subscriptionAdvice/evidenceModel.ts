/**
 * The "see the evidence" panel, as data.
 *
 * Every judgement the panel makes lives here rather than in the components, for the same reason
 * `gridModel.ts` sits apart from `ClassGrid.tsx`: the node logic runner loads `scripts/test-*.ts`
 * through `--experimental-strip-types`, which cannot load a `.tsx` module, so a rule written inside
 * a component could not be covered. This module imports only types, so the runner links it directly.
 *
 * Nothing here invents a reading. A figure the DTO does not carry stays `null` and the panel leaves
 * its cell blank rather than printing a zero the operator never supplied. "Measured", "estimated" and
 * "operator-entered" are never interchangeable: each number carries the one kind it came from, and a
 * value that is not known carries no kind at all.
 */
import type {
  AdviceCapacityRow,
  AdviceClassBlock,
  AdviceCycleRow,
  AdviceDemand,
  AdviceEconomicsRow,
  AdviceEvidenceKind,
  AdviceLowUseReason,
  AdviceTPSRow,
  AdviceUnderusedRow,
} from '../../types/subscriptionAdvice';

/** One value, rounded to the precision the reading can back: "12" or "12.5". */
export function formatFigure(value: number): string {
  const rounded = Math.round(value * 100) / 100;
  return Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(2);
}

export function formatPercent(value: number): string {
  return `${formatFigure(value)}%`;
}

/** The dictionary key of a number's provenance, so the panel can label it without new copy. */
export function evidenceLabelKey(kind: AdviceEvidenceKind): string {
  switch (kind) {
    case 'measured': return 'subscription_advice.measured';
    case 'estimated': return 'subscription_advice.estimated';
    default: return 'subscription_advice.operator';
  }
}

/* ------------------------------------------------------------------ cycles */

/**
 * One cycle's end-of-period reading. A cycle's topped count is a vendor reading - the card reached
 * 100% - so it is measured, never estimated (AC-56, AC-34). An estimate that a card will run dry is
 * a different line and does not belong to a past cycle.
 */
export interface CycleView {
  key: string;
  endsAtMS: number;
  usedPercent: number | null;
  /** Cards in the class that cycle, and among them those topped. */
  n: number;
  m: number;
  kind: 'measured';
}

/** Oldest cycle first, so "N of which M topped" reads as a trend. */
export function cycleViews(cycles: AdviceCycleRow[]): CycleView[] {
  return cycles
    .map((cycle, index) => ({
      key: `${cycle.ends_at_ms}-${cycle.period}-${index}`,
      endsAtMS: cycle.ends_at_ms,
      usedPercent: cycle.used_percent,
      n: cycle.topped?.n ?? 0,
      m: cycle.topped?.m ?? 0,
      kind: 'measured' as const,
    }))
    .sort((left, right) => left.endsAtMS - right.endsAtMS);
}

/* ---------------------------------------------------------------- capacity */

/**
 * The class's whole-window capacity, one line per card and window. A line is either an estimate
 * with its rounding error, or "no estimate" with the reason it could not be made (AC-7, AC-58).
 * The estimate is a reference number only; it never checks the operator's granted amount, whose unit
 * and period do not line up with it (5.1, 5.4).
 */
export interface CapacityLine {
  key: string;
  window: string;
  kind: 'estimated' | 'unknown';
  tokens: number | null;
  errorPercent: number | null;
  /** A reason code when the window cannot be estimated; empty otherwise. */
  reason: string;
  /**
   * The reason code translated into a user-facing category. The raw wire code never reaches the
   * panel: an operator reads "用量太少 / 窗口没有固定周期 / 读数过期 / 这家暂不支持" and not an
   * internal token such as `history_unavailable` (AC-7).
   */
  reasonKey: string;
}

/**
 * A capacity reason code as the operator sees it. These are the wire values the quota reader emits
 * (`internal/quota/capacity.go`): the four AC-7 categories plus the rest of the reader's vocabulary.
 * A code with no match, or an older `capacity_unknown`, falls back to the plain "估不出" so an
 * unknown code never leaks as text.
 */
const CAPACITY_REASON_KEY: Record<string, string> = {
  scope_unknown: 'quota.capacity_reason_scope_unknown',
  history_unavailable: 'quota.capacity_reason_history_unavailable',
  usage_unavailable: 'quota.capacity_reason_usage_unavailable',
  boundary_unknown: 'quota.capacity_reason_boundary_unknown',
  rolling_window: 'quota.capacity_reason_rolling_window',
  expired: 'quota.capacity_reason_expired',
  stale: 'quota.capacity_reason_stale',
  low_usage: 'quota.capacity_reason_low_usage',
  no_traffic: 'quota.capacity_reason_no_traffic',
  reset_mid_cycle: 'quota.capacity_reason_reset_mid_cycle',
  capacity_unknown: 'subscription_advice.capacity.no_estimate',
};

export function capacityReasonKey(reason: string): string {
  if (reason === '') return '';
  return CAPACITY_REASON_KEY[reason] ?? 'subscription_advice.capacity.no_estimate';
}

export function capacityLines(rows: AdviceCapacityRow[]): CapacityLine[] {
  return rows.map((row, index) => ({
    key: `${row.auth_index}-${row.window}-${index}`,
    window: row.window,
    kind: row.tokens === null ? 'unknown' : 'estimated',
    tokens: row.tokens,
    errorPercent: row.error_percent,
    reason: row.reason,
    reasonKey: capacityReasonKey(row.reason),
  }));
}

/* ------------------------------------------------------------------ demand */

/**
 * One line of the demand block. `need` and `gap` are estimated from how much was used; `held` folds
 * the operator's granted amounts by the quality factor, so it is operator-entered; `borrowed` is the
 * labour surplus planning may lean on, which is an estimate (AC-6, AC-46, AC-61).
 */
export interface DemandLine {
  key: 'need' | 'held' | 'borrowed' | 'gap';
  labelKey: string;
  amount: string | null;
  kind: AdviceEvidenceKind;
}

export interface DemandView {
  /** The gateway could not say which models the class serves, so demand reads "undetermined". */
  missingModels: boolean;
  lines: DemandLine[];
}

export function demandView(demand: AdviceDemand): DemandView {
  const missingModels = demand.missing_models === true;
  const lines: DemandLine[] = [
    {
      key: 'need',
      labelKey: 'subscription_advice.demand.need',
      amount: demand.need_weighted === null ? null : formatFigure(demand.need_weighted),
      kind: 'estimated',
    },
    {
      key: 'held',
      labelKey: 'subscription_advice.demand.held',
      amount: demand.held_weighted === null ? null : formatFigure(demand.held_weighted),
      kind: 'operator',
    },
  ];
  // Allowable cover is planning-only; labour has no surplus to borrow, so the line is absent there.
  if (demand.borrowed !== null) {
    lines.push({
      key: 'borrowed',
      labelKey: 'subscription_advice.demand.borrowed',
      amount: formatFigure(demand.borrowed),
      kind: 'estimated',
    });
  }
  lines.push({
    key: 'gap',
    labelKey: 'subscription_advice.demand.gap',
    amount: demand.gap === null ? null : formatFigure(demand.gap),
    kind: 'estimated',
  });
  return { missingModels, lines };
}

/* --------------------------------------------------------------- economics */

/**
 * The one official unit conversion this console recognises. Only Copilot publishes a rate
 * (1 AI credit = 0.01 USD); any other unit is left unconverted rather than guessed (5.4, AC-49).
 * The key must match exactly, so a plain "credit" never converts by accident.
 */
export const OFFICIAL_UNIT_TO_USD: Readonly<Record<string, number>> = {
  copilot_credit: 0.01,
  ai_credit: 0.01,
};

function grantToUsd(grant: number, unit: string): number | null {
  if (unit === 'usd') return grant;
  const rate = OFFICIAL_UNIT_TO_USD[unit];
  return rate === undefined ? null : grant * rate;
}

/**
 * How the class's granted units sit against each other.
 *
 * - `same`: every grant uses one unit, so ratios compare directly.
 * - `convertible`: the units differ but each has an official rate, so all fold to dollars.
 * - `mismatch`: some unit has no official conversion, so the cards are not ranked (AC-49).
 */
export type UnitVerdict = 'same' | 'convertible' | 'mismatch';

export function unitVerdict(units: string[]): UnitVerdict {
  const present = units.filter((unit) => unit !== '');
  const distinct = new Set(present);
  if (distinct.size <= 1) return 'same';
  return present.every((unit) => unit === 'usd' || OFFICIAL_UNIT_TO_USD[unit] !== undefined)
    ? 'convertible'
    : 'mismatch';
}

export interface TPSView {
  authIndex: string;
  model: string;
  tps: string;
  samples: number;
}

export function tpsViews(rows: AdviceTPSRow[]): TPSView[] {
  return rows.map((row) => ({
    authIndex: row.auth_index,
    model: row.model,
    tps: formatFigure(row.tps),
    samples: row.samples,
  }));
}

/** TPS grouped by card, so a card's line can show its own speed beside it (AC-50). */
export function tpsByCard(rows: AdviceTPSRow[]): Record<string, TPSView[]> {
  const grouped: Record<string, TPSView[]> = {};
  for (const view of tpsViews(rows)) {
    (grouped[view.authIndex] ??= []).push(view);
  }
  return grouped;
}

export interface EconomicsRowView {
  authIndex: string;
  /** Spend, formatted; `null` when unfilled. */
  price: string | null;
  /** The raw granted amount as the operator entered it; the comparison column is `effective`. */
  grant: string | null;
  /**
   * The granted amount after the quality factor (grant x quality), shown beside the raw balance so a
   * subjective factor never reads as a vendor number (AC-61). `null` when either input is unknown.
   */
  weightedGrant: string | null;
  grantUnit: string;
  grantPeriod: string;
  ratio: string | null;
  quality: string | null;
  effective: string | null;
  selected: boolean;
  /** Price or granted amount is missing: the row is blank, carries "fill prices" and does not rank. */
  needsPrice: boolean;
  tps: TPSView[];
}

export interface EconomicsView {
  rows: EconomicsRowView[];
  /** False when a grant unit has no official conversion, so the rows are shown but not ranked. */
  ranked: boolean;
  unitMismatch: boolean;
}

/**
 * The class's value-for-money table.
 *
 * Ratio = grant / price; effective = ratio * quality (D10 = B, quality defaults to 1). The sort is by
 * effective, highest first - which is exactly the operator's "is the cheaper, weaker card still worth
 * it" check: at quality 0.3 the two example cards tie, above 0.3 the strong-value card leads, below it
 * the other does (AC-49). A row missing its price or its grant is blank, carries the fill control and
 * sorts last; when a unit has no official conversion, nothing is ranked and the panel says so.
 *
 * TPS is grouped onto each row for display only. It is never read into ratio or effective, so speed
 * can never move the order (AC-50, D10).
 */
export function economicsView(rows: AdviceEconomicsRow[], tpsRows: AdviceTPSRow[] = []): EconomicsView {
  const verdict = unitVerdict(rows.map((row) => row.grant_unit));
  const ranked = verdict !== 'mismatch';
  const toDollars = verdict === 'convertible';

  const views: EconomicsRowView[] = rows.map((row) => {
    const needsPrice = row.price_usd === null || row.grant === null;
    const usable = !needsPrice;
    // When ranking across units, fold the grant to dollars so the ratio is on one footing; a single
    // unit needs no conversion and the vendor's own ratio stands.
    const grantForRatio = usable && toDollars ? grantToUsd(row.grant as number, row.grant_unit) : row.grant;
    const ratio = usable && grantForRatio !== null && row.price_usd !== null && row.price_usd > 0
      ? grantForRatio / row.price_usd
      : null;
    const quality = row.quality;
    const effective = ratio !== null && quality !== null ? ratio * quality : null;
    const weightedGrant = row.grant !== null && quality !== null ? row.grant * quality : null;
    return {
      authIndex: row.auth_index,
      price: row.price_usd === null ? null : formatFigure(row.price_usd),
      grant: row.grant === null ? null : formatFigure(row.grant),
      weightedGrant: weightedGrant === null ? null : formatFigure(weightedGrant),
      grantUnit: row.grant_unit,
      grantPeriod: row.grant_period,
      ratio: ratio === null ? null : formatFigure(ratio),
      quality: quality === null ? null : formatFigure(quality),
      effective: effective === null ? null : formatFigure(effective),
      selected: row.selected === true,
      needsPrice,
      tps: [],
    };
  });

  attachTps(views, tpsByCard(tpsRows));
  if (ranked) sortByEffective(views);
  return { rows: views, ranked, unitMismatch: verdict === 'mismatch' };
}

/** Copy each card's speed rows onto its economics row; cards with no sample keep an empty list. */
function attachTps(views: EconomicsRowView[], byCard: Record<string, TPSView[]>): void {
  for (const view of views) {
    view.tps = byCard[view.authIndex] ?? [];
  }
}

/**
 * Highest effective first; a row with no effective sorts after the ranked ones. Ties break by the
 * higher quality factor, then by card name, so the same input always yields the same order (AC-46).
 * Array.prototype.sort is stable, so equal keys keep their incoming order.
 */
function sortByEffective(views: EconomicsRowView[]): void {
  const key = (view: EconomicsRowView): number => (view.effective === null ? Number.NEGATIVE_INFINITY : Number(view.effective));
  const quality = (view: EconomicsRowView): number => (view.quality === null ? 0 : Number(view.quality));
  views.sort((left, right) => {
    const byEffective = key(right) - key(left);
    if (byEffective !== 0) return byEffective;
    const byQuality = quality(right) - quality(left);
    if (byQuality !== 0) return byQuality;
    return left.authIndex.localeCompare(right.authIndex);
  });
}

/* --------------------------------------------------------------- underused */

const LOW_USE_REASON_KEY: Record<AdviceLowUseReason, string> = {
  disabled: 'subscription_advice.underused.reason.disabled',
  exhausted: 'subscription_advice.underused.reason.exhausted',
  cooling: 'subscription_advice.underused.reason.cooling',
  failed: 'subscription_advice.underused.reason.failed',
  not_turned: 'subscription_advice.underused.reason.not_turned',
  not_called: 'subscription_advice.underused.reason.not_called',
  undetermined: 'subscription_advice.undetermined',
};

export function lowUseReasonKey(reason: AdviceLowUseReason): string {
  return LOW_USE_REASON_KEY[reason] ?? 'subscription_advice.undetermined';
}

/**
 * A lightly used card's row: the end-of-period percentages, one reason label and one data point.
 *
 * The reason is exactly one of seven, chosen by the backend's ordered rules (5.15). Only "not turned"
 * carries the lending link, and even then only when the DTO says so - the other reasons have no
 * departure button, and none of them recommends stopping (AC-57).
 */
export interface UnderusedView {
  authIndex: string;
  /** "6%, 4%": end-of-period used share over the last complete cycles. */
  usesText: string;
  reason: AdviceLowUseReason;
  reasonKey: string;
  detail: string;
  lendingLink: boolean;
}

export function underusedViews(rows: AdviceUnderusedRow[]): UnderusedView[] {
  return rows.map((row) => ({
    authIndex: row.auth_index,
    usesText: row.uses.map(formatPercent).join(', '),
    reason: row.reason,
    reasonKey: lowUseReasonKey(row.reason),
    detail: row.detail,
    lendingLink: row.reason === 'not_turned' && row.lending_link === true,
  }));
}

/* --------------------------------------------------------------- aggregate */

/** Everything the panel draws for one class, already judged and ordered. */
export interface EvidenceView {
  cycles: CycleView[];
  capacity: CapacityLine[];
  demand: DemandView;
  economics: EconomicsView;
  underused: UnderusedView[];
  updatedAtMS: number;
  validUntilMS: number;
}

export function buildEvidence(block: AdviceClassBlock): EvidenceView {
  const evidence = block.evidence;
  return {
    cycles: cycleViews(evidence.cycles),
    capacity: capacityLines(evidence.capacity),
    demand: demandView(evidence.demand),
    economics: economicsView(evidence.economics, evidence.tps),
    underused: underusedViews(evidence.underused),
    updatedAtMS: evidence.updated_at_ms,
    validUntilMS: evidence.valid_until_ms,
  };
}
