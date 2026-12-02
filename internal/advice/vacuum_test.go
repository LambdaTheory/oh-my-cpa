package advice

import "testing"

// The vacuum timeline is the only place that puts several cards with several
// window scales on one line, so these cases are the load-bearing evidence for
// the whole block. Each one names the PRD rule it proves.

const vacuumTestDayMS = int64(24 * 60 * 60 * 1000)
const vacuumTestHourMS = int64(60 * 60 * 1000)

// vacuumTestBase is a clean UTC midnight; 2026-12-02 00:00 UTC.
func vacuumTestBase() int64 { return int64(1796083200000) }

// vacuumTestNow is noon on the base day, so "today" is a whole day in.
func vacuumTestNow() int64 { return vacuumTestBase() + 12*vacuumTestHourMS }

func msAt(base int64, hours int64) int64 { return base + hours*vacuumTestHourMS }

func int64Ptr(value int64) *int64     { return &value }
func boolPtr(value bool) *bool        { return &value }
func floatPtr(value float64) *float64 { return &value }

func readyPredictExhausted(atMS int64) VacuumPrediction {
	return VacuumPrediction{
		LastsUntilReset: boolPtr(false),
		ExhaustionAtMS:  int64Ptr(atMS),
		HasVerdict:      true,
	}
}

func readyPredictLasts() VacuumPrediction {
	return VacuumPrediction{LastsUntilReset: boolPtr(true), HasVerdict: true}
}

func weekWindow(resetAtMS int64) *VacuumWindow {
	return &VacuumWindow{
		Name:        "weekly",
		UsedPercent: floatPtr(40),
		ResetAtMS:   int64Ptr(resetAtMS),
		PeriodMS:    7 * vacuumTestDayMS,
		HasReading:  true,
	}
}

func classOf(t *testing.T, classes []VacuumClass, class Class) VacuumClass {
	t.Helper()
	for _, block := range classes {
		if block.Class == class {
			return block
		}
	}
	t.Fatalf("no block for class %q", class)
	return VacuumClass{}
}

// A single card whose week is spent: the class has a gap from the reading to the
// reset, and it is measured.
func TestVacuumSingleSpentCardIsGap(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 48)
	window := weekWindow(reset)
	window.IsAtCap = true
	card := VacuumCard{
		AuthIndex:    "p1",
		Class:        ClassPrimary,
		Window:       window,
		Prediction:   readyPredictExhausted(now),
		ObservedAtMS: now - 2*vacuumTestHourMS,
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, RangeDays: 7, Cards: []VacuumCard{card}}), ClassPrimary)

	if len(primary.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want one", primary.Gaps)
	}
	gap := primary.Gaps[0]
	if gap.FromMS != now-2*vacuumTestHourMS {
		t.Fatalf("gap start = %d, want the reading %d", gap.FromMS, now-2*vacuumTestHourMS)
	}
	if gap.ToMS != reset {
		t.Fatalf("gap end = %d, want reset %d", gap.ToMS, reset)
	}
	if gap.Evidence != EvidenceMeasured {
		t.Fatalf("gap evidence = %q, want measured", gap.Evidence)
	}
	if len(primary.LaborCovers) != 0 {
		t.Fatalf("labor covers = %+v on a primary-only gap", primary.LaborCovers)
	}
	if len(primary.Actions) != 2 || primary.Actions[0] != "stagger" || primary.Actions[1] != "lending" {
		t.Fatalf("actions = %v, want stagger+lending for a gap", primary.Actions)
	}
}

