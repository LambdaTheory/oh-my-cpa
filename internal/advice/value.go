package advice

import (
	"math"
	"sort"
	"strings"
)

// Value compares what each subscription buys: quota gained against dollars
// spent, scaled by the operator's quality factor.
//
// Two rules keep the comparison honest. First, only cards whose grants share a
// unit and period are ranked against each other: "300 credits" and "$300" are
// not the same purchase, and inventing an exchange rate would put a made-up
// number in front of the operator as if it were measured. The one exchange the
// PRD approves - Copilot's 1 AI credit = $0.01 - is applied; nothing else is.
//
// Second, a card missing its price or grant is left out of the order and marked
// with why, rather than ranked at zero. A zero would read as "worthless", which
// is a claim the evidence does not support.

// unitToDollars is the official exchange the PRD allows into the dollar scale.
// It is a whitelist on purpose: a unit absent here has no official conversion,
// so two grants in different units are reported as incomparable instead of
// converted with a rate someone guessed.
var unitToDollars = map[string]float64{
	"ai_credit": 0.01, // Copilot: 1 AI credit = $0.01 (AC-59)
}

// UnitKey is a grant's unit and period. Two grants compare only when both match:
// a weekly dollar grant and a monthly one are not the same rate even in the same
// currency.
type UnitKey struct {
	Unit        string
	PeriodHours float64
}

func (u UnitKey) ComparableTo(other UnitKey) bool { return u == other }

// valueDollarUnit is the unit a convertible grant becomes after exchange.
const valueDollarUnit = "usd"

// ValueCard is one display row for the value comparison: a card carrying its
// subscription's price, per-share grant and quality factor. Several cards may
// share a subscription; each keeps its own row, but the price and grant are the
// subscription's, counted once by the caller (AC-60).
type ValueCard struct {
	AuthIndex string
	// SubscriptionID and IsSubscriptionKnown let the caller repeat the
	// subscription-level facts on each row without Value second-guessing whether
	// the link is real.
	SubscriptionID      string
	IsSubscriptionKnown bool
	// IsPersonal marks a subscription outside the comparison entirely (AC-16).
	IsPersonal bool
	// PriceUSD is the subscription's price. nil means unfilled.
	PriceUSD *float64
	// Grant is the subscription's per-share grant in GrantUnit. nil means
	// unfilled.
	Grant            *float64
	GrantUnit        string
	GrantPeriodHours float64
	// Factor is the operator's quality factor for this subscription.
	Factor float64
	// InputOrder is the caller's stable position, used to break a full tie
	// without depending on map iteration.
	InputOrder int
}

// ValueRow is a card's place in the value comparison. PurchaseRatio and
// EffectiveRatio are filled whenever price and grant are known, even for a row
// that cannot be ranked because its unit differs from its class's.
type ValueRow struct {
	ValueCard
	PurchaseRatio  float64
	EffectiveRatio float64
	Unit           UnitKey
	// IsRanked is true only when this row belongs to the class's single
	// comparable ranking.
	IsRanked bool
	// Reason says why an unranked row was left out (price/grant missing or unit
	// mismatch); empty for a ranked row.
	Reason string
}

// ValueResult is the class's value comparison. Rows lists the ranked rows first,
// in descending effective ratio, then the unranked rows in input order.
type ValueResult struct {
	Rows        []ValueRow
	RankedCount int
	// Unit is the ranking's shared unit, valid only when IsRankable.
	Unit UnitKey
	// IsRankable is true when at least one row can be ranked and every rankable
	// row shares one unit and period.
	IsRankable bool

	// Class-level degradation flags, computed over every non-personal card. The
	// PRD treats "one card in the class left it blank" as the class leaving it
	// blank, so these are class-wide, not per-row.
	HasMissingPrice        bool
	HasMissingGrant        bool
	HasSubscriptionUnknown bool
	HasUnitMismatch        bool
}

