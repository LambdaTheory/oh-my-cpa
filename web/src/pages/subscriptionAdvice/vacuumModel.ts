/**
 * The quota vacuum block, as data.
 *
 * Every judgement the block draws lives here rather than in the component: the shared axis, the
 * tick labels, where each card's stretches sit on the axis, the gaps that cut through a whole class,
 * the labour cover over a planning gap, and which actions a class offers. Node runs
 * `scripts/test-*.ts` through `--experimental-strip-types`, which cannot load a `.tsx` module, so a
 * judgement written inside `VacuumBoard.tsx` could not be covered - the same reason `gridModel.ts`
 * sits apart from `ClassGrid.tsx`.
 *
 * Nothing here invents a reading. The wire (§2.2 `GET /subscription-advice/vacuum`) carries card
 * lanes, their segments, a usable step line and the class's gaps/covers, but not every field the PRD
 * describes - no day counts, no reset precision, no draw floor. Where the wire has no field this
 * module draws nothing rather than a guessed figure (AC-34, AC-38).
 */
import type {
  AdviceClass,
  AdviceVacuumClass,
  AdviceVacuumLane,
  AdviceVacuumLaneState,
  AdviceVacuumSegment,
  SubscriptionAdviceVacuumResponse,
} from '../../types/subscriptionAdvice';

const DAY_MS = 86_400_000;
const HOUR_MS = 3_600_000;

/** The horizons the range control offers; seven days is the default (AC-32). */
export const VACUUM_RANGES = [7, 30] as const;
export type VacuumRange = typeof VACUUM_RANGES[number];
export const DEFAULT_VACUUM_RANGE: VacuumRange = 7;

/** Planning first, labour after (AC-43), whatever order the wire lists them. */
export const VACUUM_CLASS_ORDER: readonly AdviceClass[] = ['primary', 'labor'];

export function clampRange(value: number | null | undefined): VacuumRange {
  return value === 30 ? 30 : DEFAULT_VACUUM_RANGE;
}

export interface Axis {
  startMS: number;
  endMS: number;
  days: number;
  todayMS: number;
}

/**
 * The shared axis: it starts at the midnight before today and runs the chosen number of days
 * forward, so the whole previous day is visible and "today" sits one day in (§5.11). The wire's
 * `today_ms` is that midnight; a response missing it is derived from `generated_at_ms`.
 *
 * `rangeDays` is the horizon the reader picked, and it wins over `window_days`: the response is
 * drawn for the seven-day default until the endpoint serves a shorter or longer read, so the range
 * control has to re-scale the axis or switching to thirty days would only relabel the same week.
 */
export function vacuumAxis(response: SubscriptionAdviceVacuumResponse, rangeDays: number = DEFAULT_VACUUM_RANGE): Axis {
  const days = rangeDays > 0 ? rangeDays : DEFAULT_VACUUM_RANGE;
  const todayMS = response.today_ms > 0
    ? response.today_ms
    : Math.floor(response.generated_at_ms / DAY_MS) * DAY_MS;
  const startMS = todayMS - DAY_MS;
  return { startMS, endMS: startMS + days * DAY_MS, days, todayMS };
}

const clamp = (value: number, low: number, high: number) => Math.max(low, Math.min(high, value));

function percent(ms: number, axis: Axis): number {
  const span = axis.endMS - axis.startMS;
  if (!(span > 0)) return 0;
  return clamp(((ms - axis.startMS) / span) * 100, 0, 100);
}

/** A day boundary tick on the axis; "today" is drawn separately from this list. */
export interface Tick {
  atMS: number;
  left: number;
  /** The day this tick stands for; the component formats it with the console's locale/zone. */
  label: string;
}

/**
 * Day boundaries across the axis, one label per day at the seven-day default and every second day
 * on a narrow screen (AC-32, AC-40). A thirty-day horizon cannot print thirty date labels in one
 * row, so the stride grows until the labels fit rather than letting them overlap and become
 * unreadable; "today" is never a day tick, because it has its own line and label.
 */
export function axisTicks(axis: Axis, isNarrow: boolean): Tick[] {
  // About 12 labels fit a wide plot and 5 a phone-width one at the secondary step.
  const labelBudget = isNarrow ? 5 : 12;
  const stride = Math.max(1, Math.ceil(axis.days / labelBudget));
  const ticks: Tick[] = [];
  for (let day = 0; day < axis.days; day += stride) {
    const atMS = axis.startMS + day * DAY_MS;
    // "Today" has its own line and label; a day tick at the same instant would print two dates on
    // top of each other.
    if (Math.abs(atMS - axis.todayMS) < HOUR_MS) continue;
    ticks.push({ atMS, left: percent(atMS, axis), label: dayLabel(atMS) });
  }
  return ticks;
}

