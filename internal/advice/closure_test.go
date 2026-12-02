package advice

import "testing"

// A class with two fresh cycles and every gate met, so a test can vary exactly
// one input and see its effect.
func readyGate() Readiness {
	return Readiness{CardCount: 1, SlowestCycles: FullAdviceCycles, HasFixedWindow: true}
}

func allGates() Gates {
	return Gates{
		ModelsKnown:       true,
		GrantFilled:       true,
		PriceFilled:       true,
		SubscriptionKnown: true,
		UnitsComparable:   true,
	}
}

// subscriptionShare is one subscription owned by one class with the given raw
// grant, the shape most tests need.
func subscriptionShare(id string, class Class, grantRaw float64) SubscriptionShare {
	return SubscriptionShare{SubscriptionID: id, GrantRaw: grantRaw, Classes: []Class{class}}
}

// valueCardRaw is a value row with the subscription facts the top-up reads.
func valueCardRaw(authIndex string, price, grant, factor float64, order int) ValueCard {
	return ValueCard{
		AuthIndex:           authIndex,
		SubscriptionID:      "sub-" + authIndex,
		IsSubscriptionKnown: true,
		PriceUSD:            floatPtr(price),
		Grant:               floatPtr(grant),
		GrantUnit:           "usd",
		GrantPeriodHours:    720,
		Factor:              factor,
		InputOrder:          order,
	}
}

// PRD 5.14, first worked example: planning held 100 / needs 150, labour held 200
// / needs 120, no gaps. Labour spends 120 and leaves 80, which planning draws on
// top of its own 100. Planning reaches 180 >= 150: both classes are closed.
func TestClosureFirstExampleBothClosed(t *testing.T) {
	allocation := Allocate(AllocateInput{
		Subscriptions: []SubscriptionShare{
			subscriptionShare("primary", ClassPrimary, 100),
			subscriptionShare("labor", ClassLabor, 200),
		},
		Demand: map[Class]ClassDemand{
			ClassPrimary: {NeedRaw: 150, Factor: 1},
			ClassLabor:   {NeedRaw: 120, Factor: 1},
		},
		LaborCanCover: true,
	})

	if allocation.Labor.Share.Raw != 120 {
		t.Fatalf("labour share = %v, want 120", allocation.Labor.Share.Raw)
	}
	if allocation.Primary.Allowance.Raw != 80 {
		t.Fatalf("planning allowance = %v, want labour's spare 80", allocation.Primary.Allowance.Raw)
	}
	if allocation.Primary.Share.Raw != 180 {
		t.Fatalf("planning share = %v, want 100 + 80 = 180", allocation.Primary.Share.Raw)
	}

	primary := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Coverage:   Coverage{},
		Allocation: allocation.Primary,
		Demand:     Fold(150, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("p", 100, 300, 1, 0)}),
	})
	if !primary.IsClosed || primary.State != StateEnough {
		t.Fatalf("planning = %+v, want closed/enough", primary)
	}
	if primary.TopUp != nil {
		t.Fatalf("a closed class offered a top-up: %+v", primary.TopUp)
	}

	labor := Evaluate(ClassInput{
		Class:      ClassLabor,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: allocation.Labor,
		Demand:     Fold(120, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("l", 100, 300, 1, 0)}),
	})
	if !labor.IsClosed || labor.State != StateEnough {
		t.Fatalf("labour = %+v, want closed/enough", labor)
	}
}

