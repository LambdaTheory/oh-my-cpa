/**
 * Locks the quota vacuum block's judgements before the board draws them.
 *
 * The block has no reading of its own; every span, band and line it draws is a reading of the
 * frozen vacuum DTO (`GET /subscription-advice/vacuum`). This suite pins those readings, so an axis
 * that slips a day, a five-hour window that vanishes into a sliver, a narrow-screen tick grid that
 * skips today, or a quiet class that draws a red band fails here rather than in a screenshot.
 */
import assert from 'node:assert/strict';
import test from 'node:test';
import type {
  AdviceVacuumClass,
  AdviceVacuumLane,
  AdviceVacuumSegment,
  SubscriptionAdviceVacuumResponse,
} from '../web/src/types/subscriptionAdvice.ts';
import {
  axisTicks,
  clampRange,
  classActions,
  classHasStuckCard,
  classReadingsAbsent,
  dayLabel,
  DEFAULT_VACUUM_RANGE,
  NARROW_MIN_PERCENT,
  laneEvidence,
  laneGeometry,
  laneShape,
  segmentClassKey,
  todayLeft,
  usableSteps,
  vacuumAxis,
  vacuumClasses,
  vacuumEmpty,
  vacuumPreview,
  VACUUM_CLASS_ORDER,
  VACUUM_RANGES,
} from '../web/src/pages/subscriptionAdvice/vacuumModel.ts';

const DAY = 86_400_000;
const HOUR = 3_600_000;
const TODAY = Date.UTC(2026, 11, 2);

function segment(fromMS: number, toMS: number, kind: AdviceVacuumSegment['kind'], label = ''): AdviceVacuumSegment {
  return { from_ms: fromMS, to_ms: toMS, kind, label };
}

function lane(authIndex: string, state: AdviceVacuumLane['state'], segments: AdviceVacuumSegment[]): AdviceVacuumLane {
  return { auth_index: authIndex, state, segments };
}

function block(overrides: Partial<AdviceVacuumClass> = {}): AdviceVacuumClass {
  return {
    class: 'primary',
    card_count: 2,
    lanes: [
      lane('A', 'exhausted', [
        segment(TODAY - DAY, TODAY + HOUR, 'available'),
        segment(TODAY + HOUR, TODAY + DAY, 'exhausted', '12-03 00:00'),
        segment(TODAY + DAY, TODAY + 6 * DAY, 'available'),
      ]),
      lane('B', 'ok', [segment(TODAY - DAY, TODAY + 6 * DAY, 'available')]),
    ],
    usable: [
      { at_ms: TODAY - DAY, count: 2 },
      { at_ms: TODAY + HOUR, count: 1 },
      { at_ms: TODAY + DAY, count: 2 },
    ],
    gaps: [],
    labor_covers: [],
    actions: [],
    ...overrides,
  };
}

function response(classes: AdviceVacuumClass[], overrides: Partial<SubscriptionAdviceVacuumResponse> = {}): SubscriptionAdviceVacuumResponse {
  return {
    generated_at_ms: TODAY + 9 * HOUR,
    window_days: 7,
    today_ms: TODAY,
    classes,
    ...overrides,
  };
}

test('the range is seven by default and thirty on demand, nothing else', () => {
  assert.deepEqual([...VACUUM_RANGES], [7, 30]);
  assert.equal(DEFAULT_VACUUM_RANGE, 7);
  assert.equal(clampRange(undefined), 7);
  assert.equal(clampRange(30), 30);
  assert.equal(clampRange(14), 7);
});

test('the axis starts at yesterday and runs the chosen days forward', () => {
  const week = vacuumAxis(response([block()]));
  assert.equal(week.startMS, TODAY - DAY);
  assert.equal(week.todayMS, TODAY);
  assert.equal(week.endMS, TODAY + 6 * DAY);
  assert.equal(week.days, 7);

  const month = vacuumAxis(response([block()]), 30);
  assert.equal(month.endMS, TODAY - DAY + 30 * DAY);
});

test('the chosen range re-scales the axis over the response window', () => {
  // The preview always reports a seven-day window; switching the control to thirty has to stretch
  // the axis, its tick count and the last date anyway, or the switch only relabels the same week.
  const data = response([block()], { window_days: 7 });
  const week = vacuumAxis(data, 7);
  const month = vacuumAxis(data, 30);
  assert.ok(month.endMS - month.startMS > week.endMS - week.startMS + 20 * DAY);
  assert.equal(month.days, 30);
  assert.ok(month.endMS > week.endMS);
  assert.notEqual(dayLabel(month.endMS), dayLabel(week.endMS));
  // The tick grid changes with the range, not only with the response.
  assert.equal(axisTicks(week, false).length, 6);
  assert.equal(axisTicks(month, false).length, 10);
  // Today keeps its place relative to the left edge because the start is fixed, not the span.
  assert.equal(month.todayMS, week.todayMS);
});

