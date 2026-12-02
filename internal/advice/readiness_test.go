package advice

import "testing"

const readinessTestDayMS = int64(24 * 60 * 60 * 1000)

func readinessReading(authIndex string, observedAtMS int64, cycles int, periodDays float64, fixed bool) CardReading {
	return CardReading{
		AuthIndex:          authIndex,
		NewestObservedAtMS: observedAtMS,
		HasFixedWindow:     fixed,
		CompleteCycles:     cycles,
		PeriodMS:           int64(periodDays * float64(readinessTestDayMS)),
	}
}

func TestAssessClassNoCards(t *testing.T) {
	got := AssessClass(nil, 1000)
	if got.CardCount != 0 || got.HasFixedWindow {
		t.Fatalf("empty class = %+v, want no cards and no fixed window", got)
	}
}

func TestAssessClassSlowestCardGovernsCycles(t *testing.T) {
	now := int64(10 * readinessTestDayMS)
	cards := []CardReading{
		readinessReading("a", now, 3, 7, true),
		readinessReading("b", now, 1, 30, true),
	}
	got := AssessClass(cards, now)
	if got.SlowestCycles != 1 {
		t.Fatalf("slowest cycles = %d, want 1", got.SlowestCycles)
	}
	if got.StaleCount != 0 {
		t.Fatalf("stale count = %d, want 0", got.StaleCount)
	}
}

func TestAssessClassStaleBoundary(t *testing.T) {
	now := int64(10 * readinessTestDayMS)
	justFresh := readinessReading("a", now-StaleAfter.Milliseconds(), 2, 7, true)
	fresh := AssessClass([]CardReading{justFresh}, now)
	if fresh.StaleCount != 0 {
		t.Fatalf("exactly three days old counted as stale: %+v", fresh)
	}

	stale := AssessClass([]CardReading{readinessReading("a", now-StaleAfter.Milliseconds()-1, 2, 7, true)}, now)
	if stale.StaleCount != 1 || !stale.AllStale {
		t.Fatalf("one millisecond older should be stale: %+v", stale)
	}
	if stale.StaleDays != 3 {
		t.Fatalf("stale days = %d, want 3 (whole days elapsed)", stale.StaleDays)
	}
}

// One stale card used to drag the whole class to "not judged": its old cycle
// count became the slowest card's, and the class said nothing even though two
// fresh cards had months of history. The stale card is now counted and left out
// of the cycle count, and the class is judged from the rest while still saying
// that part of the evidence is missing.
func TestAssessClassStaleCardDoesNotGovernCycles(t *testing.T) {
	now := int64(60 * readinessTestDayMS)
	cards := []CardReading{
		readinessReading("fresh-weekly", now, 4, 7, true),
		readinessReading("fresh-monthly", now, 3, 30, true),
		readinessReading("stale", now-10*readinessTestDayMS, 0, 7, true),
	}

	readiness := AssessClass(cards, now)
	if readiness.SlowestCycles != 3 {
		t.Fatalf("slowest cycles = %d, want 3 from the two fresh cards", readiness.SlowestCycles)
	}
	if readiness.StaleCount != 1 {
		t.Fatalf("stale count = %d, want 1", readiness.StaleCount)
	}
	if readiness.AllStale {
		t.Fatal("class reported as all stale with two fresh cards")
	}
	if !readiness.HasFixedWindow {
		t.Fatal("class lost its fixed window because one card was stale")
	}

	assessment := Judge(readiness, Gates{ModelsKnown: true, GrantFilled: true, PriceFilled: true, SubscriptionKnown: true, UnitsComparable: true})
	if assessment.State != StateDirection {
		t.Fatalf("state = %q, want direction (not judged-unknown)", assessment.State)
	}
	if !containsReason(assessment.Reasons, ReasonReadingsStaleSome) {
		t.Fatalf("reasons = %v, want %s", assessment.Reasons, ReasonReadingsStaleSome)
	}
	if assessment.CanQuantify {
		t.Fatal("class quantified while one card's reading is stale")
	}
}

// The stale reason must also reach a class that is not yet far enough along:
// an empty cell with "2 cards are stale" explains more than a bare countdown.
func TestJudgeNamesStaleCardsBeforeCyclesAreEnough(t *testing.T) {
	readiness := Readiness{CardCount: 3, StaleCount: 2, StaleDays: 5, HasFixedWindow: true, SlowestCycles: 0, DaysToNext: 4}
	assessment := Judge(readiness, Gates{})
	if assessment.State != StateUnknown {
		t.Fatalf("state = %q, want unknown while no complete cycle has run", assessment.State)
	}
	if !containsReason(assessment.Reasons, ReasonReadingsStaleSome) {
		t.Fatalf("reasons = %v, want %s alongside the countdown", assessment.Reasons, ReasonReadingsStaleSome)
	}
	if assessment.DaysToNext != 4 {
		t.Fatalf("days to next = %d, want the countdown kept", assessment.DaysToNext)
	}
}

