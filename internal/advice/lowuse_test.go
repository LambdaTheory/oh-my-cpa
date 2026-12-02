package advice

import "testing"

func lowUseAllObserved() LowUseEvidence {
	return LowUseEvidence{
		UsePercentAtCycleEnd: []float64{6, 4},
		IsDisabledObserved:   true,
		IsExhaustedObserved:  true,
		IsCooldownObserved:   true,
		IsAttemptObserved:    true,
		IsPriorityObserved:   true,
	}
}

func TestAssessLowUseNeedsTwoCompleteCycles(t *testing.T) {
	evidence := lowUseAllObserved()
	evidence.UsePercentAtCycleEnd = []float64{5}
	if got := AssessLowUse(evidence); got.IsLowUse || got.Reason != "" {
		t.Fatalf("one cycle produced %+v, want no verdict", got)
	}
}

func TestAssessLowUseHighUseIsNotLowUse(t *testing.T) {
	evidence := lowUseAllObserved()
	evidence.UsePercentAtCycleEnd = []float64{5, 20}
	if got := AssessLowUse(evidence); got.IsLowUse {
		t.Fatalf("a cycle at the ceiling produced %+v", got)
	}
	evidence.UsePercentAtCycleEnd = []float64{19.9, 19.9}
	if got := AssessLowUse(evidence); !got.IsLowUse {
		t.Fatal("just under the ceiling was not counted as low use")
	}
}

// The order is the point: a disabled card must not be reported as "not called",
// and a card with unread state must not be attributed a cause at all.
func TestAssessLowUseOrderAndMissingEvidence(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*LowUseEvidence)
		want   string
	}{
		{"disabled first", func(e *LowUseEvidence) { e.IsDisabled = true; e.Successes = 0 }, LowUseReasonDisabled},
		{"exhausted before failures", func(e *LowUseEvidence) { e.IsExhausted = true; e.FailedAttempts = 9; e.Attempts = 10 }, LowUseReasonExhausted},
		{"cooling before failures", func(e *LowUseEvidence) { e.IsCooling = true; e.FailedAttempts = 9; e.Attempts = 10 }, LowUseReasonCooling},
		{"failures over half", func(e *LowUseEvidence) {
			e.Attempts = 10
			e.FailedAttempts = 6
			e.StatusClassCounts = map[string]int64{"429": 6}
		}, LowUseReasonFailed},
		{"exactly half is a failure", func(e *LowUseEvidence) {
			e.Attempts = 10
			e.FailedAttempts = 5
			e.StatusClassCounts = map[string]int64{"5xx": 5}
		}, LowUseReasonFailed},
		{"not turned to", func(e *LowUseEvidence) {
			e.Attempts = 10
			e.FailedAttempts = 0
			e.Priority = 1
			e.ClassPeerPriority = 5
			e.Successes = 1
			e.ClassPeerSuccesses = 100
		}, LowUseReasonNotTurned},
		{"not called", func(e *LowUseEvidence) {
			e.Attempts = 0
			e.Priority = 5
			e.ClassPeerPriority = 5
			e.Successes = 0
			e.ClassPeerSuccesses = 0
		}, LowUseReasonNotCalled},
		{"disabled unobserved", func(e *LowUseEvidence) { e.IsDisabledObserved = false }, LowUseReasonUndetermined},
		{"exhausted unobserved", func(e *LowUseEvidence) { e.IsExhaustedObserved = false }, LowUseReasonUndetermined},
		{"cooldown unobserved", func(e *LowUseEvidence) { e.IsCooldownObserved = false }, LowUseReasonUndetermined},
		{"attempts unobserved", func(e *LowUseEvidence) { e.IsAttemptObserved = false }, LowUseReasonUndetermined},
		{"priority unobserved", func(e *LowUseEvidence) {
			e.Attempts = 0
			e.IsPriorityObserved = false
		}, LowUseReasonUndetermined},
	}
	for _, tc := range cases {
		evidence := lowUseAllObserved()
		evidence.Attempts = 0
		evidence.Priority = 5
		evidence.ClassPeerPriority = 5
		tc.mutate(&evidence)
		got := AssessLowUse(evidence)
		if !got.IsLowUse {
			t.Fatalf("%s: not reported as low use", tc.name)
		}
		if got.Reason != tc.want {
			t.Fatalf("%s: reason = %q, want %q", tc.name, got.Reason, tc.want)
		}
	}
}

// Only "not turned to" gets the lending link; every other cause has no such
// action, and offering one would suggest a change that does not address it.
func TestAssessLowUseLendingLinkOnlyForNotTurned(t *testing.T) {
	evidence := lowUseAllObserved()
	evidence.Attempts = 0
	evidence.Priority = 1
	evidence.ClassPeerPriority = 5
	evidence.Successes = 0
	evidence.ClassPeerSuccesses = 10
	if got := AssessLowUse(evidence); !got.HasLendingLink {
		t.Fatalf("not_turned lacked the lending link: %+v", got)
	}

	evidence.IsDisabled = true
	if got := AssessLowUse(evidence); got.HasLendingLink {
		t.Fatalf("disabled carried a lending link: %+v", got)
	}
}

func TestAssessLowUseFailureDetail(t *testing.T) {
	evidence := lowUseAllObserved()
	evidence.Attempts = 10
	evidence.FailedAttempts = 7
	evidence.StatusClassCounts = map[string]int64{"429": 4, "5xx": 2, "other": 1}
	got := AssessLowUse(evidence)
	if got.Detail != "429 × 4、5xx × 2、other × 1" {
		t.Fatalf("detail = %q", got.Detail)
	}

	// A failure whose status was never recorded has no breakdown; the row must
	// not invent "other".
	evidence.StatusClassCounts = nil
	if got := AssessLowUse(evidence); got.Detail != "" {
		t.Fatalf("detail = %q, want empty without a breakdown", got.Detail)
	}
}

// "Not called" needs the whole class to be quiet. A card with a little traffic
// beside busy peers is unexplained, not idle.
func TestAssessLowUseNotCalledRequiresQuietPeers(t *testing.T) {
	evidence := lowUseAllObserved()
	evidence.Attempts = 0
	evidence.Successes = 0
	evidence.Priority = 5
	evidence.ClassPeerPriority = 5
	evidence.ClassPeerSuccesses = 0
	got := AssessLowUse(evidence)
	if got.Reason != LowUseReasonNotCalled {
		t.Fatalf("reason = %q, want not_called", got.Reason)
	}
	if got.Detail != "OMC 里 0 次" {
		t.Fatalf("detail = %q", got.Detail)
	}

	// Same card, busy peers, priority not lower: nothing explains it.
	evidence.Successes = 2
	evidence.Attempts = 2
	evidence.ClassPeerSuccesses = 200
	if got := AssessLowUse(evidence); got.Reason != ReasonUndetermined {
		t.Fatalf("reason = %q, want undetermined when traffic has no explanation", got.Reason)
	}
}