test('a response without today_ms derives it from generated_at_ms', () => {
  const axis = vacuumAxis(response([block()], { today_ms: 0 }));
  assert.equal(axis.startMS, TODAY - DAY);
  assert.equal(axis.endMS, TODAY + 6 * DAY);
});

test('today sits one day in, and a week shows a tick per day', () => {
  const axis = vacuumAxis(response([block()]));
  assert.ok(Math.abs(todayLeft(axis) - (100 / 7)) < 1e-9);
  const ticks = axisTicks(axis, false);
  // Six date labels plus the "today" label - one per day, with today drawn by its own line.
  assert.equal(ticks.length, 6);
  assert.equal(ticks[0].left, 0);
  assert.equal(dayLabel(axis.todayMS), '12-02');
  assert.equal(ticks.filter((tick) => tick.atMS === axis.todayMS).length, 0);
});

test('a narrow screen shows a tick every two days and still marks today', () => {
  const axis = vacuumAxis(response([block()]));
  const ticks = axisTicks(axis, true);
  assert.deepEqual(ticks.map((tick) => tick.label), ['12-01', '12-03', '12-05', '12-07']);
  // A 30-day narrow grid thins to about five labels so they do not overlap.
  const monthTicks = axisTicks(vacuumAxis(response([block()]), 30), true);
  assert.equal(monthTicks.length, 5);
  // A wide 30-day grid keeps roughly a dozen.
  assert.equal(axisTicks(vacuumAxis(response([block()]), 30), false).length, 10);
});

test('a card whose stretch starts before today is clamped to the left edge', () => {
  const axis = vacuumAxis(response([block()]));
  const geo = laneGeometry([segment(TODAY - 5 * DAY, TODAY + DAY, 'exhausted')], axis, 'standard');
  assert.equal(geo.length, 1);
  assert.equal(geo[0].left, 0);
  assert.ok(geo[0].width > 0 && geo[0].left + geo[0].width <= 100);
});

test('a five-hour window is widened to the drawing floor and labelled by hour', () => {
  const axis = vacuumAxis(response([block()]));
  // A five-hour window that ran dry at "now" and resets five hours on is a sliver at a week's scale.
  const shape = laneShape([segment(TODAY + 9 * HOUR, TODAY + 14 * HOUR, 'exhausted', '22:00')]);
  assert.equal(shape, 'narrow');
  const geo = laneGeometry([segment(TODAY + 9 * HOUR, TODAY + 14 * HOUR, 'exhausted', '22:00')], axis, shape);
  assert.equal(geo[0].label, '22:00');
  assert.ok(geo[0].width >= NARROW_MIN_PERCENT);
});

test('a monthly window past the right edge is drawn to the edge, labelled by date', () => {
  const axis = vacuumAxis(response([block()]));
  const shape = laneShape([segment(TODAY, TODAY + 20 * DAY, 'exhausted', '12-20')]);
  assert.equal(shape, 'monthly');
  const geo = laneGeometry([segment(TODAY, TODAY + 20 * DAY, 'exhausted', '12-20')], axis, shape);
  assert.equal(geo[0].label, '12-20');
  assert.ok(geo[0].left + geo[0].width <= 100 + 1e-9);
});

test('measured and estimated stretches are drawn apart, never conflated', () => {
  const axis = vacuumAxis(response([block()]));
  const geo = laneGeometry([
    segment(TODAY, TODAY + HOUR, 'exhausted'),
    segment(TODAY + HOUR, TODAY + DAY, 'exhausted_estimated'),
  ], axis, 'standard');
  assert.equal(geo[0].isEstimated, false);
  assert.equal(geo[1].isEstimated, true);
  assert.equal(segmentClassKey('exhausted'), 'seg-exhausted');
  assert.equal(segmentClassKey('exhausted_estimated'), 'seg-estimated');
  assert.equal(segmentClassKey('rolling'), 'seg-rolling');
});