// PRD 5.14, first worked example continued: planning's need rises to 200. It
// still gets 180, a weighted gap of 20, is not closed, and a planning top-up is
// suggested rather than a labour one.
func TestClosureFirstExamplePlanningShort(t *testing.T) {
	allocation := Allocate(AllocateInput{
		Subscriptions: []SubscriptionShare{
			subscriptionShare("primary", ClassPrimary, 100),
			subscriptionShare("labor", ClassLabor, 200),
		},
		Demand: map[Class]ClassDemand{
			ClassPrimary: {NeedRaw: 200, Factor: 1},
			ClassLabor:   {NeedRaw: 120, Factor: 1},
		},
		LaborCanCover: true,
	})
	if allocation.Primary.Share.Raw != 180 {
		t.Fatalf("planning share = %v, want 180", allocation.Primary.Share.Raw)
	}

	verdict := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: allocation.Primary,
		Demand:     Fold(200, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("card-a", 100, 300, 1, 0)}),
	})
	if verdict.IsClosed || verdict.State != StateAdvice {
		t.Fatalf("planning = %+v, want open/advice", verdict)
	}
	if !almostEqual(verdict.Gap.Weighted, 20) {
		t.Fatalf("gap = %v, want 20", verdict.Gap.Weighted)
	}
	if verdict.TopUp == nil {
		t.Fatal("expected a planning top-up")
	}
	if verdict.TopUp.Side != ClassPrimary {
		t.Fatalf("top-up side = %q, want primary", verdict.TopUp.Side)
	}
	if verdict.TopUp.AuthIndex != "card-a" || verdict.TopUp.Shares != 1 {
		t.Fatalf("top-up = %+v, want card-a, 1 share", verdict.TopUp)
	}
	if verdict.TopUp.CostUSD == nil || *verdict.TopUp.CostUSD != 100 {
		t.Fatalf("cost = %v, want $100", verdict.TopUp.CostUSD)
	}
	if verdict.TopUp.GainWeighted == nil || *verdict.TopUp.GainWeighted != 300 {
		t.Fatalf("gain weighted = %v, want 300", verdict.TopUp.GainWeighted)
	}
}

// PRD 5.14 / AC-51: one subscription of 100 is shared by a planning card and a
// labour card; each needs 60. Labour draws 60 first, planning gets the other 40,
// a gap of 20. Labour closes; planning does not and is the side to top up.
func TestClosureCrossClassSubscription(t *testing.T) {
	allocation := Allocate(AllocateInput{
		Subscriptions: []SubscriptionShare{
			{SubscriptionID: "shared", GrantRaw: 100, Classes: []Class{ClassPrimary, ClassLabor}},
		},
		Demand: map[Class]ClassDemand{
			ClassPrimary: {NeedRaw: 60, Factor: 1},
			ClassLabor:   {NeedRaw: 60, Factor: 1},
		},
		LaborCanCover: true,
	})
	if allocation.Labor.Share.Raw != 60 {
		t.Fatalf("labour share = %v, want 60 (drawn from the shared pool)", allocation.Labor.Share.Raw)
	}
	if allocation.Primary.Share.Raw != 40 {
		t.Fatalf("planning share = %v, want the remaining 40", allocation.Primary.Share.Raw)
	}

	labor := Evaluate(ClassInput{
		Class:      ClassLabor,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: allocation.Labor,
		Demand:     Fold(60, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("l", 100, 300, 1, 0)}),
	})
	if !labor.IsClosed {
		t.Fatalf("labour = %+v, want closed (60 >= 60)", labor)
	}

	primary := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: allocation.Primary,
		Demand:     Fold(60, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("p", 100, 300, 1, 0)}),
	})
	if primary.IsClosed || !almostEqual(primary.Gap.Weighted, 20) {
		t.Fatalf("planning = %+v, want open with a gap of 20", primary)
	}
	if primary.TopUp == nil || primary.TopUp.Side != ClassPrimary {
		t.Fatalf("planning top-up = %+v, want side primary", primary.TopUp)
	}
}