func containsReason(reasons []string, want string) bool {
	for _, reason := range reasons {
		if reason == want {
			return true
		}
	}
	return false
}

// Six days and an hour must read as six days, not seven: the sentence is "读数
// 断了 N 天" and an operator compares it with the calendar.
func TestAssessClassStaleDaysAreWholeDaysElapsed(t *testing.T) {
	now := int64(100 * readinessTestDayMS)
	sixDaysAndAnHour := now - 6*readinessTestDayMS - 60*60*1000
	got := AssessClass([]CardReading{readinessReading("a", sixDaysAndAnHour, 2, 7, true)}, now)
	if got.StaleDays != 6 {
		t.Fatalf("stale days = %d, want 6", got.StaleDays)
	}
}

func TestAssessClassNeverReadIsStale(t *testing.T) {
	now := int64(10 * readinessTestDayMS)
	got := AssessClass([]CardReading{{AuthIndex: "a", HasFixedWindow: true, CompleteCycles: 0, PeriodMS: readinessTestDayMS}}, now)
	if got.StaleCount != 1 || !got.AllStale {
		t.Fatalf("never-read card should be stale: %+v", got)
	}
}

func TestAssessClassRollingOnlyHasNoFixedWindow(t *testing.T) {
	now := int64(10 * readinessTestDayMS)
	got := AssessClass([]CardReading{readinessReading("a", now, 0, 0, false)}, now)
	if got.HasFixedWindow {
		t.Fatalf("rolling-only class reported a fixed window: %+v", got)
	}
	if got.SlowestCycles != 0 {
		t.Fatalf("rolling window contributed cycles: %+v", got)
	}
}

func TestJudgeOrderedGates(t *testing.T) {
	ready := Readiness{CardCount: 2, SlowestCycles: 3, HasFixedWindow: true}
	allGates := Gates{ModelsKnown: true, GrantFilled: true, PriceFilled: true, SubscriptionKnown: true, UnitsComparable: true}

	if got := Judge(Readiness{}, allGates); got.State != StateUnknown || got.Reasons[0] != ReasonNoCard {
		t.Fatalf("no card: %+v", got)
	}
	if got := Judge(Readiness{CardCount: 2, AllStale: true, StaleCount: 2, HasFixedWindow: true}, allGates); got.Reasons[0] != ReasonReadingsStaleAll {
		t.Fatalf("all stale: %+v", got)
	}
	if got := Judge(Readiness{CardCount: 2, HasFixedWindow: false}, allGates); got.Reasons[0] != ReasonNoFixedWindow {
		t.Fatalf("no fixed window: %+v", got)
	}
	if got := Judge(Readiness{CardCount: 2, HasFixedWindow: true, SlowestCycles: 0, DaysToNext: 3}, allGates); got.State != StateUnknown || got.DaysToNext != 3 {
		t.Fatalf("zero cycles: %+v", got)
	}
	if got := Judge(Readiness{CardCount: 2, HasFixedWindow: true, SlowestCycles: 1, DaysToNext: 2}, allGates); got.State != StateDirection || got.CanQuantify {
		t.Fatalf("one cycle: %+v", got)
	}
	if got := Judge(ready, allGates); got.State != StateDirection || !got.CanQuantify || len(got.Reasons) != 0 {
		t.Fatalf("all gates met should quantify: %+v", got)
	}
}

func TestJudgeDowngradesNameEveryMissingFact(t *testing.T) {
	ready := Readiness{CardCount: 2, SlowestCycles: 3, HasFixedWindow: true, StaleCount: 1}
	got := Judge(ready, Gates{})
	if got.CanQuantify {
		t.Fatal("missing gates still quantified")
	}
	want := []string{
		ReasonReadingsStaleSome,
		ReasonModelsUnknown,
		ReasonGrantMissing,
		ReasonPriceMissing,
		ReasonSubscriptionUnset,
		ReasonUnitMismatch,
	}
	if len(got.Reasons) != len(want) {
		t.Fatalf("reasons = %v, want %v", got.Reasons, want)
	}
	for i := range want {
		if got.Reasons[i] != want[i] {
			t.Fatalf("reasons = %v, want %v", got.Reasons, want)
		}
	}
	if got.State != StateDirection {
		t.Fatalf("state = %q, want direction", got.State)
	}
}

func TestJudgePriceMissingAloneStillGivesADirection(t *testing.T) {
	ready := Readiness{CardCount: 1, SlowestCycles: 2, HasFixedWindow: true}
	gates := Gates{ModelsKnown: true, GrantFilled: true, SubscriptionKnown: true, UnitsComparable: true}
	got := Judge(ready, gates)
	if got.CanQuantify || len(got.Reasons) != 1 || got.Reasons[0] != ReasonPriceMissing {
		t.Fatalf("price missing: %+v", got)
	}
}
