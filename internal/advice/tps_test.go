package advice

import "testing"

func sample(tokens, durationMS int64) RequestSample {
	return RequestSample{OutputTokens: tokens, DurationMS: durationMS}
}

// The figure is total output over total time, so a long slow request weighs more
// than a short fast one. A per-request mean would invert this.
func TestComputeTPSIsTimeWeighted(t *testing.T) {
	got := ComputeTPS(TPSInput{Samples: []RequestSample{
		sample(1000, 10_000), // 100 tok/s
		{OutputTokens: 10, DurationMS: 100, IsWarmup: true},
	}})
	if got.TPS != 100 {
		t.Fatalf("tps = %v, want 100", got.TPS)
	}
	if got.Samples != 1 || got.IsShown {
		t.Fatalf("got %+v, want one usable sample below the floor", got)
	}

	// Two requests: 9000 tokens in 9 s and 100 in 1 s. Time-weighted is 910 tok/s;
	// a per-request mean would be 550.
	weighted := ComputeTPS(TPSInput{Samples: []RequestSample{sample(9000, 9000), sample(100, 1000)}})
	if weighted.TPS != 910 {
		t.Fatalf("tps = %v, want 910 (9100 tokens over 10 s)", weighted.TPS)
	}
}

func TestComputeTPSFiltersFailuresWarmupsAndEmptyRequests(t *testing.T) {
	got := ComputeTPS(TPSInput{Samples: []RequestSample{
		{OutputTokens: 500, DurationMS: 1000, IsFailed: true},
		{OutputTokens: 500, DurationMS: 1000, IsWarmup: true},
		{OutputTokens: 0, DurationMS: 1000},
		{OutputTokens: 500, DurationMS: 0},
		{OutputTokens: 100, DurationMS: 1000},
	}})
	if got.Samples != 1 || got.TPS != 100 {
		t.Fatalf("got %+v, want only the one usable request", got)
	}
}

// The floor counts usable requests, so a pile of dropped requests cannot lift a
// thin sample over the line.
func TestComputeTPSFloorCountsUsableRequests(t *testing.T) {
	var samples []RequestSample
	for i := 0; i < MinTPSSamples-1; i++ {
		samples = append(samples, sample(100, 1000))
	}
	justBelow := ComputeTPS(TPSInput{Samples: samples})
	if justBelow.IsShown {
		t.Fatalf("%d usable samples were shown; the floor is %d", justBelow.Samples, MinTPSSamples)
	}

	samples = append(samples, sample(100, 1000))
	atFloor := ComputeTPS(TPSInput{Samples: samples})
	if !atFloor.IsShown || atFloor.Samples != MinTPSSamples {
		t.Fatalf("at the floor: %+v", atFloor)
	}

	// 40 requests, all failed: still nothing to show.
	var failed []RequestSample
	for i := 0; i < 40; i++ {
		failed = append(failed, RequestSample{OutputTokens: 100, DurationMS: 1000, IsFailed: true})
	}
	if got := ComputeTPS(TPSInput{Samples: failed}); got.IsShown || got.Samples != 0 {
		t.Fatalf("all-failed set produced %+v", got)
	}
}

func TestComputeTPSWithoutSamples(t *testing.T) {
	if got := ComputeTPS(TPSInput{}); got != (Throughput{}) {
		t.Fatalf("got %+v, want zero throughput", got)
	}
}

// One row per (model, card), sorted, and thin rows withheld rather than listed.
func TestSummarizeTPSGroupsAndSorts(t *testing.T) {
	candidates := []TPSCandidate{}
	for i := 0; i < MinTPSSamples; i++ {
		candidates = append(candidates, TPSCandidate{TPSKey: TPSKey{AuthIndex: "card-b", Model: "m-1"}, RequestSample: sample(100, 1000)})
		candidates = append(candidates, TPSCandidate{TPSKey: TPSKey{AuthIndex: "card-a", Model: "m-2"}, RequestSample: sample(200, 1000)})
	}
	// One thin row, which must not appear.
	candidates = append(candidates, TPSCandidate{TPSKey: TPSKey{AuthIndex: "card-c", Model: "m-3"}, RequestSample: sample(100, 1000)})

	rows := SummarizeTPS(candidates)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].AuthIndex != "card-a" || rows[1].AuthIndex != "card-b" {
		t.Fatalf("order = %s,%s, want card-a then card-b", rows[0].AuthIndex, rows[1].AuthIndex)
	}
	if rows[0].TPS != 200 || rows[1].TPS != 100 {
		t.Fatalf("tps = %v,%v, want 200,100", rows[0].TPS, rows[1].TPS)
	}
}
