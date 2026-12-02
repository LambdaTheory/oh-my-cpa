package advice

import (
	"math"
	"strconv"
	"strings"
)

// Quality folds granted quota onto one comparison scale (D10 option B).
//
// The operator's quality factor is a subjective "how smart is this card's model
// against my reference", defaulting to 1. The PRD compares demand, held quota,
// a class's share and any top-up on that same scale, because a scheme that
// counts existing quota raw and a purchase scaled by its factor lets the same
// subscription look enough or short depending on which side the factor landed
// on. Every number here therefore travels as a Weighted pair: the raw amount the
// operator or vendor stated, and that amount times its factor. The page shows
// both so the weighted value is never mistaken for a real grant.
//
// A factor is only ever a comparison, never a promise of "this many tokens of
// work". When the operator's scale cannot support that equivalence, QualityMode
// says so and the caller orders cards without quoting a quantity or a purchase.

// QualityMode is how far a quality factor may be used in one class.
type QualityMode string

const (
	// QualityComparable is the default: the factor folds grants onto one
	// countable scale, so quantity and purchase can be quoted (D10=B).
	QualityComparable QualityMode = "comparable"
	// QualityRankOnly is the fallback for a scale that can only order cards: the
	// factor sorts value but the class quotes no amount and no purchase (5.17).
	QualityRankOnly QualityMode = "rank_only"
)

// WeightedAmount is one number on both scales. Raw is what the operator or
// vendor stated; Weighted is Raw times the card's quality factor. They are equal
// only when the factor is 1, and the two are never added or subtracted against
// each other.
type WeightedAmount struct {
	Raw      float64
	Weighted float64
}

// Fold returns an amount with its weighted twin under one factor. A non-positive
// or non-finite factor is a missing value, not zero quality, so it folds as 1:
// the operator left the field alone and the default applies.
func Fold(raw, factor float64) WeightedAmount {
	return WeightedAmount{Raw: raw, Weighted: raw * normalizeFactor(factor)}
}

// Add sums two amounts on each scale independently. It is used to build a
// class's held quota, where each subscription's grant is folded by its own factor
// before the totals are added.
func (a WeightedAmount) Add(b WeightedAmount) WeightedAmount {
	return WeightedAmount{Raw: a.Raw + b.Raw, Weighted: a.Weighted + b.Weighted}
}

// Shortfall is need minus held on each scale, floored at zero: a class with
// spare quota has no gap, and a negative gap would turn into a credit the
// purchase arithmetic would spend.
func Shortfall(need, held WeightedAmount) WeightedAmount {
	return WeightedAmount{
		Raw:      math.Max(0, need.Raw-held.Raw),
		Weighted: math.Max(0, need.Weighted-held.Weighted),
	}
}

// HasWeighted reports whether a weighted gap is positive, i.e. the class is
// short on the comparison scale.
func (a WeightedAmount) HasWeighted() bool { return a.Weighted > 0 }

// QualityView is one card's quality factor as the fill-price panel and the value
// comparison read it.
type QualityView struct {
	// Factor is the effective factor after defaulting: 1 when unset.
	Factor float64
	// IsSet says the operator filled the field, so the page may label it
	// "老板填" rather than showing the default as if it were a value.
	IsSet bool
}

// ResolveQuality normalises what the panel might hand over. An empty string, a
// non-positive number, or NaN all read as "not set", defaulting to 1. Zero and
// negatives are rejected rather than clamped to a tiny epsilon: the PRD says the
// factor is a number greater than zero, and guessing what a 0 meant would put a
// card at the bottom of every comparison on a typo.
func ResolveQuality(raw string) QualityView {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return QualityView{Factor: 1}
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return QualityView{Factor: 1}
	}
	return QualityView{Factor: value, IsSet: true}
}

// normalizeFactor turns any unusable factor into the default of 1, so a zero
// struct field or a stray negative never silently zeroes a grant.
func normalizeFactor(factor float64) float64 {
	if math.IsNaN(factor) || math.IsInf(factor, 0) || factor <= 0 {
		return 1
	}
	return factor
}