// Two cards in one class: one spent, one with quota. The class is covered and
// has no gap, but the stuck card still counts in "N 张里 M 张" (AC-56).
func TestVacuumCoveredByPeerIsNotGap(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 60)
	spent := weekWindow(reset)
	spent.IsAtCap = true
	cards := []VacuumCard{
		{AuthIndex: "p1", Class: ClassPrimary, Window: spent, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
		{AuthIndex: "p2", Class: ClassPrimary, Window: weekWindow(reset), Prediction: readyPredictLasts(), ObservedAtMS: now},
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: cards}), ClassPrimary)

	if len(primary.Gaps) != 0 {
		t.Fatalf("gaps = %+v, want none while a peer has quota", primary.Gaps)
	}
	if len(primary.LaborCovers) != 0 {
		t.Fatalf("labor covers = %+v, want none", primary.LaborCovers)
	}
	if primary.Topped.Measured.M != 1 || primary.Topped.Measured.N != 2 {
		t.Fatalf("topped measured = %+v, want 2 张里 1 张", primary.Topped.Measured)
	}
	if len(primary.Actions) != 1 || primary.Actions[0] != "lending" {
		t.Fatalf("actions = %v, want lending only for a covered class", primary.Actions)
	}
}

// Planning is out and labour still has quota: that stretch is a cover, not a
// gap (AC-44). The direction is one way - labour gaps stay gaps.
func TestVacuumLabourCoversPlanningGap(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 40)
	spent := weekWindow(reset)
	spent.IsAtCap = true
	cards := []VacuumCard{
		{AuthIndex: "p1", Class: ClassPrimary, Window: spent, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
		{AuthIndex: "l1", Class: ClassLabor, Window: weekWindow(reset), Prediction: readyPredictLasts(), ObservedAtMS: now},
	}
	classes := ComputeVacuum(VacuumInput{NowMS: now, Cards: cards})
	primary := classOf(t, classes, ClassPrimary)

	if len(primary.Gaps) != 0 {
		t.Fatalf("primary gaps = %+v, want none while labour can cover", primary.Gaps)
	}
	if len(primary.LaborCovers) != 1 {
		t.Fatalf("labor covers = %+v, want one", primary.LaborCovers)
	}
	cover := primary.LaborCovers[0]
	if cover.FromMS != now || cover.ToMS != reset {
		t.Fatalf("cover = %d..%d, want %d..%d", cover.FromMS, cover.ToMS, now, reset)
	}
	if cover.Evidence != EvidenceMeasured {
		t.Fatalf("cover evidence = %q, want measured", cover.Evidence)
	}
	labor := classOf(t, classes, ClassLabor)
	if len(labor.Gaps) != 0 {
		t.Fatalf("labor gaps = %+v, want none", labor.Gaps)
	}
}