// ComputeValue ranks a class's cards by effective ratio.
func ComputeValue(cards []ValueCard) ValueResult {
	rows := make([]ValueRow, 0, len(cards))
	for _, card := range cards {
		if card.IsPersonal {
			continue
		}
		rows = append(rows, buildValueRow(card))
	}

	result := ValueResult{}
	candidateUnits := map[UnitKey]bool{}
	for _, row := range rows {
		if row.ValueCard.PriceUSD == nil || *row.ValueCard.PriceUSD <= 0 {
			result.HasMissingPrice = true
		}
		if row.ValueCard.Grant == nil {
			result.HasMissingGrant = true
		}
		if row.ValueCard.SubscriptionID == "" || !row.ValueCard.IsSubscriptionKnown {
			result.HasSubscriptionUnknown = true
		}
		if row.Reason == "" {
			candidateUnits[row.Unit] = true
		}
	}
	result.HasUnitMismatch = len(candidateUnits) > 1

	// Rank only when every price-and-grant row agrees on one unit. With a
	// mismatch the class is not ordered at all: a ranking that silently placed
	// credits next to dollars would be worse than none.
	if len(candidateUnits) == 1 && !result.HasUnitMismatch {
		for unit := range candidateUnits {
			result.Unit = unit
		}
		result.IsRankable = true
		for i := range rows {
			if rows[i].Reason == "" {
				rows[i].IsRanked = true
			}
		}
	} else if result.HasUnitMismatch {
		for i := range rows {
			if rows[i].Reason == "" {
				rows[i].Reason = ReasonUnitMismatch
			}
		}
	}

	// Ranked rows descend by effective ratio, ties held in input order so the
	// result is stable; unranked rows follow in input order.
	ranked := make([]ValueRow, 0, len(rows))
	unranked := make([]ValueRow, 0, len(rows))
	for _, row := range rows {
		if row.IsRanked {
			ranked = append(ranked, row)
		} else {
			unranked = append(unranked, row)
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].EffectiveRatio != ranked[j].EffectiveRatio {
			return ranked[i].EffectiveRatio > ranked[j].EffectiveRatio
		}
		return ranked[i].InputOrder < ranked[j].InputOrder
	})
	sort.SliceStable(unranked, func(i, j int) bool {
		return unranked[i].InputOrder < unranked[j].InputOrder
	})
	result.Rows = append(ranked, unranked...)
	result.RankedCount = len(ranked)
	return result
}

// buildValueRow computes one row's ratios, marking it unranked with a reason
// when the price or grant is missing.
func buildValueRow(card ValueCard) ValueRow {
	row := ValueRow{
		ValueCard: card,
		Unit: UnitKey{
			Unit:        normalizeUnit(card.GrantUnit),
			PeriodHours: card.GrantPeriodHours,
		},
	}
	if card.PriceUSD == nil || *card.PriceUSD <= 0 {
		row.Reason = ReasonPriceMissing
		return row
	}
	if card.Grant == nil {
		row.Reason = ReasonGrantMissing
		return row
	}

	amount := *card.Grant
	if rate, ok := unitToDollars[row.Unit.Unit]; ok {
		amount *= rate
		row.Unit.Unit = valueDollarUnit
	}
	row.PurchaseRatio = amount / *card.PriceUSD
	row.EffectiveRatio = row.PurchaseRatio * normalizeFactor(card.Factor)
	return row
}

// tieGroups groups consecutive ranked rows whose effective ratios are within
// TieEffectiveRatio of the group's leader. Rows are already sorted descending,
// so comparing each to the leader keeps the span of a group under the threshold
// instead of chaining near-misses into one wide group.
func tieGroups(rows []ValueRow, rankedCount int) [][2]int {
	groups := make([][2]int, 0)
	for start := 0; start < rankedCount; {
		leader := rows[start].EffectiveRatio
		end := start + 1
		for end < rankedCount && leader-rows[end].EffectiveRatio < TieEffectiveRatio {
			end++
		}
		groups = append(groups, [2]int{start, end})
		start = end
	}
	return groups
}

// normalizeUnit folds the spellings a grant unit can take onto one key.
func normalizeUnit(unit string) string {
	normalized := strings.ToLower(strings.TrimSpace(unit))
	normalized = strings.ReplaceAll(normalized, "-", "_")
	normalized = strings.ReplaceAll(normalized, " ", "_")
	for strings.Contains(normalized, "__") {
		normalized = strings.ReplaceAll(normalized, "__", "_")
	}
	return strings.Trim(normalized, "_")
}

// ceilShares is the quantity rule shared by TopUp: enough whole shares to cover
// the gap, never fewer than one. A class can be short on coverage (an
// uncoverable gap) while its quota compares as enough; one share is what closes
// that kind of shortage.
func ceilShares(weightedGap, perShareWeighted float64) int {
	if perShareWeighted <= 0 || math.IsNaN(perShareWeighted) || math.IsInf(perShareWeighted, 0) {
		return 0
	}
	if weightedGap <= 0 {
		return 1
	}
	shares := int(math.Ceil(weightedGap / perShareWeighted))
	if shares < 1 {
		shares = 1
	}
	return shares
}
