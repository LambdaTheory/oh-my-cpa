// Package advice computes the subscription advice section.
//
// A card is a credential; it belongs to exactly one class - planning ("primary")
// or labour ("labor") - by the provider that issued it, never by the work it
// happened to do. A class is closed when it has no gap it cannot cover and its
// share of the granted quota is at least its demand; when it is not closed the
// section recommends one card to buy another subscription from.
//
// Everything here is a projection over inputs the caller has already read. The
// package never opens a repository, calls the gateway, or writes CPA
// configuration: the console only displays the result and an operator decides
// what to do with it. Keeping the arithmetic in one place is what lets the same
// verdict feed the page, the evidence panel and the Feishu card without three
// copies drifting apart.
package advice

// Class is the subscription class a card belongs to. Unclassified is not a
// third class of advice: it exists so a card with an unknown provider stays
// visible without being counted as labour or planning.
type Class string

const (
	ClassPrimary Class = "primary"
	ClassLabor   Class = "labor"
	// ClassUnclassified keeps a card with no decided provider out of both
	// classes rather than defaulting it into one.
	ClassUnclassified Class = "unclassified"
)

// State is the single state a class can be shown in. A class has exactly one at
// any moment; mixing two is what makes a reader wonder whether the card is
// closed or merely not judged yet.
type State string

const (
	// StateUnknown: not judged yet - no card, stale readings, or too few
	// complete cycles.
	StateUnknown State = "unknown"
	// StateDirection: judged closed or short, but the evidence does not support
	// a quantity or a price.
	StateDirection State = "direction"
	// StateAdvice: not closed, with a card, quantity and cost to buy.
	StateAdvice State = "advice"
	// StateEnough: closed, nothing to buy.
	StateEnough State = "enough"
)

// EvidenceKind marks where a number came from. The three kinds are never
// interchangeable: a vendor reading may be measured, an extrapolation may be
// estimated, and anything the operator typed is neither.
type EvidenceKind string

const (
	EvidenceMeasured  EvidenceKind = "measured"
	EvidenceEstimated EvidenceKind = "estimated"
	EvidenceOperator  EvidenceKind = "operator"
)

// GapSide names which class is short of quota. The empty value means the class
// is closed.
type GapSide string

const (
	GapNone    GapSide = ""
	GapPrimary GapSide = "primary"
	GapLabor   GapSide = "labor"
)

// PriceStatus tracks how far an operator has confirmed a price. The official
// default is not one of these: it is a catalog value, and the page labels it
// with the catalog's own source.
type PriceStatus string

const (
	PriceUnset    PriceStatus = "unset"
	PriceManual   PriceStatus = "manual"
	PriceVerified PriceStatus = "verified"
)

// GrantSource says whether a granted amount came from a vendor page or from the
// operator. A catalog default is official; a card-level override is operator.
type GrantSource string

const (
	GrantSourceOfficial GrantSource = "official"
	GrantSourceOperator GrantSource = "operator"
)

// Ownership is a subscription's bearer. Company is the default and is shown
// without a label; only personal subscriptions are marked.
type Ownership string

const (
	OwnershipCompany  Ownership = "company"
	OwnershipPersonal Ownership = "personal"
)

// NotInAdviceReason explains why a card is outside both classes' arithmetic.
type NotInAdviceReason string

const (
	// NotInAdviceMetered: the provider bills by usage, so the card has no quota
	// window to reason about.
	NotInAdviceMetered NotInAdviceReason = "metered"
	// NotInAdviceNoReading: the card publishes no quota reading at all.
	NotInAdviceNoReading NotInAdviceReason = "no_reading"
	// NotInAdvicePersonal: the operator marked the subscription personal; it is
	// outside the team's advice.
	NotInAdvicePersonal NotInAdviceReason = "personal"
)

// AlertKind is the three things worth telling an operator without them asking.
type AlertKind string

const (
	AlertExpiring  AlertKind = "expiring"
	AlertExhausted AlertKind = "exhausted"
	AlertStale     AlertKind = "stale"
)

// Reason* are the wire reason codes for a class that is not judged or not fully
// advised. They are spelled once here so the console, the stored daily result
// and the alert card cannot disagree about what a class is missing.
const (
	// ReasonNoCard: no card's provider maps into this class.
	ReasonNoCard = "no_card"
	// ReasonReadingsStaleAll: every card's newest reading is older than the
	// stale limit, so nothing about this class can be judged.
	ReasonReadingsStaleAll = "readings_stale_all"
	// ReasonReadingsStaleSome: some cards are stale. The rest still decide the
	// direction, but the class cannot quote a quantity.
	ReasonReadingsStaleSome = "readings_stale_partial"
	// ReasonNoFixedWindow: no card in the class publishes a standard window of
	// a day or longer, so complete cycles cannot be counted.
	ReasonNoFixedWindow = "no_fixed_window"
	// ReasonModelsUnknown: the gateway did not say which models this class's
	// credentials serve, so its demand cannot be computed.
	ReasonModelsUnknown = "models_unknown"
	// ReasonGrantMissing: a subscription's granted amount is unfilled, so the
	// class's held amount cannot be compared with its demand.
	ReasonGrantMissing = "grant_missing"
	// ReasonPriceMissing: a subscription's price is unfilled, so no quantity or
	// cost can be quoted.
	ReasonPriceMissing = "price_missing"
	// ReasonUnitMismatch: granted amounts use units with no official conversion,
	// so the cards cannot be ranked against each other.
	ReasonUnitMismatch = "unit_mismatch"
	// ReasonSubscriptionUnset: a card has no subscription link, or the link
	// cannot tell a new subscription from another card on the same one.
	ReasonSubscriptionUnset = "subscription_unset"
	// ReasonBudgetExceeded: following the suggestion would spend past the
	// calendar-month budget. The suggestion is still shown.
	ReasonBudgetExceeded = "budget_exceeded"
	// ReasonCapacityUnknown: the window cannot be estimated (rolling window, no
	// used share, no denominator), so capacity is not quoted.
	ReasonCapacityUnknown = "capacity_unknown"
	// ReasonPredictionUnknown: the quota prediction has no verdict for this
	// window yet, so the vacuum timeline draws only the measured part.
	ReasonPredictionUnknown = "prediction_unknown"
	// ReasonUndetermined: a low-use card could not be attributed to any cause
	// because the evidence needed to exclude one is missing.
	ReasonUndetermined = "undetermined"
)

// reasonCodes lists every reason once, in the order above. The test fails on a
// duplicate or a misspelled entry, which is the only way a string constant list
// can be checked mechanically.
var reasonCodes = []string{
	ReasonNoCard,
	ReasonReadingsStaleAll,
	ReasonReadingsStaleSome,
	ReasonNoFixedWindow,
	ReasonModelsUnknown,
	ReasonGrantMissing,
	ReasonPriceMissing,
	ReasonUnitMismatch,
	ReasonSubscriptionUnset,
	ReasonBudgetExceeded,
	ReasonCapacityUnknown,
	ReasonPredictionUnknown,
	ReasonUndetermined,
}

// ReasonCodes returns the wire reason codes. The slice is a copy so a caller
// cannot edit the package's list by sorting or truncating what it received.
func ReasonCodes() []string {
	codes := make([]string, len(reasonCodes))
	copy(codes, reasonCodes)
	return codes
}
