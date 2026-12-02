package advice

import "testing"

func valueCard(authIndex string, price, grant float64, factor float64, order int) ValueCard {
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

// The boss's example: A spends $100 for $300 (ratio 3.0); B spends $10 for $100
// (ratio 10.0). At B's factor 0.3 the two effective ratios are equal and tied.
func TestValueBossExampleTieAtThirdFactor(t *testing.T) {
	result := ComputeValue([]ValueCard{
		valueCard("A", 100, 300, 1, 0),
		valueCard("B", 10, 100, 0.3, 1),
	})
	if !result.IsRankable || len(result.Rows) != 2 {
		t.Fatalf("expected two ranked rows, got %+v", result)
	}
	if !almostEqual(result.Rows[0].PurchaseRatio, 3.0) || !almostEqual(result.Rows[1].PurchaseRatio, 10.0) {
		t.Fatalf("purchase ratios = %v,%v, want 3.0 then 10.0 in input order before sort",
			result.Rows[0].PurchaseRatio, result.Rows[1].PurchaseRatio)
	}
	if !almostEqual(result.Rows[0].EffectiveRatio, 3.0) || !almostEqual(result.Rows[1].EffectiveRatio, 3.0) {
		t.Fatalf("effective ratios = %v,%v, want 3.0 and 3.0",
			result.Rows[0].EffectiveRatio, result.Rows[1].EffectiveRatio)
	}
	groups := tieGroups(result.Rows, result.RankedCount)
	if len(groups) != 1 || groups[0] != [2]int{0, 2} {
		t.Fatalf("tie groups = %v, want one group covering both rows", groups)
	}
}

// Above 0.3, B is more cost-effective and ranks first; below 0.3, A does.
func TestValueThirdFactorIsTheCrossover(t *testing.T) {
	above := ComputeValue([]ValueCard{
		valueCard("A", 100, 300, 1, 0),
		valueCard("B", 10, 100, 0.5, 1),
	})
	if above.Rows[0].AuthIndex != "B" {
		t.Fatalf("at 0.5, first row = %s, want B", above.Rows[0].AuthIndex)
	}
	below := ComputeValue([]ValueCard{
		valueCard("A", 100, 300, 1, 0),
		valueCard("B", 10, 100, 0.2, 1),
	})
	if below.Rows[0].AuthIndex != "A" {
		t.Fatalf("at 0.2, first row = %s, want A", below.Rows[0].AuthIndex)
	}
}

// Ties are within 0.05 of the group leader: just inside groups, just outside
// does not.
func TestTieGroupsUsePointZeroFive(t *testing.T) {
	rows := []ValueRow{
		{EffectiveRatio: 3.0},
		{EffectiveRatio: 2.951}, // within 0.05 of the leader
		{EffectiveRatio: 2.94},  // more than 0.05 below: a new group
	}
	groups := tieGroups(rows, len(rows))
	if len(groups) != 2 || groups[0] != [2]int{0, 2} || groups[1] != [2]int{2, 3} {
		t.Fatalf("tie groups = %v, want [0 2] and [2 3]", groups)
	}
}

// A grant in credits and one in dollars are not ranked together; the class
// reports the mismatch instead of inventing a rate.
func TestValueUnitMismatchSkipsRanking(t *testing.T) {
	dollars := valueCard("A", 100, 300, 1, 0)
	credits := valueCard("B", 10, 100, 1, 1)
	credits.GrantUnit = "credit"

	result := ComputeValue([]ValueCard{dollars, credits})
	if result.IsRankable {
		t.Fatal("a dollar card and a credit card were ranked together")
	}
	if !result.HasUnitMismatch {
		t.Fatal("unit mismatch not flagged")
	}
	for _, row := range result.Rows {
		if row.IsRanked || row.Reason != ReasonUnitMismatch {
			t.Fatalf("row %s = %+v, want unranked with a mismatch reason", row.AuthIndex, row)
		}
	}
}

// Copilot's official 1 AI credit = $0.01 is the one conversion allowed, so an
// AI-credit grant compares with a dollar grant on the same scale.
func TestValueCopilotCreditConvertsToDollars(t *testing.T) {
	copilot := valueCard("copilot", 100, 300, 1, 0)
	copilot.GrantUnit = "AI credit"
	copilot.SubscriptionID = "sub-copilot"
	copilot.IsSubscriptionKnown = true

	result := ComputeValue([]ValueCard{
		copilot,
		valueCard("usd", 100, 3, 1, 1),
	})
	if !result.IsRankable {
		t.Fatal("a converted AI-credit grant did not compare with dollars")
	}
	if result.Unit.Unit != "usd" {
		t.Fatalf("ranking unit = %q, want usd after conversion", result.Unit.Unit)
	}
	if !almostEqual(result.Rows[0].PurchaseRatio, 0.03) || !almostEqual(result.Rows[1].PurchaseRatio, 0.03) {
		t.Fatalf("ratios = %v,%v, want 0.03 and 0.03 (300 credits = $3 over $100)",
			result.Rows[0].PurchaseRatio, result.Rows[1].PurchaseRatio)
	}
}

// A card missing its price or its grant is left out with a reason and lifts the
// class-wide "missing" flag; a card with an unconfirmed subscription lifts the
// unconfirmed flag.
func TestValueDegradesOnMissingFacts(t *testing.T) {
	noPrice := valueCard("A", 0, 300, 1, 0)
	noPrice.PriceUSD = nil
	noGrant := valueCard("B", 100, 0, 1, 1)
	noGrant.Grant = nil
	unknownSub := valueCard("C", 100, 300, 1, 2)
	unknownSub.SubscriptionID = ""

	result := ComputeValue([]ValueCard{noPrice, noGrant, unknownSub})
	if !result.HasMissingPrice || !result.HasMissingGrant || !result.HasSubscriptionUnknown {
		t.Fatalf("class flags = %+v, want price, grant and subscription all flagged", result)
	}
	byIndex := map[string]ValueRow{}
	for _, row := range result.Rows {
		byIndex[row.AuthIndex] = row
	}
	if byIndex["A"].Reason != ReasonPriceMissing {
		t.Fatalf("A reason = %q, want %q", byIndex["A"].Reason, ReasonPriceMissing)
	}
	if byIndex["B"].Reason != ReasonGrantMissing {
		t.Fatalf("B reason = %q, want %q", byIndex["B"].Reason, ReasonGrantMissing)
	}
}

// A personal subscription is not compared at all: it does not appear, and it
// does not trip the class's missing-fact flags (it is out of scope, not blank).
func TestValueExcludesPersonal(t *testing.T) {
	personal := valueCard("P", 0, 0, 1, 0)
	personal.IsPersonal = true
	personal.PriceUSD = nil
	personal.Grant = nil

	result := ComputeValue([]ValueCard{personal, valueCard("A", 100, 300, 1, 1)})
	if len(result.Rows) != 1 || result.Rows[0].AuthIndex != "A" {
		t.Fatalf("rows = %+v, want only the company card", result.Rows)
	}
	if result.HasMissingPrice || result.HasMissingGrant {
		t.Fatalf("a personal card lifted class flags: %+v", result)
	}
}

func TestCeilShares(t *testing.T) {
	cases := []struct {
		gap, perShare float64
		want          int
	}{
		{20, 300, 1},  // below one share: one
		{0, 300, 1},   // zero gap but a coverage shortage still buys one
		{300, 100, 3}, // exactly three
		{301, 100, 4}, // one past three rounds up
		{20, 90, 1},   // the 0.3 example: 20 / 90 still one
		{20, 0, 0},    // no per-share amount: cannot quote shares
	}
	for _, tc := range cases {
		if got := ceilShares(tc.gap, tc.perShare); got != tc.want {
			t.Fatalf("ceilShares(%v,%v) = %d, want %d", tc.gap, tc.perShare, got, tc.want)
		}
	}
}
