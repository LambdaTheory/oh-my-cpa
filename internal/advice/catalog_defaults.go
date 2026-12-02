package advice

import "strings"

// Official plan defaults for the fill-price panel.
//
// These are reference values, not the operator's own numbers: the panel shows
// them beside each type so a person can fill a price without leaving the page,
// and labels them with the vendor page and the day they were checked. A value
// the official page did not state is left nil - the page must then show
// "待填" rather than a remembered figure, because an invented default would look
// authoritative and quietly shape every recommendation drawn from it.
//
// Every row below was read from the vendor's own page on 2026-11-30. The plan
// ids are OMC's own stable keys, kebab-cased from the vendor's tier name: the
// official pages name tiers but never publish an id, so there is nothing to
// copy and nothing that can drift.
//
// What this table is not: an operator's price confirmation. A value here is
// "official, checked on <date>", never "verified" - the operator's own check
// (PriceStatus/VerifiedAtMS on the catalog row) is a separate fact and is
// written by the catalog PUT, not here.

// OfficialCheckedOn is the day the values below were read from the vendor
// pages. It travels with every row so a stale default is visible as stale.
const OfficialCheckedOn = "2026-11-30"

// monthHours is one billing month expressed in the hours the catalog uses for
// a period. It is 30 days by the package's own convention (DaysPerMonth), so a
// monthly default and a monthly grant cannot drift apart.
const monthHours = DaysPerMonth * 24

// OfficialDefault is one type's vendor-published default. A nil amount means
// the official page did not publish a number and the panel must leave it
// "待填"; it never means zero. ResetRule is carried for the panel's reference
// label and is not persisted with the catalog row (the schema has no column for
// it); WindowKind and PeriodHours are what the row stores.
type OfficialDefault struct {
	Provider string
	PlanID   string
	PlanName string

	WindowKind  string
	PeriodHours *float64

	// OfficialPriceUSD is the vendor's monthly list price. Nil when the vendor
	// did not publish one (a contract price, an unreadable page, or a tier that
	// only exists per seat with an unpublished number).
	OfficialPriceUSD *float64

	// OfficialGrant is the amount one billing period includes, in GrantUnit
	// over GrantPeriodHours. Nil when the vendor only gave a relative multiple
	// (e.g. "5x Pro") or published no absolute amount at all.
	OfficialGrant    *float64
	GrantUnit        string
	GrantPeriodHours *float64

	ResetRule         string
	OfficialSourceURL string
	OfficialCheckedOn string

	// SourceQuote is a short excerpt from the vendor page that the amounts above
	// were read from, kept so a reviewer can check a value without re-fetching
	// the page. It is documentation, not wire data.
	SourceQuote string
}

// ptr returns a pointer to a copy of v, for a literal default that has a value.
func ptr(v float64) *float64 { return &v }

