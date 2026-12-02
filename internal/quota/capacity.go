package quota

import (
	"math"
	"strings"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
)

// CapacityMinUsedPercent and capacityMinPricedShare name the estimate's two
// gates. The values live in the advice package's limits so the capacity page and
// the subscription advice's evidence panel cannot drift onto different
// thresholds; these aliases keep the quota package's public name for callers
// that already read it.
const CapacityMinUsedPercent = advice.CapacityMinUsedPercent

const capacityMinPricedShare = advice.CapacityMinPricedShare

// capacityResetTolerancePercent absorbs upstream rounding when an earlier
// reading of the same cycle is compared with the current one.
const capacityResetTolerancePercent = 1.0

// capacityRollingBoundaryToleranceMS absorbs the sub-second skew between a
// rolling window's advertised reset and the observation that read it. Upstream
// sets reset = observation + period, so the derived start lands a few hundred
// milliseconds after the observation (253ms observed in production). Only a
// small positive overshoot is treated as rolling: a larger gap is a genuinely
// unknown boundary, and a start before the observation stays an ordinary cycle.
const capacityRollingBoundaryToleranceMS int64 = 2000

// usedPercentHalfStep is half of the one-point granularity upstream reports.
const usedPercentHalfStep = 0.5

// capacityMonthlyStartUncertaintyHours bounds how far the real billing cycle can
// start from the instant a monthly window derives as reset minus period. OpenCode
// and Command Code state a 720-hour stand-in for a calendar month, so a 28- or
// 31-day cycle puts the derived start up to two days away from the true one, and
// the recorded usage of the interval therefore covers a slightly different span
// than the reading's used share describes.
const capacityMonthlyStartUncertaintyHours = 48.0

// Reasons a window carries no capacity estimate. They are wire values the
// console maps to its own copy.
const (
	CapacityReasonScopeUnknown       = "scope_unknown"
	CapacityReasonHistoryUnavailable = "history_unavailable"
	CapacityReasonUsageUnavailable   = "usage_unavailable"
	// CapacityReasonBoundaryUnknown: the cycle start cannot be derived, because
	// the reset instant or the period is missing or only approximate.
	CapacityReasonBoundaryUnknown = "boundary_unknown"
	// CapacityReasonRollingWindow: reset is one period after the observation, so
	// the window rolls forward with the clock instead of starting a fixed cycle.
	// It has no cycle start to derive, but the last period is still a meaningful
	// recorded-usage interval.
	CapacityReasonRollingWindow = "rolling_window"
	// CapacityReasonExpired: the cycle the reading describes has already ended.
	CapacityReasonExpired = "expired"
	// CapacityReasonStale: the windows were kept from an earlier observation
	// because the credential is disabled or its refresh failed.
	CapacityReasonStale = "stale"
	// CapacityReasonNoReading: upstream published no used share for the window, or
	// the window has no common denominator to scale that share by (Command Code's
	// monthly credit window, whose allowance differs by model).
	CapacityReasonNoReading = "no_reading"
	// CapacityReasonLowUsage: the used share is below CapacityMinUsedPercent.
	CapacityReasonLowUsage = "low_usage"
	// CapacityReasonNoTraffic: quota was consumed but no request of this
	// credential was recorded in the cycle, so it was spent outside the gateway.
	CapacityReasonNoTraffic = "no_traffic"
	// CapacityReasonResetMidCycle: an earlier reading inside the same cycle was
	// higher, so the counter was reset part-way and the recorded usage no
	// longer corresponds to the used share.
	CapacityReasonResetMidCycle = "reset_mid_cycle"
)

// WindowUsage is what this deployment recorded for a credential inside a
// window's current cycle, up to the moment the used share was observed.
type WindowUsage struct {
	FromMS         int64 `json:"from_ms"`
	ToMS           int64 `json:"to_ms"`
	Requests       int64 `json:"requests"`
	PricedRequests int64 `json:"priced_requests"`
	Tokens         int64 `json:"tokens"`
	CostNanos      int64 `json:"cost_nanos"`
}

