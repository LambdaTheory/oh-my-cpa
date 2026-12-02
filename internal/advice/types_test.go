package advice

import "testing"

// A reason code that is misspelled or duplicated would silently stop matching
// the console's translation and the stored daily result, and nothing else in the
// package would fail.
func TestReasonCodesAreUniqueAndNonEmpty(t *testing.T) {
	seen := make(map[string]bool, len(reasonCodes))
	for _, code := range reasonCodes {
		if code == "" {
			t.Fatal("a reason code is empty")
		}
		if seen[code] {
			t.Fatalf("reason code %q is listed twice", code)
		}
		seen[code] = true
	}
	if len(seen) == 0 {
		t.Fatal("no reason codes are listed")
	}
}

func TestReasonCodesReturnsACopy(t *testing.T) {
	first := ReasonCodes()
	first[0] = "mutated"
	if second := ReasonCodes(); second[0] == "mutated" {
		t.Fatal("ReasonCodes handed out the package's own slice")
	}
}

// Every class must be a value the switch statements elsewhere can match; an
// unclassified card must stay distinguishable from either class.
func TestClassesAreDistinct(t *testing.T) {
	classes := []Class{ClassPrimary, ClassLabor, ClassUnclassified}
	seen := map[Class]bool{}
	for _, class := range classes {
		if class == "" {
			t.Fatal("a class is empty")
		}
		if seen[class] {
			t.Fatalf("class %q is repeated", class)
		}
		seen[class] = true
	}
	if ClassPrimary == ClassLabor || ClassLabor == ClassUnclassified || ClassPrimary == ClassUnclassified {
		t.Fatal("two classes share a value")
	}
}

func TestStatesAreDistinct(t *testing.T) {
	states := []State{StateUnknown, StateDirection, StateAdvice, StateEnough}
	seen := map[State]bool{}
	for _, state := range states {
		if state == "" {
			t.Fatal("a state is empty")
		}
		if seen[state] {
			t.Fatalf("state %q is repeated", state)
		}
		seen[state] = true
	}
}

// The initial limits must stay in an order that makes sense to a reader: a
// class needs more cycles for a full recommendation than for a direction, and
// the stale limit has to be longer than a day so a daily reading is never stale
// the moment it is taken.
func TestLimitsAreCoherent(t *testing.T) {
	if FullAdviceCycles <= DirectionCycles {
		t.Fatalf("full advice needs %d cycles but a direction needs %d", FullAdviceCycles, DirectionCycles)
	}
	if StaleAfter <= MinimumStandardCycle {
		t.Fatalf("a %v stale limit would expire a daily reading immediately", StaleAfter)
	}
	if LowUseMaxUsedPercent <= 0 || LowUseMaxUsedPercent >= 100 {
		t.Fatalf("low-use ceiling %v is not a percentage between 0 and 100", LowUseMaxUsedPercent)
	}
	// "More than half the attempts failed" starts at half: a card whose
	// failures tie its successes still has no working majority.
	if FailureMajorityShare < 0.5 || FailureMajorityShare >= 1 {
		t.Fatalf("failure majority %v must be at least half and below one", FailureMajorityShare)
	}
	if MinTPSSamples <= 0 {
		t.Fatalf("min TPS samples %d is not positive", MinTPSSamples)
	}
	if DaysPerMonth <= DaysPerWeek {
		t.Fatalf("a month (%v days) is not longer than a week (%v days)", DaysPerMonth, DaysPerWeek)
	}
}
