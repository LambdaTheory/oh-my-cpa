package advice

import "context"

// CardRecord is one credential as the advice section sees it. The display name
// is the credential's name in the OAuth workspace; the record carries no file
// name, e-mail or key, because nothing in this package may disclose them.
type CardRecord struct {
	AuthIndex   string
	DisplayName string
	Provider    string
	Class       Class
	IsPersonal  bool
	IsDisabled  bool
	PlanID      string
	PlanLabel   string
	PlanWindow  string
	ExpiresAtMS *int64
}

// SubscriptionRecord is the purchase, pricing and granted-quota unit. A card
// points at one; several cards may share it, and then the price, the shared
// grant and any added quantity are counted once (AC-60).
type SubscriptionRecord struct {
	ID                 string
	Label              string
	PriceUSD           *float64
	Currency           string
	BillingPeriodHours float64
	GrantAmount        *float64
	GrantUnit          string
	GrantPeriodHours   float64
	GrantSource        GrantSource
	PriceStatus        PriceStatus
	VerifiedAtMS       *int64
	// QualityFactor is the operator's subjective ratio against their own
	// reference, defaulting to 1. It is never derived from throughput.
	QualityFactor float64
	// HasOwnPools says the subscription meters independent, non-communicating
	// pools: they are counted separately, but that is still one subscription.
	HasOwnPools bool
}

// CatalogEntry is one type - a provider plus a plan - with the vendor's official
// default price and grant, the link and date the operator can check them
// against, and the corrections only a human can make.
type CatalogEntry struct {
	Provider          string
	PlanID            string
	PlanName          string
	WindowKind        string
	PeriodHours       *float64
	OfficialPriceUSD  *float64
	OfficialGrant     *float64
	GrantUnit         string
	GrantPeriodHours  *float64
	OfficialSourceURL string
	OfficialCheckedOn string
	LargerTier        string
	RenewalAtMS       *int64
	Ownership         Ownership
	PlanNameOverride  string
	TierOverride      string
	// PriceStatus and VerifiedAtMS are the operator's own confirmation of the
	// price, separate from the official default above: an official value is not
	// a value the operator has checked for this deployment.
	PriceStatus  PriceStatus
	VerifiedAtMS *int64
}

// AlertSwitches is which of the three alerts the operator wants.
type AlertSwitches struct {
	Expiring  bool
	Exhausted bool
	Stale     bool
}

// Settings is everything the fill-price panel can change. Zero values are the
// defaults the panel shows.
//
// The thresholds a class is judged by are deliberately absent: they are
// compile-time limits (limits.go) the panel does not expose, so keeping them here
// would let a stored row disagree with the code that documents them.
type Settings struct {
	// MonthlyBudgetUSD is a calendar-month ceiling; nil means no ceiling and no
	// over-budget notice.
	MonthlyBudgetUSD *float64
	// NextPeriodUsageFactor scales the demand: 1 unchanged, 1.25 slightly more,
	// 2 doubled.
	NextPeriodUsageFactor float64
	Alerts                AlertSwitches
}

// DefaultNextPeriodUsageFactor is the factor a settings row that never existed
// implies: demand as it is now.
const DefaultNextPeriodUsageFactor = 1.0

// DefaultAlerts is the alert configuration for a deployment that never changed
// it. All three are on because each one only fires when something has actually
// gone wrong.
func DefaultAlerts() AlertSwitches {
	return AlertSwitches{Expiring: true, Exhausted: true, Stale: true}
}

// DefaultSettings is what a reader gets before anyone opens the panel.
func DefaultSettings() Settings {
	return Settings{NextPeriodUsageFactor: DefaultNextPeriodUsageFactor, Alerts: DefaultAlerts()}
}

// DailyResult is one class's verdict for one day. It is stored so the page, the
// evidence panel and the alert card read the same numbers, and so a verdict can
// be required to hold for several days before it replaces the last one.
type DailyResult struct {
	Day     string
	Class   Class
	State   State
	Closed  *bool
	GapSide GapSide
	// PickAuthIndex is the card the recommendation buys from; empty when the
	// class gives only a direction.
	PickAuthIndex string
	Quantity      int
	CostUSD       *float64
	GainWeighted  *float64
	// BasisJSON is the evidence snapshot the verdict was drawn from, kept so a
	// later page load can explain yesterday's decision instead of re-deriving it.
	BasisJSON    []byte
	ValidUntilMS int64
}

// CardDailyFailure is how many of one card's requests failed on account of an
// exhausted quota that day. Request details expire; this count has to outlive
// them for the long-run evidence.
type CardDailyFailure struct {
	Day       string
	AuthIndex string
	Count     int64
}

// CardSource reads the credential roster. It is the one part of the advice
// section that reaches upstream, and it is separate from Store on purpose: the
// repository owns OMC's own tables and has no gateway client, while the reader of
// the roster lives above it. Keeping them one interface would have forced the
// storage layer to grow a gateway dependency it must not have.
type CardSource interface {
	ListCards(ctx context.Context) ([]CardRecord, error)
}

// Store is the persistence seam for OMC's own tables. It has deliberately no
// method that writes CPA configuration, routes or credentials, so an
// implementation cannot grow one by accident.
type Store interface {
	GetSubscription(ctx context.Context, id string) (SubscriptionRecord, bool, error)
	ListSubscriptions(ctx context.Context) ([]SubscriptionRecord, error)
	CardSubscription(ctx context.Context, authIndex string) (string, bool, error)
	PutSubscription(ctx context.Context, rec SubscriptionRecord) error
	PutCardSubscription(ctx context.Context, authIndex, subscriptionID string) error
	ListCatalog(ctx context.Context) ([]CatalogEntry, error)
	PutCatalog(ctx context.Context, rec CatalogEntry) error
	GetSettings(ctx context.Context) (Settings, error)
	PutSettings(ctx context.Context, settings Settings) error
	LatestDaily(ctx context.Context, class Class) (DailyResult, bool, error)
	PutDaily(ctx context.Context, result DailyResult) error
	AddDailyFailure(ctx context.Context, day, authIndex string, count int64) error
	DailyFailures(ctx context.Context, day string) (map[string]int64, error)
}