// The count is per subscription, not per card: one subscription of 100 split by
// two cards (one per class) is one 100 pool, not 200.
func TestAllocateCountsEachSubscriptionOnce(t *testing.T) {
	allocation := Allocate(AllocateInput{
		Subscriptions: []SubscriptionShare{
			{SubscriptionID: "shared", GrantRaw: 100, Classes: []Class{ClassPrimary, ClassLabor}},
		},
		Demand: map[Class]ClassDemand{
			ClassPrimary: {NeedRaw: 10, Factor: 1},
			ClassLabor:   {NeedRaw: 10, Factor: 1},
		},
		LaborCanCover: true,
	})
	// Labour takes 10, planning gets the remaining 90 from the one 100 pool.
	if allocation.Labor.Share.Raw != 10 || allocation.Primary.Share.Raw != 90 {
		t.Fatalf("labour/planning = %v/%v, want 10/90 from one 100 subscription",
			allocation.Labor.Share.Raw, allocation.Primary.Share.Raw)
	}
}

// D9=B: labour does not cover planning. Labour's spare 80 stays in labour, so
// planning keeps only its own 100 and is short of its 200 need by 100.
func TestAllocateWithoutCoverKeepsLaborSpare(t *testing.T) {
	allocation := Allocate(AllocateInput{
		Subscriptions: []SubscriptionShare{
			subscriptionShare("primary", ClassPrimary, 100),
			subscriptionShare("labor", ClassLabor, 200),
		},
		Demand: map[Class]ClassDemand{
			ClassPrimary: {NeedRaw: 200, Factor: 1},
			ClassLabor:   {NeedRaw: 120, Factor: 1},
		},
		LaborCanCover: false,
	})
	if allocation.Primary.Allowance.Raw != 0 {
		t.Fatalf("allowance = %v, want 0 when labour cannot cover", allocation.Primary.Allowance.Raw)
	}
	if allocation.Primary.Share.Raw != 100 {
		t.Fatalf("planning share = %v, want its own 100 only", allocation.Primary.Share.Raw)
	}
}

// PRD 5.14 / AC-61: scaling every factor in a class to 0.3 scales its need and
// its share together, so the closure verdict does not move. The weighted gap is
// 0.3 of the raw gap, and the class stays open.
func TestClosureVerdictInvariantUnderUniformFactor(t *testing.T) {
	rawAllocation := Allocate(AllocateInput{
		Subscriptions: []SubscriptionShare{
			subscriptionShare("primary", ClassPrimary, 100),
			subscriptionShare("labor", ClassLabor, 200),
		},
		Demand: map[Class]ClassDemand{
			ClassPrimary: {NeedRaw: 200, Factor: 1},
			ClassLabor:   {NeedRaw: 120, Factor: 1},
		},
		LaborCanCover: true,
	})
	raw := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: rawAllocation.Primary,
		Demand:     Fold(200, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("card-a", 100, 300, 1, 0)}),
	})

	scaledAllocation := Allocate(AllocateInput{
		Subscriptions: []SubscriptionShare{
			subscriptionShare("primary", ClassPrimary, 100),
			subscriptionShare("labor", ClassLabor, 200),
		},
		Demand: map[Class]ClassDemand{
			ClassPrimary: {NeedRaw: 200, Factor: 0.3},
			ClassLabor:   {NeedRaw: 120, Factor: 0.3},
		},
		LaborCanCover: true,
	})
	scaled := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: scaledAllocation.Primary,
		Demand:     Fold(200, 0.3),
		Value:      ComputeValue([]ValueCard{valueCardRaw("card-a", 100, 300, 0.3, 0)}),
	})

	if raw.IsClosed != scaled.IsClosed {
		t.Fatalf("closure flipped under a uniform 0.3: raw closed=%v, scaled closed=%v", raw.IsClosed, scaled.IsClosed)
	}
	if scaled.IsClosed {
		t.Fatal("the example should be open, not closed")
	}
	if !almostEqual(scaled.Gap.Weighted, raw.Gap.Weighted*0.3) {
		t.Fatalf("scaled gap = %v, want %v (0.3 of raw)", scaled.Gap.Weighted, raw.Gap.Weighted*0.3)
	}
	// The raw grant is unchanged by the factor; the weighted gain shrinks.
	if scaled.TopUp == nil || scaled.TopUp.GainRaw == nil || *scaled.TopUp.GainRaw != 300 {
		t.Fatalf("scaled top-up gain raw = %+v, want 300 unchanged", scaled.TopUp)
	}
	if !almostEqual(*scaled.TopUp.GainWeighted, 90) {
		t.Fatalf("scaled gain weighted = %v, want 90 (300 x 0.3)", *scaled.TopUp.GainWeighted)
	}
}

