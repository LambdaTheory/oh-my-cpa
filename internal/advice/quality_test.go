package advice

import (
	"math"
	"testing"
)

func TestFoldKeepsBothScales(t *testing.T) {
	got := Fold(100, 0.3)
	if got.Raw != 100 {
		t.Fatalf("raw = %v, want the operator's 100", got.Raw)
	}
	if got.Weighted != 30 {
		t.Fatalf("weighted = %v, want 30 (100 x 0.3)", got.Weighted)
	}
}

// A zero struct field, a negative, or a NaN is "not set", which defaults to one.
// Folding a grant to zero because the field was never initialised would erase a
// subscription from every total.
func TestFoldDefaultsAnUnusableFactorToOne(t *testing.T) {
	for _, factor := range []float64{0, -2, math.NaN()} {
		got := Fold(100, factor)
		if got.Weighted != 100 {
			t.Fatalf("factor %v folded 100 to %v, want the default 1", factor, got.Weighted)
		}
	}
}

func TestWeightedAddSumsEachScale(t *testing.T) {
	got := Fold(100, 1).Add(Fold(100, 0.3))
	if got.Raw != 200 || got.Weighted != 130 {
		t.Fatalf("got %+v, want raw 200 and weighted 130", got)
	}
}

// A class with spare quota has no gap on either scale: the shortfall floors at
// zero, so a surplus cannot be spent as a negative purchase.
func TestShortfallFloorsAtZero(t *testing.T) {
	spare := Shortfall(Fold(150, 1), Fold(200, 1))
	if spare.Raw != 0 || spare.Weighted != 0 {
		t.Fatalf("surplus produced %+v, want zero", spare)
	}
	if spare.HasWeighted() {
		t.Fatal("a floored shortfall still reports a weighted gap")
	}

	short := Shortfall(Fold(200, 1), Fold(180, 1))
	if short.Raw != 20 || short.Weighted != 20 || !short.HasWeighted() {
		t.Fatalf("got %+v, want a gap of 20", short)
	}
}

// The same input scaled by 0.3 on both sides shrinks the gap proportionally:
// need and held travel on the same factor, so the shortfall is 0.3 of the raw
// one instead of flipping between raw and weighted.
func TestShortfallScalesOnBothSides(t *testing.T) {
	raw := Shortfall(Fold(200, 1), Fold(180, 1))
	scaled := Shortfall(Fold(200, 0.3), Fold(180, 0.3))
	if scaled.Raw != 20 {
		t.Fatalf("raw gap = %v, want 20 unchanged by the factor", scaled.Raw)
	}
	if !almostEqual(scaled.Weighted, 6) {
		t.Fatalf("weighted gap = %v, want 6 (20 x 0.3)", scaled.Weighted)
	}
	if !almostEqual(scaled.Weighted, raw.Weighted*0.3) {
		t.Fatalf("weighted gap %v is not 0.3 of the raw gap %v", scaled.Weighted, raw.Weighted)
	}
}

func TestResolveQuality(t *testing.T) {
	cases := []struct {
		raw    string
		factor float64
		isSet  bool
	}{
		{"", 1, false},
		{"  ", 1, false},
		{"0.3", 0.3, true},
		{" 1.5 ", 1.5, true},
		{"0", 1, false},
		{"-1", 1, false},
		{"abc", 1, false},
	}
	for _, tc := range cases {
		got := ResolveQuality(tc.raw)
		if !almostEqual(got.Factor, tc.factor) || got.IsSet != tc.isSet {
			t.Fatalf("ResolveQuality(%q) = %+v, want factor %v set %v", tc.raw, got, tc.factor, tc.isSet)
		}
	}
}

// almostEqual is the small tolerance the value and quality tests share; exact
// float comparison would fail on 0.3 x 20.
func almostEqual(a, b float64) bool {
	const epsilon = 1e-9
	difference := a - b
	if difference < 0 {
		difference = -difference
	}
	return difference <= epsilon
}