// WindowCapacity is the estimated size of a whole window: the recorded usage
// scaled to 100% of the quota. It is not a projection of what will have been
// used when the window ends.
type WindowCapacity struct {
	Tokens       int64  `json:"tokens"`
	Basis        string `json:"basis"`
	ObservedAtMS int64  `json:"observed_at_ms"`
	FromMS       int64  `json:"from_ms"`
	ResetAtMS    int64  `json:"reset_at_ms"`
	// CostNanos is nil when too much of the cycle's usage is unpriced.
	CostNanos *int64 `json:"cost_nanos,omitempty"`
	// ErrorPercent is the relative uncertainty, in percent, that upstream's
	// whole-point rounding of the used share puts on the estimate.
	ErrorPercent float64 `json:"error_percent"`
}

// ObservedWindows is one earlier quota observation of a credential.
type ObservedWindows struct {
	ObservedAtMS int64
	Windows      []QuotaWindow
}

// SupportsWindowCapacity identifies supported global or model-metered windows.
// Scoped windows still need a complete mapping before any usage is counted;
// a feature allowance has no model-only numerator and stays unsupported.
//
// OpenCode and Command Code meter one subscription allowance across fixed
// windows, so their standard windows estimate on the same terms as Codex's and
// Claude's. Three shapes stay out: OpenCode's rolling window, which carries no
// fixed period (WindowCycleRange still reports rolling_window for it); a
// Command Code monthly credit window, whose allowance is per model rather than
// one plan-level denominator, so no whole-window size can be derived from the
// used share; and any window whose scope metadata or period is incomplete.
func SupportsWindowCapacity(provider string, window QuotaWindow) bool {
	switch provider {
	case "codex", "claude", "antigravity":
		if window.Scope == "model" || provider == "antigravity" && window.Scope == "group" {
			return true
		}
		if provider == "antigravity" || window.Scope != "standard" || window.Model != "" {
			return false
		}
		switch window.Kind {
		case "five_hour", "daily", "weekly", "monthly":
			return true
		}
		return window.ID == "five_hour" || window.ID == "seven_day"
	case "opencode", "commandcode":
		// Both readers emit standard-scope windows with no model or family
		// metadata; anything scoped has no single allowance to scale to.
		if window.Scope != "standard" || window.Model != "" || len(window.ModelFamilies) > 0 {
			return false
		}
		// The reader must supply the period itself: a window without one has no
		// cycle length to scale the recorded usage up to.
		if window.PeriodHours == nil || *window.PeriodHours <= 0 {
			return false
		}
		switch window.Kind {
		case "five_hour", "weekly":
			return true
		case "monthly":
			// Only OpenCode publishes one monthly allowance per subscription.
			// Command Code's monthly credits are granted per model, so its used
			// share has no single denominator the token total can be scaled by.
			return provider == "opencode"
		}
		return false
	}
	return false
}

// WindowCapacityWithheldReason names the cause for a window that is not
// estimable but would otherwise look estimable: without it the console shows no
// capacity line at all, and the operator cannot tell that a figure was withheld
// deliberately. A window with no stated cause still renders no line.
func WindowCapacityWithheldReason(provider string, window QuotaWindow) string {
	if provider == "commandcode" && window.Kind == "monthly" {
		return CapacityReasonNoReading
	}
	return ""
}

