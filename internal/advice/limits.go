package advice

import "time"

// Initial limits for the subscription advice section.
//
// These are the PRD's initial values, not operator settings: the fill-price
// panel does not expose them, and changing one is a product decision that has to
// move the PRD with it. They live together so the daily task, the vacuum timeline
// and the page cannot disagree about when a class is stale, underused or worth
// re-deciding.
const (
	// StaleAfter is when a card's newest reading stops counting: after three
	// days the class is drawn from the reading as it stood, but a card that old
	// is not used to decide cycles or coverage.
	StaleAfter = 3 * 24 * time.Hour

	// MinimumStandardCycle is the shortest window that can count a complete
	// cycle. A five-hour window matters for the vacuum timeline but never for
	// how many cycles a class has accumulated.
	MinimumStandardCycle = 24 * time.Hour

	// PeakCycles is how many complete cycles the demand peak averages over;
	// fewer available means all of them.
	PeakCycles = 6

	// LowUseCycles is how many trailing complete cycles must sit below
	// LowUseMaxUsedPercent before a card counts as barely used.
	LowUseCycles = 2

	// LowUseMaxUsedPercent is the ceiling of "barely used" at cycle end.
	LowUseMaxUsedPercent = 20.0

	// FailureMajorityShare is the failure share of a card's attempts that
	// explains its low use as failed calls rather than demand.
	FailureMajorityShare = 0.5

	// LowUseNearZeroSuccesses is the traffic at or below which a card and its
	// class peers count as "all but silent". A card that served a couple of
	// requests beside busy peers is not idle; it is unexplained, and saying so
	// is better than filing it under a cause that does not fit.
	LowUseNearZeroSuccesses = 1

	// ExpiringWithin is how far ahead the expiring alert fires.
	ExpiringWithin = 7 * 24 * time.Hour

	// ExhaustedCyclesForAlert is how many consecutive cycles a group must have
	// a topped card in before the exhausted alert fires.
	ExhaustedCyclesForAlert = 2

	// StableUpdates is how many daily runs must agree before a new verdict
	// replaces the previous one, so a class cannot flip on one noisy day.
	StableUpdates = 3

	// TieEffectiveRatio is how close two cards' effective ratios must be to
	// count as a tie; a tie is broken by quality, then by quantity.
	TieEffectiveRatio = 0.05

	// CapacityMinUsedPercent is the smallest used share an estimate is drawn
	// from: below it, rounding to whole percentage points dominates.
	CapacityMinUsedPercent = 5.0

	// CapacityMinPricedShare is the share of a window's requests that must have
	// a price snapshot before a dollar capacity is quoted.
	CapacityMinPricedShare = 0.95

	// MinTPSSamples is the smallest number of usable requests before a
	// (model, card) throughput is shown at all.
	MinTPSSamples = 20
)

// Complete cycles needed before a class may speak at all, and before it may
// quote a quantity. One cycle is enough for a direction; two plus filled price
// and grant are needed for the full recommendation.
const (
	DirectionCycles  = 1
	FullAdviceCycles = 2
)

// Day counts used to bring different subscription periods onto one scale. A
// month is 30 days and a week 7; conversions round up so a demand is never
// understated.
const (
	DaysPerWeek  = 7.0
	DaysPerMonth = 30.0
)

// hourMS is the millisecond count the volume conversions divide by. It is named
// rather than inlined so a period expressed in hours and one expressed in
// milliseconds cannot drift apart by a factor of 3600.
const hourMS = int64(60 * 60 * 1000)
