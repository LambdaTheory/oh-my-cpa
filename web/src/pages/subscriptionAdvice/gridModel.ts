/**
 * The main screen's two class cells, as data.
 *
 * Every judgement the grid makes lives here rather than in the components: which class comes
 * first, whether a cell states a topped count, which control its state carries, and where each
 * coverage span sits on the shared track. Node runs `scripts/test-*.ts` through
 * `--experimental-strip-types`, which cannot load a `.tsx` module, so a judgement written inside
 * `ClassGrid.tsx` could not be covered - the same reason `pages/quota/lendingAdvice.ts` sits apart
 * from `LendingAdviceView.tsx`.
 *
 * Nothing here invents a reading. A field the DTO does not carry (a card's remaining share, the
 * model count behind demand) produces no line rather than a zero; `null` stays "we do not know".
 */
import type {
  AdviceClassBlock,
  SubscriptionAdviceResponse,
} from '../../types/subscriptionAdvice';

/** A copy key plus its values; the components resolve it with `useT`. */
export interface CopyToken {
  key: string;
  vars?: Record<string, string | number>;
}

const DAY_MS = 86_400_000;
/** The class order on screen: planning first, labour after (AC-43). */
export const CLASS_ORDER = ['primary', 'labor'] as const;

/** "12" / "12.5", so a dollar figure never carries noise the reading cannot back. */
export function usdAmount(value: number): string {
  const rounded = Math.round(value * 100) / 100;
  return Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(2);
}

/** Planning first, labour second; an unknown class value is dropped rather than guessed. */
export function orderedClasses(response: SubscriptionAdviceResponse): AdviceClassBlock[] {
  return CLASS_ORDER
    .map((name) => response.classes.find((block) => block.class === name))
    .filter((block): block is AdviceClassBlock => block !== undefined);
}

/**
 * The class head: the providers that supply it, the card count, and - when the model list could
 * not be read - "undetermined". The DTO has no model count, so that line cannot be drawn yet.
 */
export interface ClassHead {
  providers: string[];
  cardCount: number;
  demandUndetermined: boolean;
}

export function describeClassHead(block: AdviceClassBlock): ClassHead {
  return {
    providers: block.providers.filter((provider) => provider.trim() !== ''),
    cardCount: block.card_count,
    demandUndetermined: block.evidence.demand.missing_models === true,
  };
}

/** What a class that is not judged yet says instead of a verdict. */
export type ReadinessView =
  | { kind: 'stale'; days: number }
  | { kind: 'progress'; days: number }
  | { kind: 'no_window' };

/**
 * The "not enough" reading of an unjudged class (AC-8, AC-9): readings stopped, the slowest card
 * has not yet completed a cycle, or no fixed-period window was found. Only an unknown class
 * renders it; a judged class states its verdict instead.
 */
export function describeReadiness(block: AdviceClassBlock): ReadinessView | null {
  if (block.state !== 'unknown') return null;
  const { stale, slowest_cycles: cycles, days_to_next: daysToNext } = block.readiness;
  if (stale?.all) return { kind: 'stale', days: stale.days };
  // A class with cards but no fixed-period window cannot count cycles at all.
  if (block.card_count === 0) return null;
  if (cycles < 1) {
    // A positive "next threshold" is a cycle still filling; zero is the absence of a window.
    return daysToNext > 0 ? { kind: 'progress', days: daysToNext } : { kind: 'no_window' };
  }
  return null;
}

/** AC-9: the partial-stale class keeps its direction but offers the refresh control. */
export function staleCards(block: AdviceClassBlock): number {
  const stale = block.readiness.stale;
  return stale && !stale.all ? stale.count : 0;
}

/**
 * The line between the coverage bar and the card rows: "N of which M topped", measured and
 * estimated written apart (AC-56). A class with no verdict writes nothing.
 */
export interface ToppedLine {
  n: number;
  measured: number;
  estimated: number;
}

export function describeTopped(block: AdviceClassBlock): ToppedLine | null {
  if (block.state === 'unknown') return null;
  const measured = block.topped?.measured?.m ?? 0;
  const estimated = block.topped?.estimated?.m ?? 0;
  if (measured <= 0 && estimated <= 0) return null;
  const n = Math.max(
    block.topped?.measured?.n ?? 0,
    block.topped?.estimated?.n ?? 0,
    block.card_count,
  );
  return { n, measured: Math.min(measured, n), estimated: Math.min(estimated, n) };
}

/** The control a cell's state carries, if any. */
export type CellAction = 'price' | 'refresh' | 'none';

/**
 * Which control the cell offers. A price gap and a stale reading are both repair paths, and the
 * row states no reason beside them (AC-47); with neither gap the cell has no button.
 */
export function describeAction(block: AdviceClassBlock): CellAction {
  if (block.downgrade.needs_price) return 'price';
  if (block.downgrade.needs_refresh || staleCards(block) > 0) return 'refresh';
  return 'none';
}

