package advice

import (
	"math"
	"testing"
)

const weekMS = int64(7 * 24 * 60 * 60 * 1000)
const monthMS = int64(30 * 24 * 60 * 60 * 1000)

func cycle(fromMS, toMS int64, amount float64) CycleUsage {
	return CycleUsage{FromMS: fromMS, ToMS: toMS, Amount: amount}
}

// A class that already reports in its own period must come through unchanged:
// no rescaling, no rounding, and a peak that is the mean of the high half.
func TestComputeDemandSamePeriod(t *testing.T) {
	base := int64(0)
	input := DemandInput{
		Cycles: []CycleUsage{
			cycle(base, base+weekMS, 40),
			cycle(base+weekMS, base+2*weekMS, 80),
			cycle(base+2*weekMS, base+3*weekMS, 60),
			cycle(base+3*weekMS, base+4*weekMS, 100),
		},
		ClassPeriodHours: 168,
		NextPeriodFactor: 1,
	}
	got := ComputeDemand(input)
	// Sorted: 40, 60, 80, 100; the high half is 80 and 100.
	if got.Peak != 90 {
		t.Fatalf("peak = %v, want 90", got.Peak)
	}
	if got.Need != 90 {
		t.Fatalf("need = %v, want 90 with factor 1", got.Need)
	}
	if got.CyclesAveraged != 4 {
		t.Fatalf("cycles averaged = %d, want 4", got.CyclesAveraged)
	}
	if got.IsEstimated {
		t.Fatal("a same-period peak with factor 1 was marked estimated")
	}
}

// Three cycles must average the two highest: "the high half" cannot become "the
// single peak" simply because the count is odd.
func TestComputeDemandOddCountUsesTwoHighest(t *testing.T) {
	base := int64(0)
	got := ComputeDemand(DemandInput{
		Cycles: []CycleUsage{
			cycle(base, base+weekMS, 10),
			cycle(base+weekMS, base+2*weekMS, 100),
			cycle(base+2*weekMS, base+3*weekMS, 40),
		},
		ClassPeriodHours: 168,
		NextPeriodFactor: 1,
	})
	if got.Peak != 70 {
		t.Fatalf("peak = %v, want 70 (mean of 100 and 40)", got.Peak)
	}
	if got.CyclesAveraged != 3 {
		t.Fatalf("cycles averaged = %d, want 3", got.CyclesAveraged)
	}
}

// A monthly cycle expressed in a weekly class must be scaled up and rounded up:
// a month of use is a month's worth of demand regardless of the unit it arrived
// in, and rounding down would understate it.
func TestComputeDemandConvertsAndRoundsUp(t *testing.T) {
	got := ComputeDemand(DemandInput{
		Cycles:           []CycleUsage{cycle(0, monthMS, 1000)},
		ClassPeriodHours: 168,
		NextPeriodFactor: 1,
	})
	// 1000 * 168 / 720 = 233.3 -> 234
	if got.Peak != 234 {
		t.Fatalf("peak = %v, want 234 (rounded up from 233.3)", got.Peak)
	}
	if !got.IsEstimated {
		t.Fatal("a rescaled figure was not marked estimated")
	}
}

func TestComputeDemandAppliesNextPeriodFactor(t *testing.T) {
	base := int64(0)
	got := ComputeDemand(DemandInput{
		Cycles:           []CycleUsage{cycle(base, base+weekMS, 100)},
		ClassPeriodHours: 168,
		NextPeriodFactor: 1.25,
	})
	if got.Need != 125 {
		t.Fatalf("need = %v, want 125", got.Need)
	}
	if !got.IsEstimated {
		t.Fatal("a scaled need was not marked estimated")
	}
}

// Only the most recent PeakCycles count. An old, unusually busy month must not
// keep setting today's bill.
func TestComputeDemandUsesOnlyRecentCycles(t *testing.T) {
	cycles := []CycleUsage{}
	for i := 0; i < PeakCycles+3; i++ {
		amount := 50.0
		if i < 3 {
			amount = 1000 // the three oldest, which must be dropped
		}
		from := int64(i) * weekMS
		cycles = append(cycles, cycle(from, from+weekMS, amount))
	}
	got := ComputeDemand(DemandInput{Cycles: cycles, ClassPeriodHours: 168, NextPeriodFactor: 1})
	if got.Peak > 100 {
		t.Fatalf("peak = %v, want the recent 50s, not the old spikes", got.Peak)
	}
	if got.CyclesAveraged != PeakCycles {
		t.Fatalf("cycles averaged = %d, want %d", got.CyclesAveraged, PeakCycles)
	}
}

func TestComputeDemandIgnoresIncompleteAndEmptyCycles(t *testing.T) {
	got := ComputeDemand(DemandInput{
		Cycles: []CycleUsage{
			cycle(0, 0, 500),      // no length
			cycle(0, weekMS, 0),   // no use
			cycle(0, weekMS, -10), // nonsense
			cycle(0, weekMS, 20),
		},
		ClassPeriodHours: 168,
		NextPeriodFactor: 1,
	})
	if got.CyclesAveraged != 1 || got.Peak != 20 {
		t.Fatalf("got %+v, want one usable cycle of 20", got)
	}
}

func TestComputeDemandWithoutCycles(t *testing.T) {
	got := ComputeDemand(DemandInput{ClassPeriodHours: 168, NextPeriodFactor: 1.25})
	if got.CyclesAveraged != 0 || got.Peak != 0 || got.Need != 0 {
		t.Fatalf("got %+v, want an empty demand", got)
	}
	if !got.IsEstimated {
		t.Fatal("an empty demand with a factor should still say it was derived")
	}
}

func TestComputeDemandRejectsNonPositivePeriod(t *testing.T) {
	for _, period := range []float64{0, -168, math.NaN(), math.Inf(1)} {
		if got := ComputeDemand(DemandInput{ClassPeriodHours: period, NextPeriodFactor: 1}); got != (Demand{}) {
			t.Fatalf("period %v produced %+v, want zero demand", period, got)
		}
	}
}

// The class period is the smallest card period: a weekly card in an otherwise
// monthly class cannot hold a month of headroom.
func TestClassPeriodHoursPicksSmallest(t *testing.T) {
	got, ok := ClassPeriodHours([]float64{720, 168, 0, -1, 5})
	if !ok || got != 5 {
		t.Fatalf("ClassPeriodHours = (%v, %v), want (5, true)", got, ok)
	}
	if _, ok := ClassPeriodHours([]float64{0, -1}); ok {
		t.Fatal("no positive period reported as usable")
	}
	if _, ok := ClassPeriodHours(nil); ok {
		t.Fatal("nil periods reported as usable")
	}
}
