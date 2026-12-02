package advice

import "math"

// Closure decides whether a class is covered, how shared subscription quota is
// split between the two classes, and - when a class is short - which
// subscription to buy more of.
//
// The arithmetic follows the PRD's ordered gate (5.14). A class with no card, no
// fresh reading, or too few cycles is not judged: it reports why and stops. Only
// then are coverage and quota checked, and both must pass for the class to be
// closed. Labour is computed first because planning's spare allowance depends on
// what labour leaves unused.
//
// The split itself runs in raw quota units: a subscription's grant is physical
// quota, and which class spends it does not change how much of it there is. Each
// class then folds its share by its own quality factor for the comparison, so a
// class whose cards all use one factor scales along with its demand and the
// closure verdict never depends on the factor being 1.

// SubscriptionShare is one subscription as the split sees it: the raw grant, and
// the classes that own a card on it. A subscription is counted once however many
// cards - of either class - hang off it.
type SubscriptionShare struct {
	SubscriptionID string
	// GrantRaw is the subscription's granted amount in raw quota units.
	GrantRaw float64
	// Classes lists the classes that own at least one card on this subscription.
	Classes []Class
}

// ClassDemand is a class's need and the quality factor its demand and shares are
// compared on. The factor defaults to 1 when unset.
type ClassDemand struct {
	NeedRaw float64
	Factor  float64
}

// AllocateInput is one split run.
type AllocateInput struct {
	Subscriptions []SubscriptionShare
	Demand        map[Class]ClassDemand
	// LaborCanCover is D9 option A: labour may stand in for a planning shortfall,
	// so labour's unused exclusive quota becomes planning's allowance. When
	// false, that quota stays in labour and planning receives no allowance.
	LaborCanCover bool
}

// ClassAllocation is one class's share of the shared quota and the allowance it
// receives from the other class.
type ClassAllocation struct {
	// OwnQuota is the class's exclusive share plus its split of any shared
	// subscription, folded by the class's factor.
	OwnQuota WeightedAmount
	// Allowance is quota the other class frees for this one, folded by this
	// class's factor. Labour's allowance is always zero: coverage runs one way.
	Allowance WeightedAmount
	// Share is OwnQuota plus Allowance: what the class may spend on its demand.
	Share WeightedAmount
}

// Allocation is both classes' shares of the shared quota.
type Allocation struct {
	Primary ClassAllocation
	Labor   ClassAllocation
}

// Allocate splits every subscription's grant between the classes that use it.
//
// Labour spends first: its need comes out of its own exclusive quota, then out
// of the shared pool. What labour leaves in its exclusive share becomes
// planning's allowance when labour may cover planning (D9=A). Whatever shared
// pool labour did not draw is planning's, on top of planning's own exclusive
// quota. Each subscription is counted once.
func Allocate(input AllocateInput) Allocation {
	laborDemand := demandOf(input.Demand, ClassLabor)
	primaryDemand := demandOf(input.Demand, ClassPrimary)
	laborFactor := normalizeFactor(laborDemand.Factor)
	primaryFactor := normalizeFactor(primaryDemand.Factor)

	// Exclusive raw quota per class, and the raw pool shared by both.
	var laborExclusiveRaw, primaryExclusiveRaw, sharedRaw float64
	for _, sub := range input.Subscriptions {
		classes := distinctClasses(sub.Classes)
		switch {
		case len(classes) == 0:
			continue
		case len(classes) == 1 && classes[0] == ClassLabor:
			laborExclusiveRaw += sub.GrantRaw
		case len(classes) == 1 && classes[0] == ClassPrimary:
			primaryExclusiveRaw += sub.GrantRaw
		default:
			// Shared: one pool drawn by both classes. Counting it once is the
			// whole point of a subscription-level split.
			sharedRaw += sub.GrantRaw
		}
	}

	// Labour draws its need from its exclusive share first, then the shared pool.
	laborFromExclusive := math.Min(laborExclusiveRaw, laborDemand.NeedRaw)
	laborRemainingNeed := math.Max(0, laborDemand.NeedRaw-laborFromExclusive)
	laborFromShared := math.Min(sharedRaw, laborRemainingNeed)
	laborUsedRaw := laborFromExclusive + laborFromShared

	laborSpareRaw := math.Max(0, laborExclusiveRaw-laborFromExclusive)
	sharedRemainingRaw := math.Max(0, sharedRaw-laborFromShared)

	primaryOwnRaw := primaryExclusiveRaw + sharedRemainingRaw
	allowanceRaw := 0.0
	if input.LaborCanCover {
		allowanceRaw = laborSpareRaw
	}
	primaryShareRaw := primaryOwnRaw + allowanceRaw

	return Allocation{
		Primary: ClassAllocation{
			OwnQuota:  Fold(primaryOwnRaw, primaryFactor),
			Allowance: Fold(allowanceRaw, primaryFactor),
			Share:     Fold(primaryShareRaw, primaryFactor),
		},
		Labor: ClassAllocation{
			OwnQuota:  Fold(laborExclusiveRaw, laborFactor),
			Allowance: WeightedAmount{},
			Share:     Fold(laborUsedRaw, laborFactor),
		},
	}
}