/** How many more days a "direction" cell wants before it can complete a second cycle. */
export function cycleShortDays(block: AdviceClassBlock): number | null {
  if (block.state !== 'direction') return null;
  const { slowest_cycles: cycles, days_to_next: daysToNext } = block.readiness;
  if (cycles < 2 && daysToNext > 0) return daysToNext;
  return null;
}

/** True when a judged class is closed, so no top-up block is drawn (AC-46, AC-52). */
export function isClosed(block: AdviceClassBlock): boolean {
  return block.state !== 'unknown' && block.closed === true;
}

/**
 * The full suggestion's numbers, formatted for the row. Missing figures are omitted rather than
 * printed as zero: a subscription whose ownership is unconfirmed reports no quantity or cost.
 */
export interface SuggestionFigures {
  card: string | null;
  quantity: number | null;
  costUsd: string | null;
  gainWeighted: string | null;
  gainRaw: string | null;
}

export function suggestionFigures(block: AdviceClassBlock): SuggestionFigures | null {
  const suggestion = block.suggestion;
  if (!suggestion) return null;
  return {
    card: suggestion.card && suggestion.card.trim() !== '' ? suggestion.card : null,
    quantity: suggestion.quantity !== null && suggestion.quantity > 0 ? suggestion.quantity : null,
    costUsd: suggestion.cost_usd === null ? null : usdAmount(suggestion.cost_usd),
    gainWeighted: suggestion.gain_weighted === null ? null : usdAmount(suggestion.gain_weighted),
    gainRaw: suggestion.gain_raw === null ? null : usdAmount(suggestion.gain_raw),
  };
}

/** The side a top-up names; null when the class states no side. */
export function topupSide(block: AdviceClassBlock): 'primary' | 'labor' | null {
  return block.suggestion?.side ?? null;
}

/**
 * The one banner line above the grid: it appears only when a budget exists and the suggestion
 * would exceed it (AC-46). Without a budget - or with a zero one - nothing is shown.
 */
export function showsBudgetNotice(response: SubscriptionAdviceResponse): boolean {
  const budget = response.settings_summary?.budget_usd;
  if (budget === null || budget === undefined || budget <= 0) return false;
  return response.classes.some((block) => block.suggestion?.budget_exceeded === true);
}

/**
 * AC-8's page-top count: how many classes are still without a conclusion. Kept as a count
 * (rather than a sentence per class) so the line cannot repeat a cell's own reading.
 */
export interface ClassSummary {
  total: number;
  ready: number;
}

export function classSummary(response: SubscriptionAdviceResponse): ClassSummary | null {
  const total = response.classes.length;
  if (total === 0) return null;
  const ready = response.classes.filter((block) => block.state !== 'unknown').length;
  return ready === total ? null : { total, ready };
}

/** The single "unclassified" line: a count and its providers, kept out of both class counts. */
export interface UnclassifiedLine {
  providers: string[];
  cardCount: number;
}

export function unclassifiedLine(response: SubscriptionAdviceResponse): UnclassifiedLine | null {
  const unclassified = response.unclassified;
  if (!unclassified || unclassified.card_count <= 0) return null;
  return { providers: unclassified.providers.filter((provider) => provider.trim() !== ''), cardCount: unclassified.card_count };
}

/**
 * The card rows a class can show, named from the evidence rows it already carries.
 *
 * The class block has no per-card reading of its own; the credential names are the `auth_index`
 * values in the evidence tables. An empty list draws no rows at all, rather than a placeholder
 * row that would claim a card the class does not have.
 */
export function classCardNames(block: AdviceClassBlock): string[] {
  const names: string[] = [];
  const seen = new Set<string>();
  const push = (name: string | null | undefined) => {
    if (!name || name.trim() === '' || seen.has(name)) return;
    seen.add(name);
    names.push(name);
  };
  block.evidence.economics.forEach((row) => push(row.auth_index));
  block.evidence.capacity.forEach((row) => push(row.auth_index));
  block.evidence.underused.forEach((row) => push(row.auth_index));
  return names;
}

/** A coverage span placed on the shared track, as percentages of the view window. */
export interface CoverageGeometry {
  kind: 'covered' | 'gap' | 'labor_covers';
  evidence: 'measured' | 'estimated' | 'operator';
  left: number;
  width: number;
}

export interface CoverageWindow {
  startMS: number;
  endMS: number;
}

/**
 * The window the coverage bar draws: the response instant minus a day, through `window_days`
 * (§5.11 looks from yesterday forward). Spans are clamped to it; a span outside contributes
 * nothing rather than a zero-width sliver at an edge.
 */
export function coverageWindow(response: SubscriptionAdviceResponse): CoverageWindow {
  const days = response.window_days > 0 ? response.window_days : 7;
  const startMS = response.generated_at_ms - DAY_MS;
  return { startMS, endMS: startMS + days * DAY_MS };
}

const clamp = (value: number, low: number, high: number) => Math.max(low, Math.min(high, value));