// AC-46 tie: A ($100/300, factor 1) and B ($10/100, factor 0.3) both sit at 3.0.
// The tie goes to the higher factor, A, for one share, $100.
func TestTopUpTieBreaksTowardHigherFactor(t *testing.T) {
	value := ComputeValue([]ValueCard{
		valueCardRaw("A", 100, 300, 1, 0),
		valueCardRaw("B", 10, 100, 0.3, 1),
	})
	verdict := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: ClassAllocation{Share: Fold(0, 1)},
		Demand:     Fold(300, 1),
		Value:      value,
	})
	if verdict.TopUp == nil || verdict.TopUp.AuthIndex != "A" {
		t.Fatalf("top-up = %+v, want card A by the higher factor", verdict.TopUp)
	}
	if verdict.TopUp.Shares != 1 || *verdict.TopUp.CostUSD != 100 {
		t.Fatalf("top-up = 1 share at $100, got %+v", verdict.TopUp)
	}
}

// Tie-break, "fewest shares" step: equal ratios and equal factors, but B's
// smaller grant needs more shares to cover the gap, so A (fewer shares) wins.
func TestTopUpTieBreaksTowardFewestShares(t *testing.T) {
	// A: $100 for 1000 (ratio 10). B: $10 for 100 (ratio 10). Gap 1500.
	value := ComputeValue([]ValueCard{
		valueCardRaw("B", 10, 100, 1, 0),
		valueCardRaw("A", 100, 1000, 1, 1),
	})
	verdict := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: ClassAllocation{Share: Fold(0, 1)},
		Demand:     Fold(1500, 1),
		Value:      value,
	})
	if verdict.TopUp == nil || verdict.TopUp.AuthIndex != "A" {
		t.Fatalf("top-up = %+v, want card A (fewer shares: 2 vs 15)", verdict.TopUp)
	}
	if verdict.TopUp.Shares != 2 {
		t.Fatalf("shares = %d, want 2", verdict.TopUp.Shares)
	}
}

// Degradation: an unknown subscription still gets the side, but no shares or
// money (AC-60).
func TestTopUpUnknownSubscriptionGivesSideOnly(t *testing.T) {
	unknown := valueCardRaw("A", 100, 300, 1, 0)
	unknown.SubscriptionID = ""
	unknown.IsSubscriptionKnown = false
	value := ComputeValue([]ValueCard{unknown})

	verdict := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: ClassAllocation{Share: Fold(0, 1)},
		Demand:     Fold(150, 1),
		Value:      value,
	})
	if verdict.State != StateDirection {
		t.Fatalf("state = %q, want direction", verdict.State)
	}
	if verdict.TopUp == nil || verdict.TopUp.Side != ClassPrimary || verdict.TopUp.Shares != 0 || verdict.TopUp.CostUSD != nil {
		t.Fatalf("top-up = %+v, want side primary only", verdict.TopUp)
	}
}

// Degradation: a missing price gives the side only - the PRD withholds the card,
// the quantity and the money when any purchase fact is missing.
func TestTopUpMissingPriceDropsCost(t *testing.T) {
	noPrice := valueCardRaw("A", 100, 300, 1, 0)
	noPrice.PriceUSD = nil
	value := ComputeValue([]ValueCard{noPrice})

	verdict := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: ClassAllocation{Share: Fold(0, 1)},
		Demand:     Fold(150, 1),
		Value:      value,
	})
	if verdict.State != StateDirection {
		t.Fatalf("state = %q, want direction when the price is missing", verdict.State)
	}
	if verdict.TopUp == nil || verdict.TopUp.Side != ClassPrimary ||
		verdict.TopUp.AuthIndex != "" || verdict.TopUp.Shares != 0 || verdict.TopUp.CostUSD != nil {
		t.Fatalf("top-up = %+v, want side primary only", verdict.TopUp)
	}
}