test('a rolling window already spent runs to the edge with no reset hour', () => {
  const axis = vacuumAxis(response([block()]));
  const shape = laneShape([segment(TODAY + HOUR, axis.endMS, 'rolling', '')]);
  assert.equal(shape, 'standard');
  const geo = laneGeometry([segment(TODAY + HOUR, axis.endMS, 'rolling', '')], axis, shape);
  assert.equal(geo[0].isRolling, true);
  assert.equal(geo[0].label, '');
  assert.ok(geo[0].left + geo[0].width <= 100 + 1e-9);
});

test('a lane states one fact: measured, estimated or stale', () => {
  assert.equal(laneEvidence(lane('A', 'exhausted', [])), 'measured');
  assert.equal(laneEvidence(lane('A', 'rolling', [])), 'measured');
  assert.equal(laneEvidence(lane('A', 'estimated', [])), 'estimated');
  assert.equal(laneEvidence(lane('A', 'stale', [])), 'stale');
  assert.equal(laneEvidence(lane('A', 'ok', [])), null);
});

test('a class whose readings all stopped writes only the stale sentence', () => {
  const stale = block({
    lanes: [lane('A', 'stale', []), lane('B', 'stale', [])],
    usable: [],
  });
  assert.equal(classReadingsAbsent(stale), true);
  assert.equal(classReadingsAbsent(block()), false);
  // Partial staleness: one card still reads, so the class keeps drawing.
  assert.equal(classReadingsAbsent(block({
    lanes: [lane('A', 'stale', []), lane('B', 'ok', [segment(TODAY - DAY, TODAY + 6 * DAY, 'available')])],
  })), false);
});

test('a class with quota somewhere is not a gap; one card out makes it stuck', () => {
  assert.equal(classHasStuckCard(block()), true);
  const quiet = block({
    lanes: [lane('A', 'ok', [segment(TODAY - DAY, TODAY + 6 * DAY, 'available')])],
    card_count: 1,
  });
  assert.equal(classHasStuckCard(quiet), false);
});

test('the usable line merges equal counts and holds the last to the right edge', () => {
  const axis = vacuumAxis(response([block()]));
  const steps = usableSteps(block(), axis);
  assert.deepEqual(steps.map((step) => step.count), [2, 1, 2]);
  const last = steps[steps.length - 1];
  assert.ok(Math.abs(last.left + last.width - 100) < 1e-6);
  // Two distinct sample points keep distinct counts, so the row can read "N of M still usable"
  // per stretch rather than one frozen total (AC-56).
  assert.equal(steps[0].count, 2);
  assert.equal(steps[1].count, 1);
  // No step sample: no usable line at all, rather than a made-up count.
  assert.deepEqual(usableSteps(block({ usable: [] }), axis), []);
});

test('actions follow AC-39: two for a gap, lending alone for a covered class', () => {
  assert.deepEqual(classActions(block({ actions: ['stagger', 'lending'] })), ['stagger', 'lending']);
  assert.deepEqual(classActions(block({ actions: ['lending'] })), ['lending']);
  assert.deepEqual(classActions(block({ actions: [] })), []);
});

test('classes render in planning-then-labour order, whatever the wire lists', () => {
  const axis = vacuumAxis(response([block({ class: 'labor' }), block({ class: 'primary' })]));
  const classes = vacuumClasses(response([block({ class: 'labor' }), block({ class: 'primary' })]), axis);
  assert.deepEqual(classes.map((entry) => entry.className), [...VACUUM_CLASS_ORDER]);
});

test('an empty response has nothing to draw', () => {
  assert.equal(vacuumEmpty(null), true);
  assert.equal(vacuumEmpty(response([])), true);
  assert.equal(vacuumEmpty(response([block({ card_count: 0, lanes: [], usable: [] })])), true);
  assert.equal(vacuumEmpty(response([block()])), false);
});

test('the preview is typed to the frozen DTO and exercises both classes', () => {
  const preview = vacuumPreview();
  assert.equal(preview.window_days, 7);
  assert.deepEqual(preview.classes.map((entry) => entry.class), ['primary', 'labor']);
  // The planning class has a real gap with an evidence kind and two actions.
  const primary = preview.classes[0];
  assert.ok(primary.gaps.length > 0);
  assert.ok(['measured', 'estimated'].includes(primary.gaps[0].evidence));
  assert.deepEqual(primary.actions, ['stagger', 'lending']);
  // Every stretch stays inside its axis.
  const axis = vacuumAxis(preview);
  for (const entry of vacuumClasses(preview, axis)) {
    for (const stretch of entry.lanes.flatMap((item) => item.segments)) {
      assert.ok(stretch.left >= 0 && stretch.left + stretch.width <= 100 + NARROW_MIN_PERCENT + 1e-6);
    }
  }
});
