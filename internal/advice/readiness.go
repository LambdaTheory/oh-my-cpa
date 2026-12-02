package advice

import "time"

// CardReading is what the readiness check needs from one card: when its newest
// reading was taken, and how many complete cycles its judgement window has run.
//
// CompleteCycles is counted by the caller over the card's longest standard
// window of at least a day. A rolling window has no fixed start, so it never
// contributes a cycle and a card that publishes only rolling windows reports
// HasFixedWindow = false.
type CardReading struct {
	AuthIndex          string
	NewestObservedAtMS int64
	HasFixedWindow     bool
	CompleteCycles     int
	// PeriodMS is the judgement window's length, used to say how long until the
	// next cycle completes.
	PeriodMS int64
}

// Readiness summarizes whether a class has enough evidence to be judged.
type Readiness struct {
	CardCount      int
	StaleCount     int
	AllStale       bool
	StaleDays      int
	SlowestCycles  int
	HasFixedWindow bool
	// DaysToNext is how long until the slowest card reaches the next cycle
	// threshold; zero once the class has enough cycles.
	DaysToNext int
}

// AssessClass counts the two things that decide whether a class may speak: how
// many of its cards still have a fresh reading, and how many complete cycles its
// slowest card has run. The slowest card governs, because a class cannot claim
// two cycles of evidence when one of its cards has only seen one.
func AssessClass(cards []CardReading, nowMS int64) Readiness {
	readiness := Readiness{CardCount: len(cards), HasFixedWindow: true}
	if len(cards) == 0 {
		readiness.HasFixedWindow = false
		return readiness
	}

	staleLimitMS := StaleAfter.Milliseconds()
	staleLimitDays := int(StaleAfter / (24 * time.Hour))
	readiness.SlowestCycles = -1
	hasFixed := false
	for _, card := range cards {
		isStale := card.NewestObservedAtMS <= 0
		if !isStale {
			if ageMS := nowMS - card.NewestObservedAtMS; ageMS > staleLimitMS {
				isStale = true
				// Report whole days elapsed. The verdict is "over the limit"; the
				// sentence reads "读数断了 N 天", so three days and a second must
				// not round up to four.
				if days := staleLimitDays + int((ageMS-staleLimitMS)/(24*time.Hour.Milliseconds())); days > readiness.StaleDays {
					readiness.StaleDays = days
				}
			}
		}
		if isStale {
			// A stale card is counted, never measured. Its cycle count is as old
			// as its reading, so letting it set the class's slowest card would
			// hold the whole class at "not judged" until someone refreshes it -
			// the class would go silent because one card did.
			readiness.StaleCount++
			continue
		}
		if !card.HasFixedWindow {
			continue
		}
		hasFixed = true
		if readiness.SlowestCycles < 0 || card.CompleteCycles < readiness.SlowestCycles {
			readiness.SlowestCycles = card.CompleteCycles
			readiness.DaysToNext = daysToThreshold(card, nowMS)
		}
	}
	readiness.HasFixedWindow = hasFixed
	if readiness.SlowestCycles < 0 {
		readiness.SlowestCycles = 0
		readiness.DaysToNext = 0
	}
	readiness.AllStale = readiness.StaleCount == len(cards)
	return readiness
}

// daysToThreshold estimates how many whole days remain before the slowest card
// reaches the next cycle threshold. It is deliberately an over-estimate rather
// than a promise: the page says "还差 N 天", and a number that turns out to be
// short would read as the page having been wrong.
func daysToThreshold(card CardReading, nowMS int64) int {
	target := DirectionCycles
	if card.CompleteCycles >= DirectionCycles {
		target = FullAdviceCycles
	}
	if card.CompleteCycles >= target || card.PeriodMS <= 0 {
		return 0
	}
	remaining := int64(target-card.CompleteCycles) * card.PeriodMS
	if card.NewestObservedAtMS > 0 {
		elapsed := nowMS - card.NewestObservedAtMS
		if elapsed > 0 && elapsed < card.PeriodMS {
			remaining -= elapsed
		}
	}
	if remaining <= 0 {
		return 0
	}
	days := (remaining + time.Hour.Milliseconds()*24 - 1) / (time.Hour.Milliseconds() * 24)
	return int(days)
}

// Gates are the operator-supplied facts that decide whether a judged class may
// quote a quantity and a price. They are separate from Readiness because a
// class can know its own numbers while still lacking a price.
type Gates struct {
	ModelsKnown       bool
	GrantFilled       bool
	PriceFilled       bool
	SubscriptionKnown bool
	UnitsComparable   bool
}

// Assessment is what the readiness check concludes: the state to show, the
// reasons it is not a full recommendation, and whether the evidence supports one.
type Assessment struct {
	State      State
	Reasons    []string
	DaysToNext int
	// CanQuantify is true only when the class has enough cycles and every gate
	// is met; the caller then decides Advice or Enough from closure.
	CanQuantify bool
}

// Judge applies the PRD's ordered gate: no card, then stale readings, then no
// fixed window, then complete cycles, then the downgrade conditions. The order
// matters because each step explains why the next one cannot be asked yet, and
// a later reason would be misleading when an earlier one already holds.
func Judge(readiness Readiness, gates Gates) Assessment {
	if readiness.CardCount == 0 {
		return Assessment{State: StateUnknown, Reasons: []string{ReasonNoCard}}
	}
	if readiness.AllStale {
		return Assessment{State: StateUnknown, Reasons: []string{ReasonReadingsStaleAll}}
	}
	if !readiness.HasFixedWindow {
		return Assessment{State: StateUnknown, Reasons: []string{ReasonNoFixedWindow}}
	}
	// A stale card no longer influences the cycle count, so the class may well
	// be judged from the rest. The fact that some cards were left out still has
	// to reach the reader, and it has to reach them even when the rest are not
	// yet far enough along: "two cards are stale" explains an empty cell better
	// than a bare countdown does.
	assessment := Assessment{State: StateDirection, DaysToNext: readiness.DaysToNext}
	if readiness.StaleCount > 0 {
		assessment.Reasons = append(assessment.Reasons, ReasonReadingsStaleSome)
	}
	if readiness.SlowestCycles < DirectionCycles {
		assessment.State = StateUnknown
		assessment.CanQuantify = false
		return assessment
	}
	if readiness.SlowestCycles < FullAdviceCycles {
		return assessment
	}

	// From two complete cycles on, a missing fact downgrades the class to a
	// direction instead of hiding it: the operator still learns which side is
	// short, and the button names what would let the page say more.
	if !gates.ModelsKnown {
		assessment.Reasons = append(assessment.Reasons, ReasonModelsUnknown)
	}
	if !gates.GrantFilled {
		assessment.Reasons = append(assessment.Reasons, ReasonGrantMissing)
	}
	if !gates.PriceFilled {
		assessment.Reasons = append(assessment.Reasons, ReasonPriceMissing)
	}
	if !gates.SubscriptionKnown {
		assessment.Reasons = append(assessment.Reasons, ReasonSubscriptionUnset)
	}
	if !gates.UnitsComparable {
		assessment.Reasons = append(assessment.Reasons, ReasonUnitMismatch)
	}

	assessment.CanQuantify = len(assessment.Reasons) == 0
	return assessment
}