/** The today line's position, as a percentage of the axis. */
export function todayLeft(axis: Axis): number {
  return percent(axis.todayMS, axis);
}

/** `MM-DD` in UTC: a deterministic label; the component may reformat from `atMS` in the reader's zone. */
export function dayLabel(atMS: number): string {
  const date = new Date(atMS);
  const month = String(date.getUTCMonth() + 1).padStart(2, '0');
  const day = String(date.getUTCDate()).padStart(2, '0');
  return `${month}-${day}`;
}

/** `HH:MM` in UTC, for a stretch short enough that two dates would read the same. */
export function clockLabel(atMS: number): string {
  const date = new Date(atMS);
  const hours = String(date.getUTCHours()).padStart(2, '0');
  const minutes = String(date.getUTCMinutes()).padStart(2, '0');
  return `${hours}:${minutes}`;
}

/** How a card's row is drawn: the window scale picked from the segment labels P5 emits. */
export type LaneShape = 'standard' | 'narrow' | 'monthly';

/**
 * The window scale, read from the reset label's shape (P5's `vacuumLabelFor`): a bare clock for a
 * five-hour window (`HH:MM`), a bare date for a monthly one (`MM-DD`), date-and-time otherwise.
 */
export function laneShape(segments: AdviceVacuumSegment[]): LaneShape {
  for (const segment of segments) {
    if (segment.kind === 'rolling') return 'standard';
    const label = segment.label.trim();
    if (label === '') continue;
    if (/^\d{1,2}:\d{2}$/.test(label)) return 'narrow';
    if (/^\d{1,2}-\d{1,2}$/.test(label)) return 'monthly';
  }
  return 'standard';
}

/**
 * The smallest width a five-hour window is drawn at (AC-36). P5's floor is two hours; at a week's
 * scale two hours is under 1.2%, so the sliver would be invisible. Two percent is the drawing floor
 * this block uses to keep it visible without shifting counts, which stay derived from instants.
 */
export const NARROW_MIN_PERCENT = 2;

export interface LayeredSegment {
  kind: AdviceVacuumSegment['kind'];
  left: number;
  width: number;
  /** The reset instant, or its hour/date, as P5 formatted it; empty when the stretch has no reset. */
  label: string;
  isEstimated: boolean;
  isRolling: boolean;
  /** A label too wide for its stretch is set just past the reset instead of inside it. */
  labelAfter: boolean;
}

/** The CSS class key for a segment kind; the component maps it through its stylesheet module. */
export type SegmentClassKey = 'seg-available' | 'seg-exhausted' | 'seg-estimated' | 'seg-rolling';

export function segmentClassKey(kind: AdviceVacuumSegment['kind']): SegmentClassKey {
  switch (kind) {
    case 'exhausted':
      return 'seg-exhausted';
    case 'exhausted_estimated':
      return 'seg-estimated';
    case 'rolling':
      return 'seg-rolling';
    default:
      return 'seg-available';
  }
}

/**
 * A card's stretches placed on the axis, clamped to it. A narrow (five-hour) exhausted stretch is
 * widened to the drawing floor anchored at its left edge; every other stretch keeps its true span.
 * Stretches outside the axis, or entirely before "today" on a spent card, contribute nothing.
 */
export function laneGeometry(segments: AdviceVacuumSegment[], axis: Axis, shape: LaneShape): LayeredSegment[] {
  const floor = shape === 'narrow' ? NARROW_MIN_PERCENT : 0;
  return segments
    .map((segment) => {
      const left = percent(segment.from_ms, axis);
      const right = percent(segment.to_ms, axis);
      let width = Math.max(0, right - left);
      if (width > 0 && floor > 0) width = Math.max(width, floor);
      return {
        kind: segment.kind,
        left,
        width,
        label: segment.label,
        isEstimated: segment.kind === 'exhausted_estimated',
        isRolling: segment.kind === 'rolling',
        // Keep the caption outside the stretch unless the stretch reaches near the right edge,
        // where there is no room after it. Inside a narrow bar the date would ellipsize (AC-36).
        // A gap band's clock caption can only sit inside a stretch wide enough to hold it; the sliver
        // keeps its clock in the title instead (AC-30, AC-33).
        labelAfter: width < 8 && left + width < 82,
      };
    })
    .filter((segment) => segment.width > 0);
}

export type LaneState = AdviceVacuumLaneState;

/** The one fact a card's row states besides its name; the row itself carries no other caption (AC-30). */
export function laneEvidence(lane: AdviceVacuumLane): 'measured' | 'estimated' | 'stale' | null {
  if (lane.state === 'stale') return 'stale';
  if (lane.state === 'exhausted' || lane.state === 'rolling') return 'measured';
  if (lane.state === 'estimated') return 'estimated';
  return null;
}

