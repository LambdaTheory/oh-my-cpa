package advice

import (
	"math"
	"sort"
)

// A class's demand is the quota it will need in one billing period.
//
// The rule is the high half of the most recent complete cycles: averaging all
// of them would let quiet weeks pull the number down until a busy week looks
// covered, while taking the single busiest cycle would let one spike set a bill
// the team pays every month. The high half keeps both failure modes out.
//
// Periods differ between cards (five hours, a week, a month) and nest, so raw
// cycle amounts cannot be added. Each cycle is first scaled onto the class's own
// aggregation period and rounded up: a demand that rounded down would promise a
// class more headroom than its cycles actually showed.

// CycleUsage is one complete cycle's measured use.
//
// Amount is already "converted by volume" - tokens, dollars or credits as the
// caller normalised them - because a class is only ever compared against itself
// and never against a card carrying a different unit.
type CycleUsage struct {
	FromMS int64
	ToMS   int64
	Amount float64
}

// DemandInput is everything the demand calculation reads. It is a plain
// argument rather than a store handle so the calculation runs without a database
// and serves the daily task and the page from one implementation.
type DemandInput struct {
	// Cycles are complete cycles of this class's cards, in any order.
	Cycles []CycleUsage
	// ClassPeriodHours is the period the demand is expressed in: the class's
	// smallest subscription period, so no card's quota is judged against demand
	// gathered over a longer span than the card resets on.
	ClassPeriodHours float64
	// NextPeriodFactor scales the peak: 1 unchanged, 1.25 slightly more, 2
	// doubled.
	NextPeriodFactor float64
}

// Demand is the class's expected need for one period.
type Demand struct {
	// Peak is the average of the high half of the most recent cycles, in the
	// class period.
	Peak float64
	// Need is Peak scaled by NextPeriodFactor.
	Need float64
	// CyclesAveraged is how many cycles the peak was drawn from; zero means
	// there was nothing to average.
	CyclesAveraged int
	// IsEstimated is true when a conversion or a factor changed the figure, so
	// the page marks it "按量折算" instead of presenting a reading as measured.
	IsEstimated bool
}

// ClassPeriodHours picks the class's aggregation period: the smallest positive
// period among its cards. A class whose slowest-resetting card is monthly still
// expresses demand weekly when one card is weekly, because that card cannot hold
// a month of headroom and comparing it against monthly demand would flatter it.
func ClassPeriodHours(periodHours []float64) (float64, bool) {
	smallest := 0.0
	for _, hours := range periodHours {
		if hours <= 0 || math.IsNaN(hours) || math.IsInf(hours, 0) {
			continue
		}
		if smallest == 0 || hours < smallest {
			smallest = hours
		}
	}
	return smallest, smallest > 0
}

// ComputeDemand returns the class's expected need. It reads no clock and no
// store: the caller supplies the cycles it already read.
func ComputeDemand(input DemandInput) Demand {
	if input.ClassPeriodHours <= 0 || math.IsNaN(input.ClassPeriodHours) || math.IsInf(input.ClassPeriodHours, 0) {
		return Demand{}
	}

	recent := append([]CycleUsage(nil), input.Cycles...)
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].ToMS < recent[j].ToMS })
	if len(recent) > PeakCycles {
		recent = recent[len(recent)-PeakCycles:]
	}

	amounts := make([]float64, 0, len(recent))
	isEstimated := input.NextPeriodFactor != 1
	for _, cycle := range recent {
		hours := float64(cycle.ToMS-cycle.FromMS) / float64(hourMS)
		if hours <= 0 || cycle.Amount <= 0 {
			continue
		}
		// Round the conversion up to a whole unit. A cycle that already ran for
		// the class period needs no conversion, so it does not raise the
		// estimated flag on its own.
		amount := cycle.Amount
		if hours != input.ClassPeriodHours {
			amount = math.Ceil(cycle.Amount * input.ClassPeriodHours / hours)
			isEstimated = true
		}
		amounts = append(amounts, amount)
	}
	if len(amounts) == 0 {
		return Demand{IsEstimated: isEstimated}
	}

	factor := input.NextPeriodFactor
	if factor <= 0 || math.IsNaN(factor) {
		factor = 1
	}
	peak := upperHalfMean(amounts)
	return Demand{
		Peak:           peak,
		Need:           peak * factor,
		CyclesAveraged: len(amounts),
		IsEstimated:    isEstimated,
	}
}

// upperHalfMean averages the higher half of the amounts. An odd count includes
// the median, so three cycles read as the mean of the two highest rather than the
// single highest: "the high half" must not quietly become "the peak".
func upperHalfMean(amounts []float64) float64 {
	sorted := append([]float64(nil), amounts...)
	sort.Sort(sort.Reverse(sort.Float64Slice(sorted)))
	take := (len(sorted) + 1) / 2
	sum := 0.0
	for _, amount := range sorted[:take] {
		sum += amount
	}
	return sum / float64(take)
}