// The ordered gate stops a class with no cards, no readings, or too few cycles
// before it ever looks at coverage or quota.
func TestEvaluateStopsAtTheGate(t *testing.T) {
	noCard := Evaluate(ClassInput{Class: ClassPrimary, Readiness: Readiness{}})
	if noCard.State != StateUnknown || len(noCard.Reasons) != 1 || noCard.Reasons[0] != ReasonNoCard {
		t.Fatalf("no-card = %+v, want unknown/no_card", noCard)
	}

	stale := Evaluate(ClassInput{Class: ClassPrimary, Readiness: Readiness{CardCount: 1, AllStale: true, HasFixedWindow: true}})
	if stale.State != StateUnknown || stale.Reasons[0] != ReasonReadingsStaleAll {
		t.Fatalf("stale = %+v, want unknown/readings_stale_all", stale)
	}

	fewCycles := Evaluate(ClassInput{Class: ClassPrimary, Readiness: Readiness{CardCount: 1, SlowestCycles: 0, HasFixedWindow: true}})
	if fewCycles.State != StateUnknown {
		t.Fatalf("few-cycles = %+v, want unknown", fewCycles)
	}
}

// A class that is enough on quota but has an uncoverable gap is not closed; the
// gap answers the coverage shortfall with one share even though the quota gap is
// zero.
func TestClosureCoverageGapStillNotClosed(t *testing.T) {
	verdict := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Coverage:   Coverage{HasUncoverableGap: true},
		Allocation: ClassAllocation{Share: Fold(1000, 1)},
		Demand:     Fold(150, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("A", 100, 300, 1, 0)}),
	})
	if verdict.IsClosed || verdict.State != StateAdvice {
		t.Fatalf("verdict = %+v, want open/advice despite ample quota", verdict)
	}
	if verdict.Gap.Weighted != 0 {
		t.Fatalf("quota gap = %v, want 0 (quota is ample)", verdict.Gap.Weighted)
	}
	if verdict.TopUp == nil || verdict.TopUp.Shares != 1 {
		t.Fatalf("top-up = %+v, want one share to close the coverage gap", verdict.TopUp)
	}
}

// M-1: when the cards' grants use units with no official conversion, the quota
// half is not compared at all. Ample quota with no gap must not read as
// closed/enough - the class only gets its side, keeping unit_mismatch, and no
// quantity, money or gap is quoted (5.14, AC-47, AC-49). The comparable control
// with the same numbers closes, so only the gate decides the outcome.
func TestEvaluateUnitMismatchJudgesVacancyOnly(t *testing.T) {
	input := ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Coverage:   Coverage{},
		Allocation: ClassAllocation{Share: Fold(1000, 1)},
		Demand:     Fold(150, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("A", 100, 300, 1, 0)}),
	}

	comparable := input
	comparable.Gates = allGates()
	if control := Evaluate(comparable); !control.IsClosed || control.State != StateEnough {
		t.Fatalf("control = %+v, want closed/enough when units are comparable", control)
	}

	degraded := input
	degraded.Gates = allGates()
	degraded.Gates.UnitsComparable = false
	verdict := Evaluate(degraded)
	if verdict.State != StateDirection || verdict.IsClosed {
		t.Fatalf("verdict = %+v, want direction and not closed despite ample quota", verdict)
	}
	if !containsReason(verdict.Reasons, ReasonUnitMismatch) {
		t.Fatalf("reasons = %v, want %q kept", verdict.Reasons, ReasonUnitMismatch)
	}
	if verdict.Gap.HasWeighted() || verdict.TopUp != nil {
		t.Fatalf("verdict = %+v, want no gap and no top-up when the comparison is skipped", verdict)
	}

	gapped := degraded
	gapped.Coverage = Coverage{HasUncoverableGap: true}
	if got := Evaluate(gapped); got.State != StateDirection || got.IsClosed {
		t.Fatalf("verdict with a gap = %+v, want direction and not closed", got)
	}
}