// WindowCycleRange returns the half-open range of recorded usage that the
// window's used share accounts for. It ends at the observation rather than at
// "now": requests made after the reading are not part of the share it reports,
// and counting them would inflate the estimate until the next refresh.
func WindowCycleRange(window QuotaWindow, observedAtMS, nowMS int64) (fromMS, toMS int64, reason string) {
	// A window upstream itself names rolling has no fixed cycle even when it
	// publishes no period; the phase-1 tolerance only recognises the shape. A
	// kind-based skip matters for readers whose rolling window states no period
	// (OpenCode): the alternative is reporting a boundary that never exists.
	if strings.EqualFold(strings.TrimSpace(window.Kind), "rolling") {
		return 0, 0, CapacityReasonRollingWindow
	}
	if window.ResetAtMS == nil || window.PeriodHours == nil || *window.PeriodHours <= 0 || math.IsNaN(*window.PeriodHours) || math.IsInf(*window.PeriodHours, 0) {
		return 0, 0, CapacityReasonBoundaryUnknown
	}
	if window.ResetAccuracy != "exact" && window.ResetAccuracy != "derived" {
		return 0, 0, CapacityReasonBoundaryUnknown
	}
	resetAtMS := *window.ResetAtMS
	if resetAtMS <= nowMS {
		return 0, 0, CapacityReasonExpired
	}
	periodMSFloat := *window.PeriodHours * float64(time.Hour/time.Millisecond)
	if math.IsNaN(periodMSFloat) || math.IsInf(periodMSFloat, 0) || periodMSFloat <= 0 || periodMSFloat >= float64(math.MaxInt64) {
		return 0, 0, CapacityReasonBoundaryUnknown
	}
	periodMS := int64(periodMSFloat)
	if resetAtMS < math.MinInt64+periodMS {
		return 0, 0, CapacityReasonBoundaryUnknown
	}
	fromMS = resetAtMS - periodMS
	toMS = min(observedAtMS, resetAtMS)
	if toMS <= fromMS {
		// A rolling window advertises its reset exactly one period ahead, which
		// puts the derived start at (or up to a few hundred milliseconds after)
		// the observation. That is a known rolling shape, not an unknown cycle.
		if fromMS <= toMS+capacityRollingBoundaryToleranceMS {
			return 0, 0, CapacityReasonRollingWindow
		}
		return 0, 0, CapacityReasonBoundaryUnknown
	}
	return fromMS, toMS, ""
}

// WindowTrailingUsageRange returns the period immediately before the observation.
// A rolling window accounts for exactly that interval, and a window whose reset
// is unknown but whose period is known can use the same interval for the
// zero-traffic shortcut. It never supplies a cycle start to prediction: callers
// keep the boundary unknown and read usage only.
func WindowTrailingUsageRange(window QuotaWindow, observedAtMS int64) (fromMS, toMS int64, ok bool) {
	if window.PeriodHours == nil || *window.PeriodHours <= 0 || math.IsNaN(*window.PeriodHours) || math.IsInf(*window.PeriodHours, 0) {
		return 0, 0, false
	}
	periodMSFloat := *window.PeriodHours * float64(time.Hour/time.Millisecond)
	if math.IsNaN(periodMSFloat) || math.IsInf(periodMSFloat, 0) || periodMSFloat <= 0 || periodMSFloat >= float64(math.MaxInt64) {
		return 0, 0, false
	}
	periodMS := int64(periodMSFloat)
	if observedAtMS < math.MinInt64+periodMS {
		return 0, 0, false
	}
	return observedAtMS - periodMS, observedAtMS, true
}

// capacityStartUncertaintyPercent is the relative uncertainty the estimate
// inherits because its cycle start is derived from an approximated period. It is
// a fraction of the period, not a percentage, so it adds to the shared rounding
// term before the result is rounded to one decimal.
//
// Only OpenCode's monthly window qualifies: it states 720 hours for a calendar
// month the vendor resets on its own billing cycle, so the derived start sits up
// to capacityMonthlyStartUncertaintyHours away from the real one and the
// recorded usage covers a slightly different interval than the used share
// describes. Command Code's monthly window states the same stand-in period, but
// it is never estimated (its allowance is per model), so it carries no term.
func capacityStartUncertaintyPercent(provider string, window QuotaWindow) float64 {
	if provider != "opencode" {
		return 0
	}
	if window.Kind != "monthly" || window.PeriodHours == nil || *window.PeriodHours <= 0 ||
		math.IsNaN(*window.PeriodHours) || math.IsInf(*window.PeriodHours, 0) {
		return 0
	}
	return capacityMonthlyStartUncertaintyHours / *window.PeriodHours
}

