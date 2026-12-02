package quota

import (
	"testing"
	"time"
)

// These cases exercise the expansion through the real readers' projected
// windows, not hand-built ones: what qualifies for an estimate is decided on
// the window the reader actually emits, and how it scales follows from that.

const openCodeCapacityFixture = `{
	"usage": {
		"rolling": {"percent": 12, "resetsAt": "2026-12-01T09:00:00Z"},
		"weekly":  {"percent": 20, "resetsAt": "2026-12-04T00:00:00Z"},
		"monthly": {"percent": 30, "resetsAt": "2026-12-20T00:00:00Z"}
	}
}`

const commandCodeCapacitySubscription = `{"success":true,"data":{"planId":"individual-goat","status":"active","currentPeriodEnd":"2026-12-20T00:00:00.000Z"}}`

func capacityWindowByID(t *testing.T, windows []QuotaWindow, id string) QuotaWindow {
	t.Helper()
	for _, window := range windows {
		if window.ID == id {
			return window
		}
	}
	t.Fatalf("window %q not projected", id)
	return QuotaWindow{}
}

// supportsWindowCapacityLegacy is the pre-expansion allowlist, copied verbatim.
// The regression nail compares it against SupportsWindowCapacity for Codex,
// Claude and Antigravity so their decisions stay value-for-value identical.
func supportsWindowCapacityLegacy(provider string, window QuotaWindow) bool {
	if provider != "codex" && provider != "claude" && provider != "antigravity" {
		return false
	}
	if window.Scope == "model" || provider == "antigravity" && window.Scope == "group" {
		return true
	}
	if provider == "antigravity" {
		return false
	}
	if window.Scope != "standard" || window.Model != "" {
		return false
	}
	switch window.Kind {
	case "five_hour", "daily", "weekly", "monthly":
		return true
	}
	return window.ID == "five_hour" || window.ID == "seven_day"
}

// TestSupportsWindowCapacityKeepsExistingProvidersUnchanged is the regression
// nail: every window the three original readers project must answer exactly as
// the pre-expansion allowlist did, plus the edge shapes that used to fall
// through to false.
func TestSupportsWindowCapacityKeepsExistingProvidersUnchanged(t *testing.T) {
	const nowMS int64 = 1794900000000

	codexWindows := func() []QuotaWindow {
		_, windows, _, err := ParseCodexUsage([]byte(`{
			"plan_type": "pro",
			"rate_limit": {
				"allowed": true,
				"limit_reached": false,
				"primary_window": {"used_percent": 12, "limit_window_seconds": 18000, "reset_after_seconds": 3600},
				"secondary_window": {"used_percent": 4, "limit_window_seconds": 604800, "reset_after_seconds": 86400}
			},
			"code_review_rate_limit": {
				"allowed": true,
				"limit_reached": false,
				"primary_window": {"used_percent": 3, "limit_window_seconds": 18000, "reset_after_seconds": 600}
			}
		}`), nowMS)
		if err != nil {
			t.Fatal(err)
		}
		return windows
	}()

	claudeWindows := func() []QuotaWindow {
		windows, _, err := ParseClaudeUsage([]byte(`{
			"five_hour": {"utilization": 25.5, "resets_at": "2026-12-01T10:00:00.000Z"},
			"seven_day": {"utilization": 80, "resets_at": "2026-12-05T10:00:00.000Z"},
			"limits": [
				{"kind": "weekly_scoped", "percent": 64, "resets_at": "2026-12-05T10:00:00.000Z", "is_active": true,
				 "scope": {"model": {"id": "claude-sonnet-4-6", "display_name": "Sonnet"}}}
			]
		}`), nowMS)
		if err != nil {
			t.Fatal(err)
		}
		return windows
	}()

	antigravityWindows := func() []QuotaWindow {
		windows, err := ParseAntigravityUsage([]byte(`{
			"groups": [
				{"displayName": "Gemini models", "buckets": [
					{"bucketId": "gem-five", "window": "5h", "remainingFraction": 0.8, "resetTime": "2026-12-01T17:00:00Z"},
					{"bucketId": "gem-week", "window": "weekly", "remainingFraction": 0.5, "resetTime": "2026-12-08T04:00:00Z"}
				]},
				{"displayName": "Claude and GPT models", "buckets": [
					{"bucketId": "cg-week", "window": "weekly", "remainingFraction": 0.5, "resetTime": "2026-12-08T04:00:00Z"}
				]}
			]
		}`), nowMS, 0)
		if err != nil {
			t.Fatal(err)
		}
		return windows
	}()

	cases := []struct {
		provider string
		windows  []QuotaWindow
	}{
		{"codex", codexWindows},
		{"claude", claudeWindows},
		{"antigravity", antigravityWindows},
		// Edge shapes that never matched the original switch.
		{"codex", []QuotaWindow{
			{ID: "code_review_5h", Kind: "custom", Scope: "code_review"},
			{ID: "primary", Kind: "custom", Scope: "standard", PeriodHours: floatPtr(5)},
			{ID: "unscoped", Kind: "weekly", Scope: "standard", Model: "gpt-5", PeriodHours: floatPtr(168)},
		}},
		{"claude", []QuotaWindow{{ID: "seven_day_opus", Kind: "weekly", Scope: "model", Model: "claude-opus-4-6"}}},
	}
	for _, tc := range cases {
		for _, window := range tc.windows {
			want := supportsWindowCapacityLegacy(tc.provider, window)
			if got := SupportsWindowCapacity(tc.provider, window); got != want {
				t.Errorf("%s window %q: SupportsWindowCapacity = %v, want %v (pre-expansion)", tc.provider, window.ID, got, want)
			}
		}
	}
}