export function coverageGeometry(
  block: AdviceClassBlock,
  window: CoverageWindow,
): CoverageGeometry[] {
  const span = window.endMS - window.startMS;
  if (!(span > 0)) return [];
  const toPercent = (ms: number) => clamp(((ms - window.startMS) / span) * 100, 0, 100);
  return block.coverage
    .map((piece) => {
      const left = toPercent(Math.max(piece.from_ms, window.startMS));
      const right = toPercent(Math.min(piece.to_ms, window.endMS));
      return { kind: piece.kind, evidence: piece.evidence, left, width: Math.max(0, right - left) };
    })
    .filter((piece) => piece.width > 0);
}

/**
 * A labelled preview response for P12, used until P8 serves the real endpoint.
 *
 * The numbers are deliberate stand-ins that exercise every state the grid draws: planning with a
 * full suggestion and a labour-covered gap, labour with only a direction, and one unclassified
 * provider. It stays typed against the frozen DTO, so a field rename in the contract breaks here
 * first instead of at the page.
 */
export function subscriptionAdvicePreview(): SubscriptionAdviceResponse {
  const now = Date.UTC(2026, 11, 2, 9, 0);
  const day = DAY_MS;
  const evidence = (
    cards: string[],
    overrides: Partial<AdviceClassBlock['evidence']> = {},
  ): AdviceClassBlock['evidence'] => ({
    cycles: cards.map((_card, index) => ({
      period: 'weekly',
      ends_at_ms: now - (index + 1) * day,
      used_percent: 62,
      topped: { n: cards.length, m: 0 },
    })),
    capacity: cards.map((card) => ({
      auth_index: card,
      window: 'weekly',
      tokens: null,
      error_percent: null,
      reason: 'history_unavailable',
    })),
    demand: { need_weighted: null, held_weighted: null, borrowed: null, gap: null, missing_models: false },
    economics: cards.map((card, index) => ({
      auth_index: card,
      price_usd: 100,
      grant: 300,
      grant_unit: 'usd',
      grant_period: 'month',
      quality: 1,
      ratio: 3,
      effective: 3,
      selected: index === 0,
    })),
    tps: [],
    underused: [],
    updated_at_ms: now - day,
    valid_until_ms: now + 3 * day,
    ...overrides,
  });

  return {
    generated_at_ms: now,
    coverage_days: 42,
    window_days: 7,
    classes: [
      {
        class: 'primary',
        providers: ['codex', 'claude'],
        card_count: 2,
        state: 'advice',
        closed: false,
        readiness: { slowest_cycles: 3, days_to_next: 0, stale: { all: false, count: 0, days: 0 } },
        coverage: [
          { from_ms: now - day, to_ms: now + day, kind: 'covered', evidence: 'measured' },
          { from_ms: now + day, to_ms: now + 3 * day, kind: 'labor_covers', evidence: 'measured' },
          { from_ms: now + 3 * day, to_ms: now + 4 * day, kind: 'gap', evidence: 'estimated' },
          { from_ms: now + 4 * day, to_ms: now + 6 * day, kind: 'covered', evidence: 'estimated' },
        ],
        topped: { measured: { n: 2, m: 1 }, estimated: { n: 2, m: 1 } },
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
        evidence: evidence(['Codex 卡', 'Claude 卡'], {
          demand: { need_weighted: 210, held_weighted: 180, borrowed: 60, gap: 30, missing_models: false },
        }),
      },
      {
        class: 'labor',
        providers: ['commandcode', 'opencode', 'ollama'],
        card_count: 3,
        state: 'direction',
        closed: false,
        readiness: { slowest_cycles: 1, days_to_next: 2, stale: { all: false, count: 0, days: 0 } },
        coverage: [
          { from_ms: now - day, to_ms: now + 2 * day, kind: 'covered', evidence: 'measured' },
          { from_ms: now + 2 * day, to_ms: now + 5 * day, kind: 'gap', evidence: 'estimated' },
          { from_ms: now + 5 * day, to_ms: now + 6 * day, kind: 'covered', evidence: 'estimated' },
        ],
        topped: { measured: { n: 3, m: 1 }, estimated: { n: 3, m: 0 } },
        suggestion: {
          side: 'labor',
          card: null,
          subscription: null,
          quantity: null,
          cost_usd: null,
          gain_weighted: null,
          gain_raw: null,
          budget_exceeded: false,
        },
        downgrade: { reasons: ['price_missing'], needs_price: true, needs_refresh: false },
        evidence: evidence(['Command Code 卡', 'OpenCode 卡', 'Ollama 卡']),
      },
    ],
    unclassified: { providers: ['some-plugin'], card_count: 1 },
    not_in_advice: [
      { auth_index: 'Metered 卡', reason: 'metered' },
      { auth_index: 'Personal 卡', reason: 'personal' },
    ],
    alerts: [],
    settings_summary: {
      budget_usd: 150,
      next_period: 'same',
      alerts: { expiring: true, exhausted: true, stale: true },
    },
  };
}