// Labour is also out at the same time as planning: nothing covers it, so the
// whole stretch is a primary gap.
func TestVacuumLabourOutLeavesGap(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 40)
	primaryWindow := weekWindow(reset)
	primaryWindow.IsAtCap = true
	laborWindow := weekWindow(reset)
	laborWindow.IsAtCap = true
	cards := []VacuumCard{
		{AuthIndex: "p1", Class: ClassPrimary, Window: primaryWindow, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
		{AuthIndex: "l1", Class: ClassLabor, Window: laborWindow, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
	}
	classes := ComputeVacuum(VacuumInput{NowMS: now, Cards: cards})
	primary := classOf(t, classes, ClassPrimary)
	if len(primary.LaborCovers) != 0 {
		t.Fatalf("labor covers = %+v, want none when labour is also out", primary.LaborCovers)
	}
	if len(primary.Gaps) != 1 {
		t.Fatalf("primary gaps = %+v, want one", primary.Gaps)
	}
	labor := classOf(t, classes, ClassLabor)
	if len(labor.Gaps) != 1 {
		t.Fatalf("labor gaps = %+v, want its own gap kept", labor.Gaps)
	}
}

// Two labour cards whose outages are staggered: labour as a whole is out only
// where both are out at once, so the cover is the intersection, not the union
// (AC-44: "力工里还有一张卡有额度"). Planning is out for [now, now+4h]; labour A
// is out [now, now+2h] and labour B [now+1h, now+5h]. Their intersection is
// [now+1h, now+2h], the only true gap; both flanks are labour covers.
func TestVacuumLabourStaggeredCover(t *testing.T) {
	now := vacuumTestNow()
	primaryWindow := weekWindow(now + 4*vacuumTestHourMS)
	primaryWindow.IsAtCap = true
	laborAWindow := weekWindow(now + 2*vacuumTestHourMS)
	laborAWindow.IsAtCap = true
	laborBWindow := weekWindow(now + 5*vacuumTestHourMS)
	cards := []VacuumCard{
		{AuthIndex: "p1", Class: ClassPrimary, Window: primaryWindow, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
		{AuthIndex: "l1", Class: ClassLabor, Window: laborAWindow, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
		{AuthIndex: "l2", Class: ClassLabor, Window: laborBWindow, Prediction: readyPredictExhausted(now + vacuumTestHourMS), ObservedAtMS: now},
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: cards}), ClassPrimary)

	if len(primary.Gaps) != 1 {
		t.Fatalf("primary gaps = %+v, want the single overlap", primary.Gaps)
	}
	gap := primary.Gaps[0]
	if gap.FromMS != now+vacuumTestHourMS || gap.ToMS != now+2*vacuumTestHourMS {
		t.Fatalf("gap = %d..%d, want now+1h..now+2h (%d..%d)", gap.FromMS, gap.ToMS, now+vacuumTestHourMS, now+2*vacuumTestHourMS)
	}
	if len(primary.LaborCovers) != 2 {
		t.Fatalf("labor covers = %+v, want the two flanks", primary.LaborCovers)
	}
	if primary.LaborCovers[0].FromMS != now || primary.LaborCovers[0].ToMS != now+vacuumTestHourMS {
		t.Fatalf("first cover = %d..%d, want now..now+1h", primary.LaborCovers[0].FromMS, primary.LaborCovers[0].ToMS)
	}
	if primary.LaborCovers[1].FromMS != now+2*vacuumTestHourMS || primary.LaborCovers[1].ToMS != now+4*vacuumTestHourMS {
		t.Fatalf("second cover = %d..%d, want now+2h..now+4h", primary.LaborCovers[1].FromMS, primary.LaborCovers[1].ToMS)
	}
}

// availableTail counts trailing available segments, so a test can reach the last
// drawn out segment without caring whether a reset trail exists.
func availableTail(segments []VacuumLaneSegment) int {
	tail := 0
	for i := len(segments) - 1; i >= 0; i-- {
		if segments[i].Kind != VacuumSegmentAvailable {
			break
		}
		tail++
	}
	return tail
}

// A five-hour window resets in two hours: it is a narrow sliver, drawn at a
// minimum width and labelled with the reset hour (AC-36).
func TestVacuumFiveHourWindowIsNarrow(t *testing.T) {
	now := vacuumTestNow()
	reset := now + 2*vacuumTestHourMS
	window := &VacuumWindow{
		Name:        "5h",
		UsedPercent: floatPtr(90),
		ResetAtMS:   int64Ptr(reset),
		PeriodMS:    5 * vacuumTestHourMS,
		HasReading:  true,
	}
	card := VacuumCard{
		AuthIndex:    "l1",
		Class:        ClassLabor,
		Window:       window,
		Prediction:   readyPredictExhausted(now + vacuumTestHourMS),
		ObservedAtMS: now,
	}
	labor := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: []VacuumCard{card}}), ClassLabor)
	if len(labor.Lanes) != 1 {
		t.Fatalf("lanes = %d, want 1", len(labor.Lanes))
	}
	lane := labor.Lanes[0]
	if lane.Shape != VacuumShapeNarrow {
		t.Fatalf("shape = %q, want narrow", lane.Shape)
	}
	if lane.MinWidthMS != VacuumNarrowMinWidthMS {
		t.Fatalf("min width = %d, want %d", lane.MinWidthMS, VacuumNarrowMinWidthMS)
	}
	last := lane.Segments[len(lane.Segments)-1-availableTail(lane.Segments)]
	if last.Label == "" {
		t.Fatalf("estimated segment has no reset-hour label: %+v", lane.Segments)
	}
	if last.ToMS != reset {
		t.Fatalf("estimated segment ends at %d, want reset %d", last.ToMS, reset)
	}
}