// M-1: an unconfirmed subscription also skips the quota comparison. Ample quota
// with no gap must not read as closed/enough - the class only gets its side,
// keeping subscription_unset, and no quantity or money is quoted (5.14, 5.16,
// AC-47).
func TestEvaluateSubscriptionUnsetJudgesVacancyOnly(t *testing.T) {
	input := ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Coverage:   Coverage{},
		Allocation: ClassAllocation{Share: Fold(1000, 1)},
		Demand:     Fold(150, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("A", 100, 300, 1, 0)}),
	}

	degraded := input
	degraded.Gates = allGates()
	degraded.Gates.SubscriptionKnown = false
	verdict := Evaluate(degraded)
	if verdict.State != StateDirection || verdict.IsClosed {
		t.Fatalf("verdict = %+v, want direction and not closed despite ample quota", verdict)
	}
	if !containsReason(verdict.Reasons, ReasonSubscriptionUnset) {
		t.Fatalf("reasons = %v, want %q kept", verdict.Reasons, ReasonSubscriptionUnset)
	}
	if verdict.Gap.HasWeighted() || verdict.TopUp != nil {
		t.Fatalf("verdict = %+v, want no gap and no top-up when the comparison is skipped", verdict)
	}
}

// S16: an unfilled granted amount is the third degrade of the same rule. When a
// subscription's grant is missing, the class's held amount is incomplete, so the
// quota half is not compared. Ample quota with no gap must not read as
// closed/enough - the class only gets its side, keeping grant_missing, and no
// quantity, money or gap is quoted (5.14, AC-47). The comparable control with the
// same numbers closes, so only the gate decides the outcome.
func TestEvaluateGrantMissingJudgesVacancyOnly(t *testing.T) {
	input := ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Coverage:   Coverage{},
		Allocation: ClassAllocation{Share: Fold(1000, 1)},
		Demand:     Fold(150, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("A", 100, 300, 1, 0)}),
	}

	comparable := input
	comparable.Gates = allGates()
	if control := Evaluate(comparable); !control.IsClosed || control.State != StateEnough {
		t.Fatalf("control = %+v, want closed/enough when the grant is filled", control)
	}

	degraded := input
	degraded.Gates = allGates()
	degraded.Gates.GrantFilled = false
	verdict := Evaluate(degraded)
	if verdict.State != StateDirection || verdict.IsClosed {
		t.Fatalf("verdict = %+v, want direction and not closed despite ample quota", verdict)
	}
	if !containsReason(verdict.Reasons, ReasonGrantMissing) {
		t.Fatalf("reasons = %v, want %q kept", verdict.Reasons, ReasonGrantMissing)
	}
	if verdict.Gap.HasWeighted() || verdict.TopUp != nil {
		t.Fatalf("verdict = %+v, want no gap and no top-up when the comparison is skipped", verdict)
	}
}

// The over-budget notice fires when the suggested cost would push the month past
// its ceiling, and the suggestion is still shown.
func TestTopUpBudgetNotice(t *testing.T) {
	verdict := Evaluate(ClassInput{
		Class:      ClassPrimary,
		Readiness:  readyGate(),
		Gates:      allGates(),
		Allocation: ClassAllocation{Share: Fold(0, 1)},
		Demand:     Fold(200, 1),
		Value:      ComputeValue([]ValueCard{valueCardRaw("A", 100, 300, 1, 0)}),
		BudgetUSD:  floatPtr(150),
		SpentUSD:   100,
	})
	if verdict.TopUp == nil {
		t.Fatal("expected a top-up even when over budget")
	}
	if !verdict.TopUp.IsBudgetExceeded {
		t.Fatalf("budget notice = false, want true ($100 + $100 > $150)")
	}
}