// PeakUsedPercent returns the highest used share earlier observations reported
// for the window while inside [fromMS, toMS).
func PeakUsedPercent(history []ObservedWindows, windowID string, fromMS, toMS int64) *float64 {
	var peak *float64
	for _, observation := range history {
		if observation.ObservedAtMS < fromMS || observation.ObservedAtMS >= toMS {
			continue
		}
		for _, window := range observation.Windows {
			if window.ID != windowID || window.UsedPercent == nil {
				continue
			}
			if peak == nil || *window.UsedPercent > *peak {
				used := *window.UsedPercent
				peak = &used
			}
		}
	}
	return peak
}

// EstimateWindowCapacity scales a cycle's recorded usage to the whole window.
// earlierPeak is the highest used share seen earlier in the same cycle, or nil.
//
// provider decides one extra term in the error: OpenCode states its monthly
// period as a 720-hour stand-in for the vendor's billing cycle, so the derived
// cycle start can be off by up to capacityMonthlyStartUncertaintyHours and the
// estimate inherits that share of the period as relative uncertainty. Codex,
// Claude and Antigravity state the period their payload meters, so their
// estimates and their error figures stay exactly as before.
func EstimateWindowCapacity(provider string, window QuotaWindow, usage WindowUsage, earlierPeak *float64) (*WindowCapacity, string) {
	if provider == "commandcode" && window.Kind == "monthly" {
		return nil, CapacityReasonNoReading
	}
	if window.HasIncompleteHistory {
		return nil, CapacityReasonHistoryUnavailable
	}
	if window.HasMidCycleReset {
		return nil, CapacityReasonResetMidCycle
	}
	if window.UsedPercent == nil || math.IsNaN(*window.UsedPercent) || math.IsInf(*window.UsedPercent, 0) || *window.UsedPercent > 100 || *window.UsedPercent < 0 {
		return nil, CapacityReasonNoReading
	}
	usedPercent := *window.UsedPercent
	if usedPercent < CapacityMinUsedPercent {
		return nil, CapacityReasonLowUsage
	}
	if earlierPeak != nil && *earlierPeak > usedPercent+capacityResetTolerancePercent {
		return nil, CapacityReasonResetMidCycle
	}
	if usage.Requests <= 0 {
		return nil, CapacityReasonNoTraffic
	}

	scale := 100 / usedPercent
	// Two independent sources move this estimate. Upstream rounds the used share
	// to whole points, and an approximated monthly period moves the cycle start
	// the numerator is measured from. Each term is a worst-case bound rather than
	// a standard deviation, so the bounds add: a root-sum-square would assume
	// random, independent errors and can understate a hard bound the page states
	// as "±X%". The rounding term keeps its existing formula unchanged.
	errorPercent := usedPercentHalfStep/(usedPercent-usedPercentHalfStep) +
		capacityStartUncertaintyPercent(provider, window)
	capacity := &WindowCapacity{
		Tokens:       int64(math.Round(float64(usage.Tokens) * scale)),
		Basis:        "current_cycle",
		ObservedAtMS: usage.ToMS, FromMS: usage.FromMS,
		ErrorPercent: math.Round(errorPercent*1000) / 10,
	}
	if float64(usage.PricedRequests) >= float64(usage.Requests)*capacityMinPricedShare {
		costNanos := int64(math.Round(float64(usage.CostNanos) * scale))
		capacity.CostNanos = &costNanos
	}
	if window.ResetAtMS != nil {
		capacity.ResetAtMS = *window.ResetAtMS
	}
	return capacity, ""
}