// A monthly window resets past the right edge: the row is flagged and its label
// carries the reset date (AC-36).
func TestVacuumMonthlyWindowEndsPastAxis(t *testing.T) {
	now := vacuumTestNow()
	reset := now + 20*vacuumTestDayMS
	window := &VacuumWindow{
		Name:        "monthly",
		UsedPercent: floatPtr(95),
		ResetAtMS:   int64Ptr(reset),
		PeriodMS:    30 * vacuumTestDayMS,
		HasReading:  true,
		IsAtCap:     true,
	}
	card := VacuumCard{
		AuthIndex:    "p1",
		Class:        ClassPrimary,
		Window:       window,
		Prediction:   readyPredictExhausted(now),
		ObservedAtMS: now,
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, RangeDays: 7, Cards: []VacuumCard{card}}), ClassPrimary)
	lane := primary.Lanes[0]
	if lane.Shape != VacuumShapeMonthly {
		t.Fatalf("shape = %q, want monthly", lane.Shape)
	}
	if !lane.EndsPastAxis {
		t.Fatal("monthly window with a 20-day reset was not flagged as past the axis")
	}
	if primary.Gaps[0].ToMS != vacuumStartOfYesterday(now)+7*vacuumTestDayMS {
		t.Fatalf("gap ends at %d, want the right edge", primary.Gaps[0].ToMS)
	}
}

// A rolling window has no fixed reset. It is not drawn unless it is spent, and
// when spent it counts as out to the edge (AC-37).
func TestVacuumRollingWindow(t *testing.T) {
	now := vacuumTestNow()
	openWindow := &VacuumWindow{
		Name:        "rolling",
		UsedPercent: floatPtr(50),
		ResetAtMS:   int64Ptr(now + vacuumTestHourMS),
		PeriodMS:    vacuumTestHourMS,
		HasReading:  true,
		IsRolling:   true,
	}
	open := VacuumCard{AuthIndex: "l1", Class: ClassLabor, Window: openWindow, ObservedAtMS: now}
	labor := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: []VacuumCard{open}}), ClassLabor)
	if len(labor.Gaps) != 0 {
		t.Fatalf("open rolling window produced gaps: %+v", labor.Gaps)
	}
	if labor.Lanes[0].State != VacuumLaneRolling {
		t.Fatalf("open rolling lane state = %q, want rolling", labor.Lanes[0].State)
	}

	spentWindow := *openWindow
	spentWindow.IsAtCap = true
	spent := VacuumCard{AuthIndex: "l1", Class: ClassLabor, Window: &spentWindow, ObservedAtMS: now}
	labor = classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: []VacuumCard{spent}}), ClassLabor)
	if len(labor.Gaps) != 1 {
		t.Fatalf("spent rolling window gaps = %+v, want one", labor.Gaps)
	}
	if labor.Gaps[0].ToMS != vacuumStartOfYesterday(now)+7*vacuumTestDayMS {
		t.Fatalf("rolling gap does not run to the edge: %+v", labor.Gaps[0])
	}
	segments := labor.Lanes[0].Segments
	if segments[len(segments)-1].Kind != VacuumSegmentRolling {
		t.Fatalf("spent rolling lane does not end in a rolling segment: %+v", segments)
	}
}

// A whole class of stale readings carries no verdict, only the stale count and
// the "readings absent" flag (AC-37).
func TestVacuumAllStaleReadings(t *testing.T) {
	now := vacuumTestNow()
	window := weekWindow(msAt(vacuumTestBase(), 40))
	window.IsAtCap = true
	cards := []VacuumCard{
		{AuthIndex: "p1", Class: ClassPrimary, Window: window, Status: VacuumStatusStale, StaleDays: 5},
		{AuthIndex: "p2", Class: ClassPrimary, Window: window, Status: VacuumStatusReadError, StaleDays: 4},
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: cards}), ClassPrimary)
	if !primary.ReadingsAbsent {
		t.Fatal("all-stale class was not marked readings absent")
	}
	if primary.StaleCount != 2 || primary.StaleDays != 5 {
		t.Fatalf("stale = %d days %d, want 2 cards and the stalest 5 days", primary.StaleCount, primary.StaleDays)
	}
	if len(primary.Gaps) != 0 || len(primary.Usable) != 0 {
		t.Fatalf("all-stale class drew gaps/usable: %+v %+v", primary.Gaps, primary.Usable)
	}
}