// demandOf reads a class's demand, defaulting a missing entry to zero need at
// factor 1 so a class with no cards does not distort the other's split.
func demandOf(demand map[Class]ClassDemand, class Class) ClassDemand {
	if found, ok := demand[class]; ok {
		return found
	}
	return ClassDemand{Factor: 1}
}

// distinctClasses collapses a subscription's owning classes to at most primary
// and labour, dropping unclassified and duplicates. A card's provider is what
// puts it in a class; unclassified cards never reach the split.
func distinctClasses(classes []Class) []Class {
	seen := map[Class]bool{}
	result := make([]Class, 0, 2)
	for _, class := range classes {
		if class != ClassPrimary && class != ClassLabor {
			continue
		}
		if seen[class] {
			continue
		}
		seen[class] = true
		result = append(result, class)
	}
	return result
}

// Coverage is what the vacuum timeline says about a class's uncoverable gaps.
type Coverage struct {
	// HasUncoverableGap is true when the class has a stretch no card - and, for
	// planning, no labour cover - can serve.
	HasUncoverableGap bool
}

// ClassInput is the evidence one class is judged from. The caller has already
// run the readiness check and the vacuum; Closure only combines them.
type ClassInput struct {
	Class Class
	// Readiness is the ordered gate: cards, fresh readings, complete cycles.
	Readiness Readiness
	// Gates are the operator facts that decide whether a quantity and price can
	// be quoted.
	Gates Gates
	// Coverage is the vacuum timeline's verdict for this class.
	Coverage Coverage
	// Allocation is this class's share of the shared quota.
	Allocation ClassAllocation
	// Demand is this class's need on the folded scale.
	Demand WeightedAmount
	// Value is this class's ranked cards, used only when a top-up is quoted.
	Value ValueResult
	// TopUpBudget is the calendar-month ceiling, nil when unlimited.
	BudgetUSD *float64
	// SpentUSD is what the scope has already spent this month, used only for the
	// over-budget notice.
	SpentUSD float64
}

// Verdict is the user-facing outcome: the state, why, whether closed, the gap,
// and the top-up (if any).
type Verdict struct {
	State    State
	Reasons  []string
	IsClosed bool
	// Gap is the weighted shortfall the top-up answers; zero when closed or when
	// the class is enough on quota but short on coverage.
	Gap   WeightedAmount
	TopUp *TopUp
}

// Evaluate runs the ordered gate and, when it passes, checks coverage and quota.
// Both must pass for the class to be closed; otherwise it is short, and a top-up
// is offered when the evidence supports one.
func Evaluate(input ClassInput) Verdict {
	assessment := Judge(input.Readiness, input.Gates)
	if assessment.State == StateUnknown {
		return Verdict{State: StateUnknown, Reasons: assessment.Reasons}
	}

	reasons := append([]string(nil), assessment.Reasons...)
	if !input.Gates.UnitsComparable || !input.Gates.SubscriptionKnown || !input.Gates.GrantFilled {
		// The quota half cannot be compared, for one of three reasons: the cards'
		// grants are in units with no official conversion, the subscription a card
		// belongs to is unconfirmed (so held amounts cannot be de-duplicated), or
		// a subscription's granted amount is unfilled (so the class's held amount
		// is incomplete). The PRD then judges the class by its vacancy alone (5.14,
		// AC-47, AC-49). No gap is still not a proof of "enough", because the
		// comparison that would prove it was never made, so the class reports a
		// direction and stays open. No shortfall is computed, so the verdict
		// carries no gap and no top-up; a coverage gap does not change the state.
		return Verdict{State: StateDirection, Reasons: reasons}
	}

	gap := Shortfall(input.Demand, input.Allocation.Share)
	isClosed := !input.Coverage.HasUncoverableGap && !gap.HasWeighted()

	verdict := Verdict{Gap: gap, IsClosed: isClosed, Reasons: reasons}
	if isClosed {
		verdict.State = StateEnough
		return verdict
	}

	// A short class always names its side. It quotes a quantity and a price only
	// when the gates allow it and every fact a purchase needs is present; any
	// gap in the evidence leaves a direction, never a half-filled quote.
	verdict.State = StateDirection
	if assessment.CanQuantify {
		verdict.TopUp = planTopUp(input, gap)
		if verdict.TopUp.IsQuoted() {
			verdict.State = StateAdvice
		}
	}
	return verdict
}

