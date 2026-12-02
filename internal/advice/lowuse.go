package advice

import "strconv"

// "Barely used" is a question, not a verdict.
//
// A card that took six percent of its quota over two cycles might be switched
// off, out of quota, cooling down after errors, failing its calls, simply queued
// behind its siblings, or genuinely unused. Those point at different actions -
// none of them "cancel the subscription", which this section never suggests - so
// the reason is attributed in a fixed order and stops at the first cause that
// fits.
//
// The order matters because the causes overlap: a disabled card also shows no
// calls, and a cooling card also shows failures. Checking "no calls" first would
// label every outage as idleness. The order below runs from causes the operator
// can confirm from a reading to ones that only show up in request history.

// LowUseEvidence is what the caller could observe about one card. A zero value
// means "not observed", never "false": the difference between "this card is not
// disabled" and "nobody checked whether it is disabled" decides whether the
// reason can be attributed at all.
type LowUseEvidence struct {
	// UsePercentAtCycleEnd is each complete cycle's end-of-cycle use, oldest
	// first. Fewer than LowUseCycles entries means the card cannot be judged
	// low-use yet.
	UsePercentAtCycleEnd []float64

	// IsDisabledObserved says the disabled flag was read at all.
	IsDisabledObserved bool
	IsDisabled         bool

	// IsExhaustedObserved says the whole-card windows were read. IsExhausted is
	// true when a whole-card window hit its cap or had no remaining credit in
	// either cycle.
	IsExhaustedObserved bool
	IsExhausted         bool

	// IsCooldownObserved says the error-push records were readable. The push
	// only exists while OMC is connected, so an unread push must not be read as
	// "no cooldown".
	IsCooldownObserved bool
	IsCooling          bool

	// IsAttemptObserved says request attempts and their status codes were
	// readable for both cycles.
	IsAttemptObserved bool
	Attempts          int64
	FailedAttempts    int64
	// StatusClassCounts breaks failures down for the sentence, e.g.
	// {"429": 4, "5xx": 1}.
	StatusClassCounts map[string]int64

	// IsPriorityObserved says the card's lending priority was readable.
	IsPriorityObserved bool
	Priority           int64
	// ClassPeerPriority is the highest priority among the same class's other
	// cards; the card only counts as "not turned to" when it sits below them.
	ClassPeerPriority int64
	// ClassPeerSuccesses is the same class's other cards' successful requests
	// over the same window. "Far fewer" is judged against it.
	ClassPeerSuccesses int64
	Successes          int64
}

// LowUse is what the page says on a barely used card's row.
type LowUse struct {
	// IsLowUse is true only when the card has enough complete cycles and every
	// one of them ended under LowUseMaxUsedPercent.
	IsLowUse bool
	// Reason is one of the five causes or undetermined; empty when the card is
	// not low-use.
	Reason string
	// Detail is a short data line for the reason ("429 × 4", "OMC 里 0 次").
	Detail string
	// HasLendingLink is true only for not_turned: adjusting priority is the
	// one action that changes this cause.
	HasLendingLink bool
}

// Low-use reasons. They mirror the PRD's cause table; the spellings are wire
// values the console translates.
const (
	LowUseReasonDisabled  = "disabled"
	LowUseReasonExhausted = "exhausted"
	LowUseReasonCooling   = "cooling"
	LowUseReasonFailed    = "failed"
	LowUseReasonNotTurned = "not_turned"
	LowUseReasonNotCalled = "not_called"
	// LowUseReasonUndetermined is ReasonUndetermined: the card is low-use but a
	// fact needed to exclude a cause above is missing.
	LowUseReasonUndetermined = ReasonUndetermined
)

// AssessLowUse decides whether a card is barely used and, if so, why.
//
// A card with one complete cycle is not judged: one cycle is not a pattern, and
// labelling a card idle on its first reading would be the kind of confident
// wrong answer this section exists to avoid.
func AssessLowUse(evidence LowUseEvidence) LowUse {
	uses := evidence.UsePercentAtCycleEnd
	if len(uses) < LowUseCycles {
		return LowUse{}
	}
	for _, use := range uses[len(uses)-LowUseCycles:] {
		if use >= LowUseMaxUsedPercent {
			return LowUse{}
		}
	}

	result := LowUse{IsLowUse: true}
	// Each step either names the cause or declares the evidence missing. It never
	// falls through to a later cause it cannot rule out.
	if !evidence.IsDisabledObserved {
		result.Reason = LowUseReasonUndetermined
		return result
	}
	if evidence.IsDisabled {
		result.Reason = LowUseReasonDisabled
		return result
	}
	if !evidence.IsExhaustedObserved {
		result.Reason = LowUseReasonUndetermined
		return result
	}
	if evidence.IsExhausted {
		result.Reason = LowUseReasonExhausted
		return result
	}
	if !evidence.IsCooldownObserved {
		result.Reason = LowUseReasonUndetermined
		return result
	}
	if evidence.IsCooling {
		result.Reason = LowUseReasonCooling
		return result
	}
	if !evidence.IsAttemptObserved {
		result.Reason = LowUseReasonUndetermined
		return result
	}
	if evidence.Attempts > 0 && float64(evidence.FailedAttempts) >= float64(evidence.Attempts)*FailureMajorityShare {
		result.Reason = LowUseReasonFailed
		result.Detail = failureDetail(evidence.Attempts, evidence.FailedAttempts, evidence.StatusClassCounts)
		return result
	}
	// "Not turned to" needs the priority and the class's own traffic; without
	// both it is indistinguishable from "not called" and must not be guessed.
	if !evidence.IsPriorityObserved {
		result.Reason = LowUseReasonUndetermined
		return result
	}
	if evidence.Priority < evidence.ClassPeerPriority && evidence.Successes*2 < evidence.ClassPeerSuccesses {
		result.Reason = LowUseReasonNotTurned
		result.HasLendingLink = true
		return result
	}
	// "Not called" is only true when the whole class is quiet: a card with a
	// little traffic beside busy peers is not idle, it is simply not explained
	// by anything this evidence can see.
	if evidence.Successes <= LowUseNearZeroSuccesses && evidence.ClassPeerSuccesses <= LowUseNearZeroSuccesses {
		result.Reason = LowUseReasonNotCalled
		result.Detail = "OMC 里 0 次"
		return result
	}
	result.Reason = LowUseReasonUndetermined
	return result
}

// failureDetail renders the failure line without inventing a breakdown. A
// request recorded before status codes were kept has a failure but no category,
// and saying "other" for those would misreport where the calls went.
func failureDetail(attempts, failed int64, classes map[string]int64) string {
	if len(classes) == 0 {
		return ""
	}
	// A fixed order keeps the sentence stable between renders.
	order := []string{"429", "401", "403", "5xx", "other"}
	detail := ""
	seen := false
	for _, class := range order {
		count, ok := classes[class]
		if !ok || count <= 0 {
			continue
		}
		if seen {
			detail += "、"
		}
		detail += class + " × " + strconv.FormatInt(count, 10)
		seen = true
	}
	return detail
}