// One stale card among fresh ones: the class still judges from the rest, keeps
// the stale row as a placeholder, and marks the gap "at least" (AC-37).
func TestVacuumPartialStaleKeepsGapAsAtLeast(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 40)
	spent := weekWindow(reset)
	spent.IsAtCap = true
	cards := []VacuumCard{
		{AuthIndex: "p1", Class: ClassPrimary, Window: spent, Status: VacuumStatusStale},
		{AuthIndex: "p2", Class: ClassPrimary, Window: spent, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: cards}), ClassPrimary)
	if primary.ReadingsAbsent {
		t.Fatal("a partially stale class was marked readings absent")
	}
	if !primary.HasPartialStaleness {
		t.Fatal("partial staleness was not flagged")
	}
	if len(primary.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want the gap from the fresh card", primary.Gaps)
	}
	for i := range primary.Lanes {
		if primary.Lanes[i].AuthIndex == "p1" && primary.Lanes[i].State != VacuumLaneStale {
			t.Fatalf("stale lane state = %q, want stale", primary.Lanes[i].State)
		}
	}
}

// A card the prediction could not judge draws only its measured stretch and asks
// for more days (AC-38).
func TestVacuumPredictionUnknownDrawsMeasuredOnly(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 40)
	card := VacuumCard{
		AuthIndex:    "p1",
		Class:        ClassPrimary,
		Window:       weekWindow(reset),
		Prediction:   VacuumPrediction{HasVerdict: false},
		ObservedAtMS: now,
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{
		NowMS:            now,
		Cards:            []VacuumCard{card},
		DaysToAccumulate: map[string]int{"p1": 3},
	}), ClassPrimary)
	if len(primary.Gaps) != 0 {
		t.Fatalf("prediction-unknown card produced a gap: %+v", primary.Gaps)
	}
	if primary.DaysToAccumulate != 3 {
		t.Fatalf("days to accumulate = %d, want 3", primary.DaysToAccumulate)
	}
	if primary.Lanes[0].Reason != VacuumReasonPredictionUnknown {
		t.Fatalf("lane reason = %q, want prediction_unknown", primary.Lanes[0].Reason)
	}
	for _, segment := range primary.Lanes[0].Segments {
		if segment.Kind == VacuumSegmentExhaustedEstimated {
			t.Fatalf("prediction-unknown card drew an estimate: %+v", primary.Lanes[0].Segments)
		}
	}
}

// The 7-day and 30-day ranges both start at yesterday; the 30-day range simply
// shows more of the future, so a reset that leaves the 7-day edge fits in 30.
func TestVacuumSevenAndThirtyDayRanges(t *testing.T) {
	now := vacuumTestNow()
	start := vacuumStartOfYesterday(now)
	reset := start + 20*vacuumTestDayMS
	window := weekWindow(reset)
	window.IsAtCap = true
	card := VacuumCard{AuthIndex: "p1", Class: ClassPrimary, Window: window, Prediction: readyPredictExhausted(now), ObservedAtMS: now}

	seven := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, RangeDays: 7, Cards: []VacuumCard{card}}), ClassPrimary)
	thirty := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, RangeDays: 30, Cards: []VacuumCard{card}}), ClassPrimary)

	if seven.Gaps[0].ToMS != start+7*vacuumTestDayMS {
		t.Fatalf("7-day gap ends at %d, want start+7d", seven.Gaps[0].ToMS)
	}
	if thirty.Gaps[0].ToMS != reset {
		t.Fatalf("30-day gap ends at %d, want the reset %d", thirty.Gaps[0].ToMS, reset)
	}
}