/**
 * Whether the whole class's readings are gone, so the block writes only "readings stopped" and the
 * refresh control (AC-37). The wire carries no day count, so the sentence stands without a number.
 */
export function classReadingsAbsent(block: AdviceVacuumClass): boolean {
  return block.card_count > 0 && block.lanes.length > 0 && block.lanes.every((lane) => lane.state === 'stale');
}

/**
 * Whether a class has any stretch of no quota at all - the condition that folds a quiet class down
 * to its "usable" line only. A class whose every card keeps quota somewhere writes just that line
 * (AC-33).
 */
export function classHasStuckCard(block: AdviceVacuumClass): boolean {
  return block.lanes.some((lane) =>
    lane.state === 'exhausted'
    || lane.state === 'estimated'
    || lane.state === 'rolling'
    || lane.segments.some((segment) => segment.kind !== 'available'));
}

export interface SpanGeometry {
  left: number;
  width: number;
  isEstimated: boolean;
  fromLabel: string;
  toLabel: string;
  /** Start–end for the caption; a span under a day carries the clock too, or both dates read the same. */
  rangeLabel: string;
}

function spanGeometry(
  spans: { from_ms: number; to_ms: number; evidence?: string }[],
  axis: Axis,
): SpanGeometry[] {
  return spans
    .map((span) => {
      const left = percent(Math.max(span.from_ms, axis.startMS), axis);
      const right = percent(Math.min(span.to_ms, axis.endMS), axis);
      return {
        left,
        width: Math.max(0, right - left),
        isEstimated: span.evidence === 'estimated',
        fromLabel: dayLabel(Math.max(span.from_ms, axis.startMS)),
        toLabel: dayLabel(Math.min(span.to_ms, axis.endMS)),
        rangeLabel: span.to_ms - span.from_ms < DAY_MS
          ? `${clockLabel(span.from_ms)}–${clockLabel(span.to_ms)}`
          : `${dayLabel(Math.max(span.from_ms, axis.startMS))} – ${dayLabel(Math.min(span.to_ms, axis.endMS))}`,
      };
    })
    .filter((span) => span.width > 0);
}

/** Red bands cut through the whole class: the stretches no card can serve (AC-33). */
export function gapGeometry(block: AdviceVacuumClass, axis: Axis): SpanGeometry[] {
  return spanGeometry(block.gaps, axis);
}

/** The planning gaps labour still covers, drawn on the accent side rather than as a gap (AC-44). */
export function laborCoverGeometry(block: AdviceVacuumClass, axis: Axis): SpanGeometry[] {
  return spanGeometry(block.labor_covers, axis);
}

export interface UsableStep {
  left: number;
  width: number;
  count: number;
}

/**
 * The "how many are still usable" line, derived from the step sample P5 emits: each sample holds
 * until the next one, the last holds to the axis' right edge. Two adjacent samples with the same
 * count merge, so the row reads as a handful of numbers rather than one tick per change.
 */
export function usableSteps(block: AdviceVacuumClass, axis: Axis): UsableStep[] {
  const samples = [...block.usable].sort((a, b) => a.at_ms - b.at_ms);
  const steps: UsableStep[] = [];
  samples.forEach((sample, index) => {
    const next = samples[index + 1];
    const from = clamp(sample.at_ms, axis.startMS, axis.endMS);
    const to = clamp(next ? next.at_ms : axis.endMS, axis.startMS, axis.endMS);
    if (to <= from) return;
    const left = percent(from, axis);
    const width = Math.max(0, percent(to, axis) - left);
    const last = steps[steps.length - 1];
    if (last && last.count === sample.count && Math.abs(last.left + last.width - left) < 0.01) {
      last.width += width;
      return;
    }
    steps.push({ left, width, count: sample.count });
  });
  return steps;
}

/** The actions a class offers (AC-39): two for a gap, lending alone for a covered class, none otherwise. */
export type VacuumAction = 'stagger' | 'lending';

export function classActions(block: AdviceVacuumClass): VacuumAction[] {
  const actions: VacuumAction[] = [];
  for (const action of block.actions) {
    if (action === 'stagger' || action === 'lending') actions.push(action);
  }
  return actions;
}

/**
 * The class blocks in the fixed order, each with its lanes resolved to the axis. A block the wire
 * omits is not synthesized: the page renders only what the response carries.
 */
export interface VacuumClassView {
  className: AdviceClass;
  cardCount: number;
  lanes: { authIndex: string; state: LaneState; shape: LaneShape; evidence: 'measured' | 'estimated' | 'stale' | null; segments: LayeredSegment[] }[];
  readingsAbsent: boolean;
  hasStuckCard: boolean;
  gaps: SpanGeometry[];
  laborCovers: SpanGeometry[];
  usable: UsableStep[];
  actions: VacuumAction[];
}