// TopUp is a purchase suggestion for a short class.
type TopUp struct {
	// Side is always this class: a short class is topped up.
	Side Class
	// AuthIndex is the card whose subscription is being bought from; the "这一型"
	// of it. Empty when the suggestion is a direction only.
	AuthIndex string
	// SubscriptionID is that card's subscription.
	SubscriptionID string
	// Shares is how many more subscriptions to buy; zero when not quoted.
	Shares int
	// PriceUSD is one share's price; nil when the subscription is unknown or the
	// price is missing.
	PriceUSD *float64
	// CostUSD is Shares x PriceUSD; nil when not quoted.
	CostUSD *float64
	// GainWeighted is Shares x per-share grant x factor; nil when not quoted.
	GainWeighted *float64
	// GainRaw is Shares x per-share grant, without the factor; nil when not
	// quoted.
	GainRaw *float64
	// IsBudgetExceeded is true when CostUSD would push the month past the budget.
	IsBudgetExceeded bool
}

// IsQuoted reports a complete purchase suggestion: a card, a share count and a
// price. A side-only suggestion is the degraded form and fails this.
func (t *TopUp) IsQuoted() bool {
	return t != nil && t.AuthIndex != "" && t.Shares > 0 && t.CostUSD != nil
}

// planTopUp picks the card to buy and quotes shares, cost and gain, or returns a
// side-only suggestion when the facts do not support a quantity.
func planTopUp(input ClassInput, gap WeightedAmount) *TopUp {
	topUp := &TopUp{Side: input.Class}
	if !input.Value.IsRankable || input.Value.RankedCount == 0 {
		// No rankable card: the class can only be pointed at, not priced.
		return topUp
	}

	index := pickTopUpRow(input.Value, gap.Weighted)
	if index < 0 {
		return topUp
	}
	chosen := input.Value.Rows[index]

	// A full quote needs a confirmed subscription, a grant and a price. Without
	// the subscription the per-share grant cannot be attributed (AC-60); without
	// a price the cost cannot be quoted. Either way the PRD reports the side only
	// and withholds the card, the quantity and the money (AC-47).
	if chosen.SubscriptionID == "" || !chosen.IsSubscriptionKnown || chosen.Grant == nil || chosen.PriceUSD == nil {
		return topUp
	}

	topUp.AuthIndex = chosen.AuthIndex
	topUp.SubscriptionID = chosen.SubscriptionID

	perShareRaw := *chosen.Grant
	perShareWeighted := perShareRaw * normalizeFactor(chosen.Factor)
	shares := ceilShares(gap.Weighted, perShareWeighted)
	if shares == 0 {
		return topUp
	}
	topUp.Shares = shares

	gainWeighted := float64(shares) * perShareWeighted
	gainRaw := float64(shares) * perShareRaw
	topUp.GainWeighted = &gainWeighted
	topUp.GainRaw = &gainRaw

	cost := float64(shares) * *chosen.PriceUSD
	topUp.PriceUSD = chosen.PriceUSD
	topUp.CostUSD = &cost
	if input.BudgetUSD != nil {
		topUp.IsBudgetExceeded = input.SpentUSD+cost > *input.BudgetUSD
	}
	return topUp
}

// pickTopUpRow resolves a tie among the highest effective-ratio rows: highest
// quality factor wins, then fewest shares, then the earliest row. Ties are the
// rows within TieEffectiveRatio of the leader, and "fewest shares" depends on the
// gap, which is why it is passed in.
func pickTopUpRow(value ValueResult, weightedGap float64) int {
	groups := tieGroups(value.Rows, value.RankedCount)
	if len(groups) == 0 {
		return -1
	}
	best := groups[0]
	return pickWithGap(value.Rows, best[0], best[1], weightedGap)
}

// pickWithGap breaks a tie among rows [start,end) for a given weighted gap.
// Highest factor wins; then fewest shares; then the earliest row.
func pickWithGap(rows []ValueRow, start, end int, weightedGap float64) int {
	chosen := start
	for i := start + 1; i < end; i++ {
		if rows[i].Factor > rows[chosen].Factor {
			chosen = i
			continue
		}
		if rows[i].Factor < rows[chosen].Factor {
			continue
		}
		want := sharesFor(rows[i], weightedGap)
		have := sharesFor(rows[chosen], weightedGap)
		if want != 0 && (have == 0 || want < have) {
			chosen = i
		}
	}
	return chosen
}

// sharesFor is the share count a row would need for a gap, or 0 when the row's
// grant is unknown.
func sharesFor(row ValueRow, weightedGap float64) int {
	if row.Grant == nil {
		return 0
	}
	return ceilShares(weightedGap, *row.Grant*normalizeFactor(row.Factor))
}