// Partly topped is not a gap: only one of three cards is out, so the class is
// covered and is told to lend, not to buy (AC-56's "去拆借匀").
func TestVacuumPartialTopIsNotGap(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 60)
	spent := weekWindow(reset)
	spent.IsAtCap = true
	cards := []VacuumCard{
		{AuthIndex: "l1", Class: ClassLabor, Window: spent, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
		{AuthIndex: "l2", Class: ClassLabor, Window: weekWindow(reset), Prediction: readyPredictLasts(), ObservedAtMS: now},
		{AuthIndex: "l3", Class: ClassLabor, Window: weekWindow(reset), Prediction: readyPredictLasts(), ObservedAtMS: now},
	}
	labor := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: cards}), ClassLabor)
	if len(labor.Gaps) != 0 {
		t.Fatalf("partial top produced a gap: %+v", labor.Gaps)
	}
	if labor.Topped.Measured.M != 1 || labor.Topped.Measured.N != 3 {
		t.Fatalf("topped = %+v, want 3 张里 1 张", labor.Topped.Measured)
	}
	if labor.Topped.Estimated.M != 0 {
		t.Fatalf("estimated topped = %+v, want 0", labor.Topped.Estimated)
	}
	if len(labor.Actions) != 1 || labor.Actions[0] != "lending" {
		t.Fatalf("actions = %v, want lending only", labor.Actions)
	}
}

// An estimated top is counted on its own and marks the gap estimated (AC-34).
func TestVacuumEstimatedTopMarksGap(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 40)
	card := VacuumCard{
		AuthIndex:    "p1",
		Class:        ClassPrimary,
		Window:       weekWindow(reset),
		Prediction:   readyPredictExhausted(now + 4*vacuumTestHourMS),
		ObservedAtMS: now,
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: []VacuumCard{card}}), ClassPrimary)
	if primary.Topped.Estimated.M != 1 || primary.Topped.Measured.M != 0 {
		t.Fatalf("topped = %+v, want one estimated and no measured", primary.Topped)
	}
	if len(primary.Gaps) != 1 || primary.Gaps[0].Evidence != EvidenceEstimated {
		t.Fatalf("gaps = %+v, want one estimated gap", primary.Gaps)
	}
	if primary.Gaps[0].FromMS != now+4*vacuumTestHourMS {
		t.Fatalf("estimated gap starts at %d, want the predicted exhaustion", primary.Gaps[0].FromMS)
	}
}

// A disabled card is out until the window resets, and its lane says why. Being
// disabled is its own reason for having no quota (AC-35), not a top: it is not
// counted toward "used up" (AC-56), which only the reading or the prediction can
// establish.
func TestVacuumDisabledCard(t *testing.T) {
	now := vacuumTestNow()
	reset := msAt(vacuumTestBase(), 36)
	card := VacuumCard{
		AuthIndex:    "l1",
		Class:        ClassLabor,
		Window:       weekWindow(reset),
		Prediction:   readyPredictLasts(),
		ObservedAtMS: now,
		IsDisabled:   true,
	}
	labor := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: []VacuumCard{card}}), ClassLabor)
	if len(labor.Gaps) != 1 {
		t.Fatalf("disabled card gaps = %+v, want one", labor.Gaps)
	}
	if labor.Gaps[0].FromMS != now || labor.Gaps[0].ToMS != reset {
		t.Fatalf("disabled gap = %d..%d, want now..reset", labor.Gaps[0].FromMS, labor.Gaps[0].ToMS)
	}
	if labor.Lanes[0].Reason != VacuumReasonDisabled {
		t.Fatalf("lane reason = %q, want disabled", labor.Lanes[0].Reason)
	}
	if labor.Topped.Measured.M != 0 {
		t.Fatalf("disabled card counted as measured topped: %+v, want 0 per AC-56", labor.Topped.Measured)
	}
	if labor.Topped.Estimated.M != 0 {
		t.Fatalf("disabled card counted as estimated topped: %+v, want 0 per AC-56", labor.Topped.Estimated)
	}
}