func TestSupportsWindowCapacityAdmitsOpenCodeAndCommandCode(t *testing.T) {
	opencode, err := ParseOpenCodeUsage([]byte(openCodeCapacityFixture), 0)
	if err != nil {
		t.Fatal(err)
	}
	ccCredits := `{"credits":{"monthlyCredits":56,"purchasedCredits":0},"windowLimits":{"limited":true,"fiveHour":{"used":2,"cap":20},"weekly":{"used":14,"cap":70}}}`
	_, commandcode, err := ParseCommandCodeQuota([]byte(ccCredits), []byte(commandCodeCapacitySubscription), 0)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		provider string
		window   QuotaWindow
		want     bool
	}{
		{"opencode weekly", "opencode", capacityWindowByID(t, opencode, "weekly"), true},
		{"opencode monthly", "opencode", capacityWindowByID(t, opencode, "monthly"), true},
		// No period, so it has no cycle to scale to; WindowCycleRange still names it rolling.
		{"opencode rolling", "opencode", capacityWindowByID(t, opencode, "rolling"), false},
		{"commandcode five-hour", "commandcode", capacityWindowByID(t, commandcode, "five_hour"), true},
		{"commandcode weekly", "commandcode", capacityWindowByID(t, commandcode, "weekly"), true},
		// The plan is in the table, but that figure is one low-credit model's
		// monthly allowance, not a plan-wide denominator: the window stays out.
		{"commandcode monthly with a table plan", "commandcode", capacityWindowByID(t, commandcode, "monthly"), false},
		// Scope metadata or a missing period keeps a window out even for the new providers.
		{"opencode model scope", "opencode", QuotaWindow{ID: "weekly", Kind: "weekly", Scope: "model", Model: "x", PeriodHours: floatPtr(168)}, false},
		{"commandcode group scope", "commandcode", QuotaWindow{ID: "weekly", Kind: "weekly", Scope: "group", ModelFamilies: []string{"gpt"}, PeriodHours: floatPtr(168)}, false},
		{"opencode weekly without a period", "opencode", QuotaWindow{ID: "weekly", Kind: "weekly", Scope: "standard"}, false},
		{"unknown provider", "other", capacityWindowByID(t, opencode, "weekly"), false},
	}
	for _, tc := range cases {
		if got := SupportsWindowCapacity(tc.provider, tc.window); got != tc.want {
			t.Errorf("%s: SupportsWindowCapacity = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// AC-58's worked check: a Command Code weekly window at 20% used whose cycle
// recorded N tokens estimates N / 0.2 for the whole window, with the reading's
// odd-point error carried alongside.
func TestEstimateCommandCodeWeeklyWindow(t *testing.T) {
	credits := `{"credits":{"monthlyCredits":56},"windowLimits":{"limited":true,"weekly":{"used":14,"cap":70,"resetAt":1795530816000}}}`
	_, windows, err := ParseCommandCodeQuota([]byte(credits), []byte(commandCodeCapacitySubscription), 1794900000000)
	if err != nil {
		t.Fatal(err)
	}
	weekly := capacityWindowByID(t, windows, "weekly")
	if !percentIs(weekly.UsedPercent, 20) {
		t.Fatalf("weekly used share = %v, want 20", weekly.UsedPercent)
	}
	if !SupportsWindowCapacity("commandcode", weekly) {
		t.Fatal("command code weekly window is not estimable")
	}
	observed := *weekly.ResetAtMS - 3*hourMS
	fromMS, toMS, reason := WindowCycleRange(weekly, observed, observed)
	if reason != "" || fromMS != *weekly.ResetAtMS-168*hourMS || toMS != observed {
		t.Fatalf("cycle range = [%d, %d) reason %q, want [%d, %d)", fromMS, toMS, reason, *weekly.ResetAtMS-168*hourMS, observed)
	}
	capacity, reason := EstimateWindowCapacity("commandcode", weekly, WindowUsage{Requests: 10, PricedRequests: 10, Tokens: 5_000_000, CostNanos: 1_000_000_000}, nil)
	if reason != "" || capacity == nil {
		t.Fatalf("estimate = %v reason %q, want an estimate", capacity, reason)
	}
	if capacity.Tokens != 25_000_000 {
		t.Errorf("tokens = %d, want 25,000,000 (5M / 0.2)", capacity.Tokens)
	}
	// Half a point of the 20% reading, through the shared formula.
	if capacity.ErrorPercent != 2.6 {
		t.Errorf("error = %v, want 2.6", capacity.ErrorPercent)
	}
}

// A Command Code monthly window is never estimated: the plan table's figure is
// one low-credit model's allowance, so no plan-wide denominator exists. It must
// invent neither a denominator nor a percentage, and it must state the reason.
func TestCommandCodeMonthlyWindowWithoutDenominatorIsNotEstimated(t *testing.T) {
	credits := `{"credits":{"monthlyCredits":12.5},"windowLimits":{"limited":true}}`
	subscription := `{"success":true,"data":{"planId":"individual-pro-annual","currentPeriodEnd":"2026-12-20T00:00:00.000Z"}}`
	_, windows, err := ParseCommandCodeQuota([]byte(credits), []byte(subscription), 1794900000000)
	if err != nil {
		t.Fatal(err)
	}
	monthly := capacityWindowByID(t, windows, "monthly")
	if SupportsWindowCapacity("commandcode", monthly) {
		t.Fatal("out-of-table monthly window was admitted to the estimable list")
	}
	if reason := WindowCapacityWithheldReason("commandcode", monthly); reason != CapacityReasonNoReading {
		t.Fatalf("withheld reason = %q, want no_reading", reason)
	}
	if monthly.UsedPercent != nil || monthly.Limit != nil {
		t.Fatalf("out-of-table monthly window invented a denominator: %+v", monthly)
	}
	if capacity, reason := EstimateWindowCapacity("commandcode", monthly, WindowUsage{Requests: 1}, nil); capacity != nil || reason != CapacityReasonNoReading {
		t.Fatalf("estimate = %+v reason %q, want none with no_reading", capacity, reason)
	}
}

// A Command Code monthly window whose plan is in the table still states no
// plan-wide denominator: the table value belongs to one low-credit model. The
// percentage stays a per-model reference, and the capacity is withheld with the
// same reason so the console can say why.
func TestCommandCodeMonthlyWindowWithTablePlanIsNotEstimated(t *testing.T) {
	credits := `{"credits":{"monthlyCredits":56},"windowLimits":{"limited":true,"weekly":{"used":14,"cap":70}}}`
	_, windows, err := ParseCommandCodeQuota([]byte(credits), []byte(commandCodeCapacitySubscription), 1794900000000)
	if err != nil {
		t.Fatal(err)
	}
	monthly := capacityWindowByID(t, windows, "monthly")
	if !percentIs(monthly.UsedPercent, 20) {
		t.Fatalf("monthly used share = %v, want the table reference 20", monthly.UsedPercent)
	}
	if SupportsWindowCapacity("commandcode", monthly) {
		t.Fatal("in-table monthly window was admitted to the estimable list")
	}
	if reason := WindowCapacityWithheldReason("commandcode", monthly); reason != CapacityReasonNoReading {
		t.Fatalf("withheld reason = %q, want no_reading", reason)
	}
	if capacity, reason := EstimateWindowCapacity("commandcode", monthly, WindowUsage{Requests: 10, Tokens: 2_000_000}, nil); capacity != nil || reason != CapacityReasonNoReading {
		t.Fatalf("estimate = %+v reason %q, want none with no_reading", capacity, reason)
	}
	// The weekly window of the same reading is unaffected by the monthly rule.
	weekly := capacityWindowByID(t, windows, "weekly")
	if !SupportsWindowCapacity("commandcode", weekly) {
		t.Fatal("command code weekly window is not estimable")
	}
}

// OpenCode's rolling window states no period; passing it through the cycle
// range yields the rolling_window reason rather than an invented boundary.
func TestOpenCodeRollingWindowIsReportedAsRolling(t *testing.T) {
	windows, err := ParseOpenCodeUsage([]byte(openCodeCapacityFixture), 0)
	if err != nil {
		t.Fatal(err)
	}
	rolling := capacityWindowByID(t, windows, "rolling")
	if SupportsWindowCapacity("opencode", rolling) {
		t.Fatal("rolling window was admitted to the estimable list")
	}
	if _, _, reason := WindowCycleRange(rolling, 7*hourMS, 7*hourMS); reason != CapacityReasonRollingWindow {
		t.Fatalf("rolling cycle range reason = %q, want rolling_window", reason)
	}
}

// OpenCode's monthly window states a 720-hour period, so the cycle start is
// derived by stepping one period back from the reset instant. Command Code's
// monthly window states the same period and derives the same range, but its
// capacity stays withheld because it has no plan-wide denominator.
func TestMonthlyWindowsDeriveTheCycleStartFrom720Hours(t *testing.T) {
	opencode, err := ParseOpenCodeUsage([]byte(openCodeCapacityFixture), 0)
	if err != nil {
		t.Fatal(err)
	}
	monthly := capacityWindowByID(t, opencode, "monthly")
	if monthly.PeriodHours == nil || *monthly.PeriodHours != 720 {
		t.Fatalf("opencode monthly period = %v, want 720", monthly.PeriodHours)
	}
	if !SupportsWindowCapacity("opencode", monthly) {
		t.Fatal("opencode monthly window is not estimable")
	}
	observed := *monthly.ResetAtMS - 100*hourMS
	fromMS, toMS, reason := WindowCycleRange(monthly, observed, observed)
	if reason != "" || fromMS != *monthly.ResetAtMS-720*hourMS || toMS != observed {
		t.Fatalf("monthly cycle range = [%d, %d) reason %q, want [%d, %d)", fromMS, toMS, reason, *monthly.ResetAtMS-720*hourMS, observed)
	}
	if capacity, reason := EstimateWindowCapacity("opencode", monthly, WindowUsage{Requests: 10, Tokens: 3_000_000}, nil); reason != "" || capacity == nil || capacity.Tokens != 10_000_000 {
		t.Fatalf("monthly estimate = %+v reason %q, want 10,000,000 tokens", capacity, reason)
	}

	const nowMS int64 = 1794900000000
	ccCredits := `{"credits":{"monthlyCredits":56},"windowLimits":{"limited":true}}`
	_, commandcode, err := ParseCommandCodeQuota([]byte(ccCredits), []byte(commandCodeCapacitySubscription), nowMS)
	if err != nil {
		t.Fatal(err)
	}
	ccMonthly := capacityWindowByID(t, commandcode, "monthly")
	if ccReset := *ccMonthly.ResetAtMS; ccReset != time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("command code monthly reset = %d, want the subscription period end", ccReset)
	}
	if ccMonthly.PeriodHours == nil || *ccMonthly.PeriodHours != 720 {
		t.Fatalf("command code monthly period = %v, want 720", ccMonthly.PeriodHours)
	}
	if SupportsWindowCapacity("commandcode", ccMonthly) {
		t.Fatal("command code monthly window with a table plan was admitted to the estimable list")
	}
	ccObserved := *ccMonthly.ResetAtMS - 100*hourMS
	ccFromMS, ccToMS, ccReason := WindowCycleRange(ccMonthly, ccObserved, ccObserved)
	if ccReason != "" || ccFromMS != *ccMonthly.ResetAtMS-720*hourMS || ccToMS != ccObserved {
		t.Fatalf("command code monthly cycle range = [%d, %d) reason %q, want [%d, %d)", ccFromMS, ccToMS, ccReason, *ccMonthly.ResetAtMS-720*hourMS, ccObserved)
	}
	if capacity, reason := EstimateWindowCapacity("commandcode", ccMonthly, WindowUsage{Requests: 10, Tokens: 2_000_000}, nil); capacity != nil || reason != CapacityReasonNoReading {
		t.Fatalf("command code monthly estimate = %+v reason %q, want none with no_reading", capacity, reason)
	}
}

// AC-58's other worked checks: the weekly window scales over its stated 168
// hours and the 5-hour window over 5, each measured back from the advertised
// reset rather than from an assumed calendar boundary.
func TestOpenCodeWeeklyAndCommandCodeFiveHourScaleToTheirPeriod(t *testing.T) {
	opencode, err := ParseOpenCodeUsage([]byte(openCodeCapacityFixture), 0)
	if err != nil {
		t.Fatal(err)
	}
	weekly := capacityWindowByID(t, opencode, "weekly")
	if weekly.PeriodHours == nil || *weekly.PeriodHours != 168 {
		t.Fatalf("opencode weekly period = %v, want 168", weekly.PeriodHours)
	}
	if !SupportsWindowCapacity("opencode", weekly) {
		t.Fatal("opencode weekly window is not estimable")
	}
	observed := *weekly.ResetAtMS - 12*hourMS
	fromMS, toMS, reason := WindowCycleRange(weekly, observed, observed)
	if reason != "" || fromMS != *weekly.ResetAtMS-168*hourMS || toMS != observed {
		t.Fatalf("weekly cycle range = [%d, %d) reason %q, want [%d, %d)", fromMS, toMS, reason, *weekly.ResetAtMS-168*hourMS, observed)
	}
	capacity, reason := EstimateWindowCapacity("opencode", weekly, WindowUsage{Requests: 5, Tokens: 1_000_000}, nil)
	if reason != "" || capacity == nil || capacity.Tokens != 5_000_000 {
		t.Fatalf("weekly estimate = %+v reason %q, want 5,000,000 tokens", capacity, reason)
	}
	// A weekly window carries no monthly start term, so its error is the shared
	// rounding figure alone.
	if capacity.ErrorPercent != 2.6 {
		t.Errorf("weekly error = %v, want 2.6", capacity.ErrorPercent)
	}

	const nowMS int64 = 1794900000000
	ccCredits := `{"credits":{"monthlyCredits":56},"windowLimits":{"limited":true,"fiveHour":{"used":2,"cap":20,"resetAt":1794944016000}}}`
	_, commandcode, err := ParseCommandCodeQuota([]byte(ccCredits), []byte(commandCodeCapacitySubscription), nowMS)
	if err != nil {
		t.Fatal(err)
	}
	fiveHour := capacityWindowByID(t, commandcode, "five_hour")
	if fiveHour.PeriodHours == nil || *fiveHour.PeriodHours != 5 {
		t.Fatalf("command code five-hour period = %v, want 5", fiveHour.PeriodHours)
	}
	if !percentIs(fiveHour.UsedPercent, 10) {
		t.Fatalf("command code five-hour used share = %v, want 10", fiveHour.UsedPercent)
	}
	if !SupportsWindowCapacity("commandcode", fiveHour) {
		t.Fatal("command code five-hour window is not estimable")
	}
	ccObserved := *fiveHour.ResetAtMS - 2*hourMS
	ccFromMS, ccToMS, ccReason := WindowCycleRange(fiveHour, ccObserved, ccObserved)
	if ccReason != "" || ccFromMS != *fiveHour.ResetAtMS-5*hourMS || ccToMS != ccObserved {
		t.Fatalf("five-hour cycle range = [%d, %d) reason %q, want [%d, %d)", ccFromMS, ccToMS, ccReason, *fiveHour.ResetAtMS-5*hourMS, ccObserved)
	}
	capacity, reason = EstimateWindowCapacity("commandcode", fiveHour, WindowUsage{Requests: 1, Tokens: 1_000_000}, nil)
	if reason != "" || capacity == nil || capacity.Tokens != 10_000_000 {
		t.Fatalf("five-hour estimate = %+v reason %q, want 10,000,000 tokens", capacity, reason)
	}
	// The PRD's 5.3% at 10% used is the shared formula's own result.
	if capacity.ErrorPercent != 5.3 {
		t.Errorf("five-hour error = %v, want 5.3", capacity.ErrorPercent)
	}
}

// A monthly window's estimate carries the uncertainty of the start derived from
// an approximated period: two days of a 720-hour month, added to the shared
// rounding term. The same window read by Codex, which states its own period,
// keeps the rounding term alone — so the term belongs to the reader, not to the
// window's shape.
func TestCapacityErrorCarriesTheApproximatedMonthlyStart(t *testing.T) {
	opencode, err := ParseOpenCodeUsage([]byte(openCodeCapacityFixture), 0)
	if err != nil {
		t.Fatal(err)
	}
	opencodeMonthly := capacityWindowByID(t, opencode, "monthly")
	capacity, reason := EstimateWindowCapacity("opencode", opencodeMonthly, WindowUsage{Requests: 10, Tokens: 1_000_000}, nil)
	if reason != "" || capacity == nil {
		t.Fatalf("opencode monthly estimate = %v reason %q", capacity, reason)
	}
	// 0.5 / 29.5 = 1.7 for the rounding, plus 48h / 720h = 6.7 for the start.
	if capacity.ErrorPercent != 8.4 {
		t.Errorf("opencode monthly error = %v, want 8.4", capacity.ErrorPercent)
	}

	const nowMS int64 = 1794900000000
	ccCredits := `{"credits":{"monthlyCredits":56},"windowLimits":{"limited":true}}`
	_, commandcode, err := ParseCommandCodeQuota([]byte(ccCredits), []byte(commandCodeCapacitySubscription), nowMS)
	if err != nil {
		t.Fatal(err)
	}
	ccMonthly := capacityWindowByID(t, commandcode, "monthly")
	if capacity, reason = EstimateWindowCapacity("commandcode", ccMonthly, WindowUsage{Requests: 10, Tokens: 1_000_000}, nil); capacity != nil || reason != CapacityReasonNoReading {
		t.Fatalf("command code monthly estimate = %+v reason %q, want none with no_reading", capacity, reason)
	}

	// Codex meters a monthly period it states itself, so the start is not an
	// approximation and the estimate keeps the rounding term only.
	_, codexWindows, _, err := ParseCodexUsage([]byte(`{
		"plan_type": "plus",
		"rate_limit": {
			"allowed": true,
			"limit_reached": false,
			"primary_window": {"used_percent": 25, "limit_window_seconds": 2592000, "reset_after_seconds": 86400},
			"secondary_window": null
		},
		"code_review_rate_limit": null
	}`), nowMS)
	if err != nil {
		t.Fatal(err)
	}
	codexMonthly := capacityWindowByID(t, codexWindows, "monthly")
	if !SupportsWindowCapacity("codex", codexMonthly) {
		t.Fatal("codex monthly window is not estimable")
	}
	capacity, reason = EstimateWindowCapacity("codex", codexMonthly, WindowUsage{Requests: 10, Tokens: 1_000_000}, nil)
	if reason != "" || capacity == nil {
		t.Fatalf("codex monthly estimate = %v reason %q", capacity, reason)
	}
	if capacity.ErrorPercent != 2.0 {
		t.Errorf("codex monthly error = %v, want the rounding term alone (2.0)", capacity.ErrorPercent)
	}
	// The very same window shape, read as an OpenCode monthly window, gains the
	// start term: 0.5 / 24.5 = 2.0 plus 6.7.
	capacity, reason = EstimateWindowCapacity("opencode", codexMonthly, WindowUsage{Requests: 10, Tokens: 1_000_000}, nil)
	if reason != "" || capacity == nil {
		t.Fatalf("shape-only estimate = %v reason %q", capacity, reason)
	}
	if capacity.ErrorPercent != 8.7 {
		t.Errorf("shape-only error = %v, want 8.7", capacity.ErrorPercent)
	}
}