export function vacuumClasses(response: SubscriptionAdviceVacuumResponse, axis: Axis): VacuumClassView[] {
  return VACUUM_CLASS_ORDER
    .map((name) => response.classes.find((block) => block.class === name))
    .filter((block): block is AdviceVacuumClass => block !== undefined)
    .map((block) => ({
      className: block.class,
      cardCount: block.card_count,
      lanes: block.lanes.map((lane) => {
        const shape = laneShape(lane.segments);
        return {
          authIndex: lane.auth_index,
          state: lane.state,
          shape,
          evidence: laneEvidence(lane),
          segments: laneGeometry(lane.segments, axis, shape),
        };
      }),
      readingsAbsent: classReadingsAbsent(block),
      hasStuckCard: classHasStuckCard(block),
      gaps: gapGeometry(block, axis),
      laborCovers: laborCoverGeometry(block, axis),
      usable: usableSteps(block, axis),
      actions: classActions(block),
    }));
}

/** True when the response carries no reading at all, so the block shows the empty sentence (AC-23). */
export function vacuumEmpty(response: SubscriptionAdviceVacuumResponse | null): boolean {
  if (response === null) return true;
  return response.classes.every((block) => block.card_count === 0 && block.lanes.length === 0);
}

/** A small labelled vacuum timeline; used until the endpoint lands, and by the component test. */
function previewResponse(): SubscriptionAdviceVacuumResponse {
  const today = Date.UTC(2026, 11, 2);
  const day = DAY_MS;
  const hour = HOUR_MS;
  const segment = (
    fromMS: number,
    toMS: number,
    kind: AdviceVacuumSegment['kind'],
    label = '',
  ): AdviceVacuumSegment => ({ from_ms: fromMS, to_ms: toMS, kind, label });

  return {
    generated_at_ms: today + 9 * hour,
    window_days: 7,
    today_ms: today,
    classes: [
      {
        class: 'primary',
        card_count: 2,
        lanes: [
          {
            auth_index: 'Codex 卡',
            state: 'exhausted',
            segments: [
              segment(today - day, today + 6 * hour, 'available'),
              segment(today + 6 * hour, today + 2 * day + 9 * hour, 'exhausted', '12-04 09:00'),
              segment(today + 2 * day + 9 * hour, today + 6 * day, 'available'),
            ],
          },
          {
            auth_index: 'Claude 卡',
            state: 'estimated',
            segments: [
              segment(today - day, today + 9 * hour, 'available'),
              segment(today + 9 * hour, today + day + 12 * hour, 'exhausted_estimated', '12-03 12:00'),
              segment(today + day + 12 * hour, today + 6 * day, 'available'),
            ],
          },
        ],
        usable: [
          { at_ms: today - day, count: 2 },
          { at_ms: today + 6 * hour, count: 1 },
          { at_ms: today + 9 * hour, count: 0 },
          { at_ms: today + day + 12 * hour, count: 1 },
          { at_ms: today + 2 * day + 9 * hour, count: 2 },
        ],
        gaps: [{ from_ms: today + 9 * hour, to_ms: today + 14 * hour, evidence: 'estimated' }],
        labor_covers: [{ from_ms: today + 14 * hour, to_ms: today + day + 12 * hour, evidence: 'estimated' }],
        actions: ['stagger', 'lending'],
      },
      {
        class: 'labor',
        card_count: 2,
        lanes: [
          {
            auth_index: 'CMC 卡',
            state: 'estimated',
            segments: [
              segment(today - day, today + 9 * hour, 'available'),
              segment(today + 9 * hour, today + 2 * day + 6 * hour, 'exhausted_estimated', '12-04 06:00'),
              segment(today + 2 * day + 6 * hour, today + 6 * day, 'available'),
            ],
          },
          {
            auth_index: 'Ollama 卡',
            state: 'exhausted',
            segments: [
              segment(today - day, today + 9 * hour, 'available'),
              segment(today + 9 * hour, today + 14 * hour, 'exhausted', '14:00'),
              segment(today + 14 * hour, today + 6 * day, 'available'),
            ],
          },
        ],
        usable: [
          { at_ms: today - day, count: 2 },
          { at_ms: today + 9 * hour, count: 0 },
          { at_ms: today + 14 * hour, count: 1 },
          { at_ms: today + 2 * day + 6 * hour, count: 2 },
        ],
        gaps: [{ from_ms: today + 9 * hour, to_ms: today + 14 * hour, evidence: 'estimated' }],
        labor_covers: [],
        actions: ['stagger', 'lending'],
      },
    ],
  };
}

/** A typed preview for the block until P8 serves the endpoint; typed against the frozen DTO. */
export function vacuumPreview(): SubscriptionAdviceVacuumResponse {
  return previewResponse();
}