// A cooling card with a readable recovery instant is out until it recovers.
func TestVacuumCoolingCard(t *testing.T) {
	now := vacuumTestNow()
	recoverAt := now + 3*vacuumTestHourMS
	card := VacuumCard{
		AuthIndex:       "l1",
		Class:           ClassLabor,
		Window:          weekWindow(msAt(vacuumTestBase(), 60)),
		Prediction:      readyPredictLasts(),
		ObservedAtMS:    now,
		CooldownUntilMS: int64Ptr(recoverAt),
	}
	labor := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: []VacuumCard{card}}), ClassLabor)
	if len(labor.Gaps) != 1 {
		t.Fatalf("cooling card gaps = %+v, want one", labor.Gaps)
	}
	if labor.Gaps[0].FromMS != now || labor.Gaps[0].ToMS != recoverAt {
		t.Fatalf("cooling gap = %d..%d, want now..recovery", labor.Gaps[0].FromMS, labor.Gaps[0].ToMS)
	}
	if labor.Lanes[0].Reason != VacuumReasonCooling {
		t.Fatalf("lane reason = %q, want cooling", labor.Lanes[0].Reason)
	}
}

// An imprecise reset still shades a measured top but is kept out of the estimate
// (AC-38).
func TestVacuumImpreciseResetSkipsEstimate(t *testing.T) {
	now := vacuumTestNow()
	window := weekWindow(msAt(vacuumTestBase(), 40))
	window.ResetImprecise = true
	card := VacuumCard{
		AuthIndex:    "p1",
		Class:        ClassPrimary,
		Window:       window,
		Prediction:   readyPredictExhausted(now + 2*vacuumTestHourMS),
		ObservedAtMS: now,
	}
	primary := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: []VacuumCard{card}}), ClassPrimary)
	if len(primary.Gaps) != 0 {
		t.Fatalf("imprecise-reset card drew an estimated gap: %+v", primary.Gaps)
	}
	if primary.Topped.Estimated.M != 0 {
		t.Fatalf("imprecise-reset card counted as estimated top: %+v", primary.Topped.Estimated)
	}
	if primary.Lanes[0].Reason != VacuumReasonResetImprecise {
		t.Fatalf("lane reason = %q, want reset_imprecise", primary.Lanes[0].Reason)
	}
}

// The usable step line reflects how many counted cards can serve at each change,
// ignoring stale and expired cards.
func TestVacuumUsableLineCountsFreshCards(t *testing.T) {
	now := vacuumTestNow()
	resetA := msAt(vacuumTestBase(), 36)
	resetB := msAt(vacuumTestBase(), 48)
	spentA := weekWindow(resetA)
	spentA.IsAtCap = true
	cards := []VacuumCard{
		{AuthIndex: "l1", Class: ClassLabor, Window: spentA, Prediction: readyPredictExhausted(now), ObservedAtMS: now},
		{AuthIndex: "l2", Class: ClassLabor, Window: weekWindow(resetB), Prediction: readyPredictLasts(), ObservedAtMS: now},
		{AuthIndex: "l3", Class: ClassLabor, Window: weekWindow(resetB), Status: VacuumStatusStale},
	}
	labor := classOf(t, ComputeVacuum(VacuumInput{NowMS: now, Cards: cards}), ClassLabor)
	if len(labor.Usable) == 0 {
		t.Fatal("usable line is empty")
	}
	for _, sample := range labor.Usable {
		if sample.AtMS == now && sample.Count != 1 {
			t.Fatalf("usable at now = %d, want 1 (spent out, one fresh in, stale excluded)", sample.Count)
		}
	}
}

// No cards at all: both blocks exist, empty, so the page has a stable shape.
func TestVacuumEmptyClasses(t *testing.T) {
	blocks := ComputeVacuum(VacuumInput{NowMS: vacuumTestNow()})
	if len(blocks) != 2 {
		t.Fatalf("blocks = %d, want primary and labour", len(blocks))
	}
	for _, block := range blocks {
		if block.CardCount != 0 || len(block.Gaps) != 0 || len(block.Actions) != 0 {
			t.Fatalf("empty block = %+v", block)
		}
	}
}