// officialPlanDefaults is the read-only table. It is deliberately a flat slice
// rather than a map so the rows read in a stable, reviewable order.
var officialPlanDefaults = []OfficialDefault{
	// --- Codex / ChatGPT (provider "codex") ---------------------------------
	// Prices from the Codex pricing page; no absolute quota number is published
	// for any tier, so every grant stays nil.
	{
		Provider: "codex", PlanID: "free", PlanName: "Free",
		WindowKind: "monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(0),
		ResetRule:         "not published",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "\"$0/month\"",
	},
	{
		Provider: "codex", PlanID: "go", PlanName: "Go",
		WindowKind: "monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(8),
		ResetRule:         "billed monthly",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "\"$8/month\"",
	},
	{
		Provider: "codex", PlanID: "plus", PlanName: "Plus",
		WindowKind: "5h + weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(20),
		ResetRule:         "5h and weekly windows; fixed vs rolling not published",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "\"$20/month (billed monthly)\"",
	},
	{
		Provider: "codex", PlanID: "pro-100", PlanName: "Pro 100",
		WindowKind: "weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(100),
		ResetRule:         "no five-hour limit; weekly window",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "\"$100\" per month; \"no five-hour limit\"",
	},
	{
		Provider: "codex", PlanID: "pro-200", PlanName: "Pro 200",
		WindowKind: "weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(200),
		ResetRule:         "no five-hour limit; weekly window",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "\"$200\" per month",
	},
	{
		Provider: "codex", PlanID: "pro-500", PlanName: "Pro 500",
		WindowKind: "weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(500),
		ResetRule:         "no five-hour limit; weekly window",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "\"$500\" per month",
	},
	{
		Provider: "codex", PlanID: "business-standard", PlanName: "Business Standard",
		WindowKind: "5h + weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(25),
		ResetRule:         "5h and weekly windows; fixed vs rolling not published",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "\"$25 per user per month\" monthly; \"$20 ... billed annually\"",
	},
	{
		Provider: "codex", PlanID: "business-premium", PlanName: "Business Premium",
		WindowKind: "weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(125),
		ResetRule:         "no five-hour limit; weekly window",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "\"$125 per user per month\" monthly; \"$100 ... billed annually\"",
	},
	{
		Provider: "codex", PlanID: "enterprise", PlanName: "Enterprise",
		WindowKind: "", ResetRule: "not published",
		OfficialSourceURL: "https://developers.openai.com/codex/pricing",
		SourceQuote:       "contract pricing; not published",
	},

	// --- Claude (provider "claude") -----------------------------------------
	// Official only gives relative multiples (Pro = 1x); absolute grants are
	// therefore nil across every tier (AC-59).
	{
		Provider: "claude", PlanID: "free", PlanName: "Free",
		WindowKind: "5h + weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(0),
		ResetRule:         "5h from first message; weekly on the account's fixed day",
		OfficialSourceURL: "https://claude.com/pricing",
		SourceQuote:       "\"$0\"",
	},
	{
		Provider: "claude", PlanID: "pro", PlanName: "Pro",
		WindowKind: "5h + weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(20),
		ResetRule:         "5h from first message; weekly on the account's fixed day",
		OfficialSourceURL: "https://claude.com/pricing",
		SourceQuote:       "\"$20 if billed monthly\"; \"$17 ... annual\"",
	},
	{
		Provider: "claude", PlanID: "max", PlanName: "Max",
		WindowKind: "5h + weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(100),
		ResetRule:         "5h from first message; weekly on the account's fixed day",
		OfficialSourceURL: "https://claude.com/pricing",
		SourceQuote:       "\"$100 per month\"; \"5x Pro usage\"",
	},
	{
		Provider: "claude", PlanID: "ultra", PlanName: "Ultra",
		WindowKind: "weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(200),
		ResetRule:         "no 5-hour limit (verified); weekly window",
		OfficialSourceURL: "https://claude.com/pricing",
		SourceQuote:       "\"$200 per month\"; \"10x Pro usage every week\"",
	},
	{
		Provider: "claude", PlanID: "team-standard", PlanName: "Team Standard",
		WindowKind: "5h + weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(25),
		ResetRule:         "5h from first message; weekly on the account's fixed day",
		OfficialSourceURL: "https://claude.com/pricing",
		SourceQuote:       "\"$25 if billed monthly\"; \"$20 ... annually\"",
	},
	{
		Provider: "claude", PlanID: "team-premium", PlanName: "Team Premium",
		WindowKind: "5h + weekly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(125),
		ResetRule:         "5h from first message; weekly on the account's fixed day",
		OfficialSourceURL: "https://claude.com/pricing",
		SourceQuote:       "\"$125 if billed monthly\"; \"$100 ... annually\"",
	},
	{
		Provider: "claude", PlanID: "enterprise", PlanName: "Enterprise",
		WindowKind: "", ResetRule: "not published",
		OfficialPriceUSD:  ptr(20),
		OfficialSourceURL: "https://claude.com/pricing",
		SourceQuote:       "\"US$20/seat/month, billed annually, 20 seat minimum\"",
	},

	// --- Command Code (provider "commandcode") ------------------------------
	// Credits are the published unit (1 credit = $1 of usage on full-credit
	// models). The monthly pool is stored as the grant; the 5h/weekly sub-window
	// numbers live in ResetRule. The Go tier's 5h/weekly figures conflict across
	// official pages ($3/$6 vs $2/$5); the monthly pool ($10) is consistent, so
	// only the pool is a stored grant and the conflict is recorded in the quote.
	{
		Provider: "commandcode", PlanID: "go", PlanName: "Go",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD: ptr(1),
		OfficialGrant:    ptr(10), GrantUnit: "credit", GrantPeriodHours: ptr(monthHours),
		ResetRule:         "monthly at billing cycle; 5h and weekly roll from first request (5h: $3 official Go page, $2 elsewhere)",
		OfficialSourceURL: "https://commandcode.ai/docs/plans/go",
		SourceQuote:       "\"$1/month\"; \"Your $1 buys $10 of credits\"",
	},
	{
		Provider: "commandcode", PlanID: "goat", PlanName: "GOAT",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD: ptr(10),
		OfficialGrant:    ptr(100), GrantUnit: "credit", GrantPeriodHours: ptr(monthHours),
		ResetRule:         "monthly at billing cycle; 5h ($20) and weekly ($50) roll from first request",
		OfficialSourceURL: "https://commandcode.ai/pricing",
		SourceQuote:       "\"$10/month\"; \"up to $100 of credits\"",
	},
	{
		Provider: "commandcode", PlanID: "pro", PlanName: "Pro",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD: ptr(20),
		OfficialGrant:    ptr(110), GrantUnit: "credit", GrantPeriodHours: ptr(monthHours),
		ResetRule:         "monthly at billing cycle; 5h ($22) and weekly ($55) roll from first request",
		OfficialSourceURL: "https://commandcode.ai/pricing",
		SourceQuote:       "\"$20/month\"; \"up to $110 in credits\"",
	},
	{
		Provider: "commandcode", PlanID: "max-10x", PlanName: "Max 10x",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD: ptr(100),
		OfficialGrant:    ptr(150), GrantUnit: "credit", GrantPeriodHours: ptr(monthHours),
		ResetRule:         "monthly at billing cycle; 5h ($45) and weekly ($90) roll from first request",
		OfficialSourceURL: "https://commandcode.ai/pricing",
		SourceQuote:       "\"$100/month\"; \"$150 of credits\"",
	},
	{
		Provider: "commandcode", PlanID: "max-20x", PlanName: "Max 20x",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD: ptr(200),
		OfficialGrant:    ptr(300), GrantUnit: "credit", GrantPeriodHours: ptr(monthHours),
		ResetRule:         "monthly at billing cycle; 5h ($90) and weekly ($180) roll from first request",
		OfficialSourceURL: "https://commandcode.ai/pricing",
		SourceQuote:       "\"$200/month\"; \"$300 of credits\"",
	},
	{
		Provider: "commandcode", PlanID: "teams", PlanName: "Teams",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD: ptr(40),
		OfficialGrant:    ptr(40), GrantUnit: "credit", GrantPeriodHours: ptr(monthHours),
		ResetRule:         "monthly at billing cycle; 5h ($12) and weekly ($24) roll from first request",
		OfficialSourceURL: "https://commandcode.ai/docs/resources/usage-limits",
		SourceQuote:       "\"$40/month\"; pooled \"One bucket of credits\"",
	},
	{
		Provider: "commandcode", PlanID: "moat", PlanName: "MOAT",
		WindowKind:        "none",
		OfficialPriceUSD:  ptr(10),
		ResetRule:         "no usage windows; a discount membership, not a quota",
		OfficialSourceURL: "https://commandcode.ai/pricing",
		SourceQuote:       "\"$10/month or $60/year\"; \"No usage windows\"",
	},
	{
		Provider: "commandcode", PlanID: "enterprise", PlanName: "Enterprise",
		WindowKind: "custom", ResetRule: "custom enterprise pool; no rolling windows",
		OfficialSourceURL: "https://commandcode.ai/pricing",
		SourceQuote:       "\"Custom\" (pricing) vs \"$5,000+\" (limits table); conflict unreconciled",
	},

	// --- OpenCode (provider "opencode") -------------------------------------
	// The monthly allowance is per-model dollars, not a single figure, so the
	// grant stays nil; only the price and the window rules are official numbers.
	{
		Provider: "opencode", PlanID: "go", PlanName: "Go",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(10),
		GrantUnit:         "usd",
		ResetRule:         "5h rolling from first use; weekly Monday 00:00 UTC; monthly at new paid cycle; 5h = 20%, weekly = 50% of monthly allowance",
		OfficialSourceURL: "https://opencode.ai/console/go",
		SourceQuote:       "\"$10 per month\"; \"20% of your monthly allowance\"",
	},
	{
		Provider: "opencode", PlanID: "go-plus", PlanName: "Go Plus",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(40),
		GrantUnit:         "usd",
		ResetRule:         "5h rolling from first use; weekly Monday 00:00 UTC; monthly at new paid cycle; weekly = 50% of monthly allowance",
		OfficialSourceURL: "https://opencode.ai/console/go",
		SourceQuote:       "\"$40 per month\"; \"50% of your monthly allowance\"",
	},
	{
		Provider: "opencode", PlanID: "go-teams", PlanName: "Go Teams",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(20),
		GrantUnit:         "usd",
		ResetRule:         "per member allowance; 5h rolling, weekly Monday 00:00 UTC, monthly at new paid cycle",
		OfficialSourceURL: "https://opencode.ai/console/go",
		SourceQuote:       "\"$20/member/month, 2-member minimum\"",
	},

	// --- Antigravity (provider "antigravity") --------------------------------
	// Only the free tier publishes a price; Google AI Plus/Pro/Ultra prices were
	// not readable, and no tier publishes an absolute quota.
	{
		Provider: "antigravity", PlanID: "individual", PlanName: "Individual",
		WindowKind: "weekly", PeriodHours: ptr(float64(7 * 24)),
		OfficialPriceUSD:  ptr(0),
		GrantUnit:         "quota",
		ResetRule:         "refreshed weekly; day and rolling rule not published",
		OfficialSourceURL: "https://antigravity.google/pricing",
		SourceQuote:       "\"$0/month\"; \"refreshed weekly\"",
	},
	{
		Provider: "antigravity", PlanID: "google-ai-plus", PlanName: "Google AI Plus",
		WindowKind: "weekly", PeriodHours: ptr(float64(7 * 24)),
		GrantUnit:         "quota",
		ResetRule:         "refreshed weekly; price not readable",
		OfficialSourceURL: "https://antigravity.google/docs/plans",
		SourceQuote:       "price not found (Google One page unreachable)",
	},
	{
		Provider: "antigravity", PlanID: "google-ai-pro", PlanName: "Google AI Pro",
		WindowKind: "5h (until weekly) + weekly", PeriodHours: ptr(float64(7 * 24)),
		GrantUnit:         "quota",
		ResetRule:         "refreshed every five hours until the weekly limit is reached; price not readable",
		OfficialSourceURL: "https://antigravity.google/docs/plans",
		SourceQuote:       "\"refreshed every five hours\"; price not found",
	},
	{
		Provider: "antigravity", PlanID: "google-ai-ultra", PlanName: "Google AI Ultra",
		WindowKind: "5h (until weekly) + weekly", PeriodHours: ptr(float64(7 * 24)),
		GrantUnit:         "quota",
		ResetRule:         "refreshed every five hours; maximum weekly limits; price not readable",
		OfficialSourceURL: "https://antigravity.google/docs/plans",
		SourceQuote:       "\"most generous quota\"; price not found",
	},

	// --- Kimi (provider "kimi") ---------------------------------------------
	// Prices and amounts were not readable (front-end rendered shells); only the
	// window rules are official text.
	{
		Provider: "kimi", PlanID: "new-go", PlanName: "Go",
		WindowKind: "5h + monthly", PeriodHours: ptr(monthHours),
		GrantUnit:         "quota",
		ResetRule:         "5h rolling window; monthly pool frozen when exhausted, reset on monthly renewal",
		OfficialSourceURL: "https://www.kimi.com/code/docs/kimi-code/membership.html",
		SourceQuote:       "\"Go 档无 coding 额度\"; price not found",
	},
	{
		Provider: "kimi", PlanID: "new-plus", PlanName: "Plus",
		WindowKind: "5h + monthly", PeriodHours: ptr(monthHours),
		GrantUnit:         "quota",
		ResetRule:         "5h rolling window; monthly pool frozen when exhausted, reset on monthly renewal",
		OfficialSourceURL: "https://www.kimi.com/code/docs/kimi-code/membership.html",
		SourceQuote:       "\"每 5 小时的滚动频率窗口\"; price not found",
	},
	{
		Provider: "kimi", PlanID: "new-pro", PlanName: "Pro",
		WindowKind: "5h + monthly", PeriodHours: ptr(monthHours),
		GrantUnit:         "quota",
		ResetRule:         "5h rolling window; monthly pool frozen when exhausted, reset on monthly renewal",
		OfficialSourceURL: "https://www.kimi.com/code/docs/kimi-code/membership.html",
		SourceQuote:       "\"每 5 小时的滚动频率窗口\"; price not found",
	},
	{
		Provider: "kimi", PlanID: "old-andante", PlanName: "Andante",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		GrantUnit:         "quota",
		ResetRule:         "5h rolling; weekly every 7 days from subscription date, unused not carried; monthly pool",
		OfficialSourceURL: "https://www.kimi.com/code/docs/kimi-code/membership.html",
		SourceQuote:       "\"每 7 天自动刷新\"; price not found",
	},
	{
		Provider: "kimi", PlanID: "old-moderato", PlanName: "Moderato",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		GrantUnit:         "quota",
		ResetRule:         "5h rolling; weekly every 7 days from subscription date, unused not carried; monthly pool",
		OfficialSourceURL: "https://www.kimi.com/code/docs/kimi-code/membership.html",
		SourceQuote:       "\"每 7 天自动刷新\"; price not found",
	},
	{
		Provider: "kimi", PlanID: "old-allegretto", PlanName: "Allegretto",
		WindowKind: "5h + weekly + monthly", PeriodHours: ptr(monthHours),
		GrantUnit:         "quota",
		ResetRule:         "5h rolling; weekly every 7 days from subscription date, unused not carried; monthly pool",
		OfficialSourceURL: "https://www.kimi.com/code/docs/kimi-code/membership.html",
		SourceQuote:       "\"每 7 天自动刷新\"; price not found",
	},

	// --- Devin (provider "devin") -------------------------------------------
	// Only usage quotas are published; no absolute amount is stated.
	{
		Provider: "devin", PlanID: "free", PlanName: "Free",
		WindowKind:        "",
		OfficialPriceUSD:  ptr(0),
		GrantUnit:         "quota",
		ResetRule:         "not published",
		OfficialSourceURL: "https://devin.ai/pricing",
		SourceQuote:       "\"$0\"; \"Light quota\"",
	},
	{
		Provider: "devin", PlanID: "pro", PlanName: "Pro",
		WindowKind: "daily + weekly", PeriodHours: ptr(float64(7 * 24)),
		OfficialPriceUSD:  ptr(20),
		GrantUnit:         "quota",
		ResetRule:         "daily and weekly quotas refresh on a calendar basis; daily larger than 1/7 weekly",
		OfficialSourceURL: "https://devin.ai/pricing",
		SourceQuote:       "\"$20/month\"; \"daily and weekly\"",
	},
	{
		Provider: "devin", PlanID: "max", PlanName: "Max",
		WindowKind: "weekly", PeriodHours: ptr(float64(7 * 24)),
		OfficialPriceUSD:  ptr(200),
		GrantUnit:         "quota",
		ResetRule:         "weekly quota only; no daily cap",
		OfficialSourceURL: "https://devin.ai/pricing",
		SourceQuote:       "\"$200/month\"; \"no daily cap\"",
	},
	{
		Provider: "devin", PlanID: "teams", PlanName: "Teams",
		WindowKind: "monthly", PeriodHours: ptr(monthHours),
		OfficialPriceUSD:  ptr(80),
		GrantUnit:         "credit",
		ResetRule:         "flat monthly fee added to a shared on-demand credit pool; no per-user window",
		OfficialSourceURL: "https://docs.devin.ai/admin/billing/self-serve",
		SourceQuote:       "\"flat $80/month\"",
	},
	{
		Provider: "devin", PlanID: "enterprise", PlanName: "Enterprise",
		WindowKind: "", ResetRule: "contract; ACU priced per order",
		OfficialSourceURL: "https://devin.ai/pricing",
		SourceQuote:       "\"Let's talk\"; \"Agent Compute Units\"",
	},

	// --- Mistral Vibe (provider "mistral") ----------------------------------
	// Official gives relative multiples / "fair use"; no absolute grants.
	{
		Provider: "mistral", PlanID: "free", PlanName: "Vibe Free",
		WindowKind:        "",
		OfficialPriceUSD:  ptr(0),
		GrantUnit:         "message",
		ResetRule:         "not published",
		OfficialSourceURL: "https://mistral.ai/pricing/",
		SourceQuote:       "\"Limited coding sessions\"",
	},
	{
		Provider: "mistral", PlanID: "pro", PlanName: "Vibe Pro",
		WindowKind:        "",
		OfficialPriceUSD:  ptr(14.99),
		GrantUnit:         "message",
		ResetRule:         "subject to fair usage limits",
		OfficialSourceURL: "https://mistral.ai/pricing/",
		SourceQuote:       "\"$14.99 /mo\"; \"Up to 6x free\"",
	},
	{
		Provider: "mistral", PlanID: "team", PlanName: "Vibe Team",
		WindowKind:        "",
		OfficialPriceUSD:  ptr(24.99),
		GrantUnit:         "message",
		ResetRule:         "subject to fair usage limits",
		OfficialSourceURL: "https://mistral.ai/pricing/",
		SourceQuote:       "\"$24.99 /user/mo\"; \"Even higher limits\"",
	},
	{
		Provider: "mistral", PlanID: "enterprise", PlanName: "Vibe Enterprise",
		WindowKind: "", ResetRule: "not published",
		OfficialSourceURL: "https://mistral.ai/pricing/",
		SourceQuote:       "price not published (private deployment, custom models)",
	},
}

