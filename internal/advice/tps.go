package advice

import "sort"

// Throughput is a clue, never a grade.
//
// A card's speed says nothing about how well its model thinks: a long prompt, a
// noisy link or a busy hour all move the number, and none of them is quality.
// The evidence panel therefore shows throughput beside a card and never feeds it
// into the value comparison (D10 option B).
//
// The figure is total output over total time, not the average of per-request
// rates. A per-request mean lets one tiny, fast request outweigh the long ones
// that actually took the time, and the operator reads the result as "how fast
// this card feels". Weighting by time answers that question and needs no
// per-request averaging.

// RequestSample is one request's contribution to throughput.
//
// A caller that cannot tell whether a request succeeded or was warmed up must
// not pass it: the filter below only drops what it can see, and an unfiltered
// failure silently lowers the speed of a perfectly good card.
type RequestSample struct {
	// OutputTokens is what the model emitted; zero means there is no rate to
	// compute and the sample is dropped.
	OutputTokens int64
	// DurationMS is total time, including time to first token, so the figure
	// means "from request to last token" rather than "while streaming".
	DurationMS int64
	// IsFailed marks a request the gateway refused or that errored.
	IsFailed bool
	// IsWarmup marks a request sent to warm a credential or a cache; its
	// duration says more about startup than about the card.
	IsWarmup bool
}

// TPSInput asks for one (model, card) throughput. The caller selects the
// requests (one model, one card, the retention window it wants) and this
// package only measures them: filtering by age belongs to the caller that knows
// the request rows' own retention.
type TPSInput struct {
	Samples []RequestSample
}

// Throughput is one (model, card) speed.
type Throughput struct {
	// TPS is output tokens per second, weighted by time. Zero when the samples
	// are too few or carry no measurable time.
	TPS float64
	// Samples is how many requests survived the filter and the sample floor.
	Samples int
	// IsShown is true only when Samples reached MinTPSSamples. A below-floor
	// figure is withheld rather than shown greyed: a speed from three requests
	// reads as a measured fact.
	IsShown bool
}

// ComputeTPS returns the time-weighted output rate for one (model, card).
//
// The filter runs before the floor: a card whose 40 requests were all warmups
// has no throughput, and the floor is counted over usable requests so a pile of
// dropped ones cannot lift a thin sample over the line.
func ComputeTPS(input TPSInput) Throughput {
	totalTokens := int64(0)
	totalMS := int64(0)
	usable := 0
	for _, sample := range input.Samples {
		if sample.IsFailed || sample.IsWarmup {
			continue
		}
		if sample.OutputTokens <= 0 || sample.DurationMS <= 0 {
			continue
		}
		totalTokens += sample.OutputTokens
		totalMS += sample.DurationMS
		usable++
	}
	if usable == 0 || totalMS <= 0 {
		return Throughput{}
	}

	tps := float64(totalTokens) * 1000 / float64(totalMS)
	return Throughput{
		TPS:     tps,
		Samples: usable,
		IsShown: usable >= MinTPSSamples,
	}
}

// TPSKey identifies one throughput row: a model on one card. A card serving
// several models gets one row per model, because a single number across models
// would compare a fast small model with a slow large one and call it card speed.
type TPSKey struct {
	AuthIndex string
	Model     string
}

// TPSCandidate is one raw request attributed to a card and a model.
type TPSCandidate struct {
	TPSKey
	RequestSample
}

// TPSRow is one (model, card) throughput as the evidence panel lists it.
type TPSRow struct {
	TPSKey
	Throughput
}

// SummarizeTPS groups requests by (model, card) and returns one row per group,
// sorted so the evidence panel's order does not depend on map iteration order.
// Only rows that clear the sample floor are returned: an operator comparing cards
// is better served by a shorter table than by one padded with thin readings.
func SummarizeTPS(candidates []TPSCandidate) []TPSRow {
	grouped := map[TPSKey][]RequestSample{}
	for _, candidate := range candidates {
		grouped[candidate.TPSKey] = append(grouped[candidate.TPSKey], candidate.RequestSample)
	}
	keys := make([]TPSKey, 0, len(grouped))
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].AuthIndex != keys[j].AuthIndex {
			return keys[i].AuthIndex < keys[j].AuthIndex
		}
		return keys[i].Model < keys[j].Model
	})

	rows := make([]TPSRow, 0, len(keys))
	for _, key := range keys {
		throughput := ComputeTPS(TPSInput{Samples: grouped[key]})
		if !throughput.IsShown {
			continue
		}
		rows = append(rows, TPSRow{TPSKey: key, Throughput: throughput})
	}
	return rows
}