// CatalogDefault returns the official default for one type - a provider plus a
// plan id or plan name - and whether the type is in the table.
//
// A found row may still carry nil amounts: that is "the vendor did not publish
// this", which the panel renders as 待填. A not-found type is a type this build
// has no researched default for at all; the panel shows 待填 for every field and
// no source link. Both cases refuse to invent a number - the difference is only
// whether there is a vendor page to point at.
//
// The provider is normalized the same way classification normalizes it, so a
// caller may pass a credential's raw provider key (e.g. a plugin alias) and
// still find the row.
func CatalogDefault(provider, plan string) (OfficialDefault, bool) {
	normalizedProvider := normalizeProvider(provider)
	normalizedPlan := strings.ToLower(strings.TrimSpace(plan))
	if normalizedProvider == "" || normalizedPlan == "" {
		return OfficialDefault{}, false
	}
	for _, entry := range officialPlanDefaults {
		if normalizeProvider(entry.Provider) != normalizedProvider {
			continue
		}
		if strings.ToLower(entry.PlanID) == normalizedPlan || strings.ToLower(entry.PlanName) == normalizedPlan {
			return copyOfficialDefault(entry), true
		}
	}
	return OfficialDefault{}, false
}

// CatalogDefaults returns every row, in table order, as copies so a caller
// cannot edit the package's own defaults by mutating what it received.
func CatalogDefaults() []OfficialDefault {
	defaults := make([]OfficialDefault, len(officialPlanDefaults))
	for index, entry := range officialPlanDefaults {
		defaults[index] = copyOfficialDefault(entry)
	}
	return defaults
}

// copyOfficialDefault deep-copies the pointer fields, so returning a row never
// hands a caller a pointer into the shared table.
func copyOfficialDefault(entry OfficialDefault) OfficialDefault {
	// The check date is a property of the whole table, not something each row
	// should restate; stamping it here keeps a returned row self-describing even
	// if a future row forgets the literal.
	if entry.OfficialCheckedOn == "" {
		entry.OfficialCheckedOn = OfficialCheckedOn
	}
	entry.PeriodHours = copyFloatPtr(entry.PeriodHours)
	entry.OfficialPriceUSD = copyFloatPtr(entry.OfficialPriceUSD)
	entry.OfficialGrant = copyFloatPtr(entry.OfficialGrant)
	entry.GrantPeriodHours = copyFloatPtr(entry.GrantPeriodHours)
	return entry
}

func copyFloatPtr(value *float64) *float64 {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
