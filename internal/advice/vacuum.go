package advice

import (
	"sort"
	"time"
)

// The quota vacuum is the stretch of one class's shared timeline during which
// none of its cards can serve a request.
//
// It answers a different question from the quota prediction. A prediction says
// whether one card's window runs out before it resets; the vacuum asks whether a
// class has any card left at all. Cards on different window scales (five hours,
// a week, a month) therefore have to share one line, each drawn with the single
// window that currently binds it.
//
// The function is a pure projection. The caller reads the windows, predictions,
// cooldowns and status flags, passes the clock in, and gets the timeline back.
// Nothing here fetches a reading, and every estimate comes from a prediction the
// caller already held (AC-22): the vacuum never invents a second forecast.

// VacuumSegmentKind is how one stretch of a card's line is drawn.
type VacuumSegmentKind string

const (
	// VacuumSegmentAvailable is time the card has quota for. Rows are a full
	// partition of the axis, so available stretches are emitted too.
	VacuumSegmentAvailable VacuumSegmentKind = "available"
	// VacuumSegmentExhausted is measured exhaustion: a whole-card window hit its
	// cap, or the card is disabled, or it is cooling until a known instant.
	VacuumSegmentExhausted VacuumSegmentKind = "exhausted"
	// VacuumSegmentExhaustedEstimated is estimated exhaustion: the prediction
	// says the window will run out before it resets.
	VacuumSegmentExhaustedEstimated VacuumSegmentKind = "exhausted_estimated"
	// VacuumSegmentRolling is a rolling window already at its cap: it has no reset
	// instant, so its stretch runs to the edge of the axis.
	VacuumSegmentRolling VacuumSegmentKind = "rolling"
)

// VacuumLaneState is the single state a card's row carries. The values are the
// ones the console already knows; facts that do not fit a state (disabled,
// cooling, expired, no window) travel in VacuumLane.Reason instead.
type VacuumLaneState string

const (
	VacuumLaneOK        VacuumLaneState = "ok"
	VacuumLaneExhausted VacuumLaneState = "exhausted"
	VacuumLaneEstimated VacuumLaneState = "estimated"
	VacuumLaneRolling   VacuumLaneState = "rolling"
	VacuumLaneStale     VacuumLaneState = "stale"
)

// Vacuum lane reasons explain a row whose state alone is not enough. The page
// turns them into copy; the Go side never writes the sentence.
const (
	VacuumReasonDisabled          = "disabled"
	VacuumReasonCooling           = "cooling"
	VacuumReasonExpired           = "expired"
	VacuumReasonNoWindow          = "no_window"
	VacuumReasonPredictionUnknown = "prediction_unknown"
	VacuumReasonResetImprecise    = "reset_imprecise"
)

// VacuumWindowShape is how a fixed window is scaled on the shared axis.
type VacuumWindowShape string

const (
	// VacuumShapeStandard is drawn to its true span.
	VacuumShapeStandard VacuumWindowShape = "standard"
	// VacuumShapeNarrow is a five-hour window: at a week's scale it is a sliver,
	// so it is drawn at least VacuumNarrowMinWidthMS wide and labelled with its
	// reset hour (AC-36).
	VacuumShapeNarrow VacuumWindowShape = "narrow"
	// VacuumShapeMonthly is a monthly window: when its reset falls past the right
	// edge the row is flagged and labelled with the reset date.
	VacuumShapeMonthly VacuumWindowShape = "monthly"
)

// VacuumNarrowMinWidthMS is the floor a five-hour window is drawn at. It is a
// drawing minimum: the segment's true instants still end at the reset, so counts
// and gaps are never widened by it.
const VacuumNarrowMinWidthMS = 2 * hourMS

// VacuumWindowStatus is the freshness of the newest reading.
type VacuumWindowStatus string

const (
	VacuumStatusFresh     VacuumWindowStatus = ""
	VacuumStatusStale     VacuumWindowStatus = "stale"
	VacuumStatusReadError VacuumWindowStatus = "reading_error"
)

// VacuumWindow is one whole-card quota window, already chosen by the caller as
// the window binding this card. Per-model windows stay out: only a window that
// governs the whole card can empty it (5.11).
type VacuumWindow struct {
	Name        string
	UsedPercent *float64
	// ResetAtMS is the instant this window resets; nil when the reader could not
	// establish it.
	ResetAtMS *int64
	// PeriodMS is the window length; it picks the drawing shape.
	PeriodMS int64
	// ResetImprecise means the reader could not pin the reset instant down. A
	// measured top still shades, but the window is kept out of the estimate
	// (AC-38).
	ResetImprecise bool
	// HasReading is false when no reading covers this window at all.
	HasReading bool
	// IsAtCap is the measured top: the reading itself says the window is spent.
	IsAtCap bool
	// IsRolling marks a window whose reset slides with the clock.
	IsRolling bool
}

// VacuumPrediction is the quota prediction's verdict for this window, passed in
// rather than recomputed. HasVerdict false, or a nil LastsUntilReset, means the
// prediction gave no verdict and the card keeps only its measured stretch.
type VacuumPrediction struct {
	// LastsUntilReset is true (reaches reset), false (runs out first), or nil
	// when the evidence cannot decide.
	LastsUntilReset *bool
	// ExhaustionAtMS is the predicted instant the window empties; meaningful only
	// when LastsUntilReset is false.
	ExhaustionAtMS *int64
	// HasVerdict is true when a prediction actually judged this window.
	HasVerdict bool
}

// VacuumCard is one card's contribution to a class's timeline. A card whose
// provider class is unclassified is never passed here; the caller puts it in the
// unclassified bucket instead.
type VacuumCard struct {
	AuthIndex string
	Class     Class

	// Window is the single whole-card window that binds this card; nil when the
	// card publishes no whole-card window.
	Window *VacuumWindow
	// Prediction is the quota prediction for that window.
	Prediction VacuumPrediction
	// Status is the newest reading's freshness.
	Status VacuumWindowStatus
	// StaleDays is how long the newest reading has been silent; read only for a
	// stale card's sentence.
	StaleDays int
	// ObservedAtMS is when the newest reading was taken. A measured top counts
	// from here, so a card that ran out yesterday is drawn out from yesterday.
	ObservedAtMS int64

	IsDisabled bool
	// IsExpired marks a subscription past its expiry; it carries no usable quota
	// and stays out of the class verdict.
	IsExpired bool
	// CooldownUntilMS is when a cooling card recovers, nil when it is not cooling
	// or the recovery instant could not be read. A cooldown with no recovery
	// instant is not guessed at.
	CooldownUntilMS *int64
}

// VacuumSample is one instant's "how many cards can serve" figure.
type VacuumSample struct {
	AtMS  int64
	Count int
}

// VacuumLaneSegment is one stretch of a card's line. Label carries a formatted
// reset instant when the stretch ends at one; the page supplies the word.
type VacuumLaneSegment struct {
	FromMS int64
	ToMS   int64
	Kind   VacuumSegmentKind
	Label  string
}

// VacuumLane is one card's row on the timeline.
type VacuumLane struct {
	AuthIndex string
	State     VacuumLaneState
	// Reason is empty for a plain lane and names the fact behind a special one.
	Reason   string
	Segments []VacuumLaneSegment
	// Shape, EndsPastAxis and MinWidthMS let the renderer scale the row.
	Shape        VacuumWindowShape
	EndsPastAxis bool
	MinWidthMS   int64
}

// VacuumSpan is a stretch of no quota with the evidence behind it. It is the
// shared unit of the gap arithmetic: card rows, gaps and covers are all built
// from these.
type VacuumSpan struct {
	FromMS   int64
	ToMS     int64
	Evidence EvidenceKind
	Kind     VacuumSegmentKind
}

// VacuumCountPair is the "n 张里 m 张" figure: n cards in the class, m topped for
// the given evidence kind.
type VacuumCountPair struct {
	N int
	M int
}

// VacuumTopped is the class's topped totals, measured and estimated separately.
type VacuumTopped struct {
	Measured  VacuumCountPair
	Estimated VacuumCountPair
}

// VacuumClass is one class's timeline.
//
// Gaps hold only stretches nothing covers. A planning gap that labour still has
// quota for is reported in LaborCovers, not as a gap (5.11, AC-44). Topped counts
// topped cards even when the class is covered, so "N 张里 M 张" is written
// whenever a card is stuck (AC-56).
type VacuumClass struct {
	Class     Class
	CardCount int
	Lanes     []VacuumLane
	// Usable counts, over the axis, how many cards can serve at each instant the
	// count changes: a step line, not a sample per card.
	Usable []VacuumSample
	// Gaps are uncovered stretches. Labour's own gaps live here too.
	Gaps []VacuumSpan
	// LaborCovers are planning gaps labour's remaining quota covers.
	LaborCovers []VacuumSpan

	Topped VacuumTopped

	// StaleCount is how many cards are excluded for stale readings; StaleDays is
	// how long the stalest has been silent.
	StaleCount int
	StaleDays  int
	// ReadingsAbsent is true when every card is stale or unreadable, so the class
	// carries no verdict and the page writes "读数断了" (AC-37).
	ReadingsAbsent bool
	// DaysToAccumulate is how many more days a card needs before a prediction can
	// speak; the page appends "再攒 N 天" (AC-38).
	DaysToAccumulate int
	// HasPartialStaleness is true when some, not all, cards are stale; a drawn
	// gap then means "at least" this wide.
	HasPartialStaleness bool
	// HasStuckCard is true when a counted card is out somewhere ahead, even if
	// another covers it. It decides the lending-only action.
	HasStuckCard bool
	// Actions are the buttons the block offers: "stagger" and "lending" for an
	// uncoverable gap, "lending" alone for a covered class, none otherwise.
	Actions []string
}

// VacuumInput is everything the timeline reads.
//
// NowMS is the clock. RangeDays is 7 or 30 (5.11). The axis starts at the
// midnight before today and runs RangeDays forward, so "today" sits one day in.
type VacuumInput struct {
	NowMS     int64
	RangeDays int
	Cards     []VacuumCard
	// DaysToAccumulate reports, per auth index, how many days a prediction still
	// needs. A class takes the largest among the cards it could not judge.
	DaysToAccumulate map[string]int
}

// VacuumClassOrder fixes the block order: planning first, labour second.
var VacuumClassOrder = []Class{ClassPrimary, ClassLabor}

// ComputeVacuum builds the timeline for both classes. The result always carries
// a primary and a labour block, in that order, even when one is empty, so the
// page renders a stable shape.
func ComputeVacuum(input VacuumInput) []VacuumClass {
	rangeDays := input.RangeDays
	if rangeDays <= 0 {
		rangeDays = 7
	}
	startMS := vacuumStartOfYesterday(input.NowMS)
	endMS := startMS + int64(rangeDays)*dayMillis()
	nowMS := clampToAxis(input.NowMS, startMS, endMS)

	byClass := map[Class][]VacuumCard{}
	for _, card := range input.Cards {
		if card.Class != ClassPrimary && card.Class != ClassLabor {
			continue
		}
		byClass[card.Class] = append(byClass[card.Class], card)
	}

	resolved := map[Class][]cardResolution{}
	for _, class := range VacuumClassOrder {
		cards := byClass[class]
		rows := make([]cardResolution, len(cards))
		for i, card := range cards {
			rows[i] = resolveVacuumCard(card, startMS, endMS, nowMS)
		}
		resolved[class] = rows
	}

	result := make([]VacuumClass, 0, len(VacuumClassOrder))
	for _, class := range VacuumClassOrder {
		cards := byClass[class]
		rows := resolved[class]
		block := assembleVacuumClass(class, cards, rows, startMS, endMS, nowMS, input.DaysToAccumulate)
		if class == ClassPrimary {
			block.Gaps, block.LaborCovers = splitPlanningGapsForLabour(block.Gaps, resolved[ClassLabor])
		}
		block.Actions = vacuumActions(block)
		result = append(result, block)
	}
	return result
}

// dayMillis is the axis unit, named so date arithmetic reads as days.
func dayMillis() int64 { return 24 * hourMS }

// vacuumStartOfYesterday returns the UTC midnight at the start of yesterday. The
// page's "today" line uses the same boundary, so the whole previous day is
// visible before the future range.
func vacuumStartOfYesterday(nowMS int64) int64 {
	day := dayMillis()
	today := nowMS - ((nowMS%day)+day)%day
	return today - day
}

// cardResolution is one card resolved onto the axis.
type cardResolution struct {
	// isCounted is false for cards kept out of the verdict: stale, expired, or
	// without a usable window.
	isCounted bool
	// out is the card's stretches of no quota, sorted and merged.
	out  []VacuumSpan
	lane VacuumLane
	// toppedM / toppedE are the topped flags for the two evidence kinds.
	toppedM bool
	toppedE bool
	// predictionUnknown marks a card whose prediction had no verdict.
	predictionUnknown bool
}

// resolveVacuumCard turns one card's facts into its lane and its out-stretches.
// Cards are grouped by class first, so a class's stale/expired bookkeeping is
// simply a pass over these rows.
func resolveVacuumCard(card VacuumCard, startMS, endMS, nowMS int64) cardResolution {
	if isVacuumStale(card) {
		return cardResolution{lane: VacuumLane{AuthIndex: card.AuthIndex, State: VacuumLaneStale}}
	}
	if card.IsExpired {
		return cardResolution{lane: VacuumLane{AuthIndex: card.AuthIndex, State: VacuumLaneStale, Reason: VacuumReasonExpired}}
	}
	if card.Window == nil || !card.Window.HasReading {
		return cardResolution{lane: VacuumLane{AuthIndex: card.AuthIndex, State: VacuumLaneOK, Reason: VacuumReasonNoWindow}}
	}

	window := card.Window
	shape, endsPastAxis := vacuumWindowShape(window, endMS)
	resolved := cardResolution{
		isCounted: true,
		lane: VacuumLane{
			AuthIndex:    card.AuthIndex,
			Shape:        shape,
			EndsPastAxis: endsPastAxis,
			MinWidthMS:   vacuumMinWidth(shape),
		},
	}

	// Disabled: out from now until the window resets. Tying it to the reset keeps
	// the line honest: the window does hand quota back, so the card is not gone
	// forever, only until then. Disabled is its own reason for having no quota
	// (AC-35), not a top, so it is not counted toward "used up" (AC-56).
	if card.IsDisabled {
		resolved.out = appendSpan(resolved.out, VacuumSpan{
			FromMS: nowMS, ToMS: vacuumOutEnd(window, nowMS, endMS),
			Evidence: EvidenceMeasured, Kind: VacuumSegmentExhausted,
		})
		resolved.lane.Reason = VacuumReasonDisabled
		resolved.finish(startMS, endMS, window)
		return resolved
	}

	// A rolling window has no fixed cycle: it is drawn only once it is spent, and
	// then without an end (AC-37).
	if window.IsRolling {
		resolved.lane.State = VacuumLaneRolling
		if window.IsAtCap {
			resolved.out = appendSpan(resolved.out, VacuumSpan{
				FromMS: nowMS, ToMS: endMS,
				Evidence: EvidenceMeasured, Kind: VacuumSegmentRolling,
			})
			resolved.toppedM = true
		}
		resolved.lane.Segments = vacuumSegments(startMS, endMS, resolved.out, window, shape)
		return resolved
	}

	// Measured top: from the reading, or from now when the reading predates the
	// axis, to the reset. A spent window is already the whole story, so it is
	// drawn and returned here: letting a prediction also add a stretch would
	// merge an estimate into a measured fact and mislabel it (AC-34).
	if window.IsAtCap {
		from := nowMS
		if card.ObservedAtMS > startMS && card.ObservedAtMS < nowMS {
			from = card.ObservedAtMS
		}
		resolved.out = appendSpan(resolved.out, VacuumSpan{
			FromMS: from, ToMS: vacuumOutEnd(window, from, endMS),
			Evidence: EvidenceMeasured, Kind: VacuumSegmentExhausted,
		})
		resolved.toppedM = true
		resolved.finish(startMS, endMS, window)
		return resolved
	}

	// Cooling with a readable recovery instant: out from now until it recovers.
	if card.CooldownUntilMS != nil {
		to := clampToAxis(*card.CooldownUntilMS, startMS, endMS)
		if to > nowMS {
			resolved.out = appendSpan(resolved.out, VacuumSpan{
				FromMS: nowMS, ToMS: to,
				Evidence: EvidenceMeasured, Kind: VacuumSegmentExhausted,
			})
			resolved.lane.Reason = VacuumReasonCooling
		}
	}

	// Estimated top, only when the reset is precise enough to bound it (AC-38).
	switch {
	case predictionSaysExhausted(card) && window.ResetImprecise:
		resolved.lane.Reason = VacuumReasonResetImprecise
	case predictionSaysExhausted(card):
		from := clampToAxis(derefMS(card.Prediction.ExhaustionAtMS, nowMS), startMS, endMS)
		if from < nowMS {
			from = nowMS
		}
		to := vacuumOutEnd(window, from, endMS)
		if to > from {
			resolved.out = appendSpan(resolved.out, VacuumSpan{
				FromMS: from, ToMS: to,
				Evidence: EvidenceEstimated, Kind: VacuumSegmentExhaustedEstimated,
			})
			resolved.toppedE = true
		}
	case !predictionHasVerdict(card):
		resolved.predictionUnknown = true
		if resolved.lane.Reason == "" {
			resolved.lane.Reason = VacuumReasonPredictionUnknown
		}
	}

	resolved.finish(startMS, endMS, window)
	return resolved
}

// finish sets the lane state and segments from the out-stretches.
func (r *cardResolution) finish(startMS, endMS int64, window *VacuumWindow) {
	if r.lane.State != VacuumLaneRolling {
		r.lane.State = vacuumLaneState(r.out, window)
	}
	r.lane.Segments = vacuumSegments(startMS, endMS, r.out, window, r.lane.Shape)
}

// vacuumLaneState picks the single state a row carries: measured wins over
// estimated because a measured stretch is a fact.
func vacuumLaneState(out []VacuumSpan, window *VacuumWindow) VacuumLaneState {
	measured, estimated := false, false
	for _, span := range out {
		if span.Evidence == EvidenceEstimated {
			estimated = true
		} else {
			measured = true
		}
	}
	switch {
	case measured:
		return VacuumLaneExhausted
	case estimated:
		return VacuumLaneEstimated
	case window != nil && window.IsRolling:
		return VacuumLaneRolling
	default:
		return VacuumLaneOK
	}
}

// vacuumSegments partitions the axis into available and out stretches, labelling
// an out stretch that ends at the reset.
func vacuumSegments(startMS, endMS int64, out []VacuumSpan, window *VacuumWindow, shape VacuumWindowShape) []VacuumLaneSegment {
	segments := make([]VacuumLaneSegment, 0, len(out)*2+1)
	cursor := startMS
	for _, span := range out {
		from := clampToAxis(span.FromMS, startMS, endMS)
		to := clampToAxis(span.ToMS, startMS, endMS)
		if to <= from {
			continue
		}
		if from > cursor {
			segments = append(segments, VacuumLaneSegment{FromMS: cursor, ToMS: from, Kind: VacuumSegmentAvailable})
		}
		label := ""
		if window != nil && window.ResetAtMS != nil && span.ToMS >= *window.ResetAtMS {
			label = vacuumLabelFor(*window.ResetAtMS, shape)
		}
		segments = append(segments, VacuumLaneSegment{FromMS: from, ToMS: to, Kind: span.Kind, Label: label})
		cursor = to
	}
	if cursor < endMS {
		segments = append(segments, VacuumLaneSegment{FromMS: cursor, ToMS: endMS, Kind: VacuumSegmentAvailable})
	}
	return segments
}

// vacuumWindowShape decides the drawing scale of a window. A five-hour window is
// narrow and labelled by hour; a monthly one is labelled by date and flagged
// when its reset falls past the right edge (AC-36).
func vacuumWindowShape(window *VacuumWindow, endMS int64) (VacuumWindowShape, bool) {
	if window == nil {
		return VacuumShapeStandard, false
	}
	if window.IsRolling {
		return VacuumShapeStandard, false
	}
	if window.PeriodMS > 0 && window.PeriodMS <= 6*hourMS {
		return VacuumShapeNarrow, false
	}
	if window.PeriodMS >= 28*dayMillis() {
		ends := window.ResetAtMS != nil && *window.ResetAtMS > endMS
		return VacuumShapeMonthly, ends
	}
	return VacuumShapeStandard, false
}

// vacuumMinWidth is the drawing floor for a window's shape.
func vacuumMinWidth(shape VacuumWindowShape) int64 {
	if shape == VacuumShapeNarrow {
		return VacuumNarrowMinWidthMS
	}
	return 0
}

// vacuumOutEnd is where an out stretch stops: the reset when it is ahead and
// inside the axis, otherwise the right edge.
func vacuumOutEnd(window *VacuumWindow, fromMS, endMS int64) int64 {
	if window.ResetAtMS != nil {
		reset := *window.ResetAtMS
		if reset > fromMS {
			return clampToAxis(reset, fromMS, endMS)
		}
	}
	return endMS
}

// vacuumLabelFor formats a reset instant for its window's scale. The fallback is
// UTC so the pure function stays deterministic; the console may format in the
// operator's timezone from the raw instants.
func vacuumLabelFor(atMS int64, shape VacuumWindowShape) string {
	at := time.UnixMilli(atMS).UTC()
	switch shape {
	case VacuumShapeNarrow:
		return at.Format("15:04")
	case VacuumShapeMonthly:
		return at.Format("01-02")
	default:
		return at.Format("01-02 15:04")
	}
}

// assembleVacuumClass builds one class block from its resolved cards.
func assembleVacuumClass(class Class, cards []VacuumCard, rows []cardResolution, startMS, endMS, nowMS int64, daysToAccumulate map[string]int) VacuumClass {
	block := VacuumClass{Class: class, CardCount: len(cards), Lanes: make([]VacuumLane, 0, len(rows))}
	counted := 0
	stale := 0
	for i, row := range rows {
		block.Lanes = append(block.Lanes, row.lane)
		if row.isCounted {
			counted++
		}
		if isVacuumStale(cards[i]) {
			stale++
			if cards[i].StaleDays > block.StaleDays {
				block.StaleDays = cards[i].StaleDays
			}
		}
		if row.isCounted && len(row.out) > 0 {
			block.HasStuckCard = true
		}
	}
	block.StaleCount = stale
	block.ReadingsAbsent = len(cards) > 0 && stale == len(cards)
	block.HasPartialStaleness = stale > 0 && !block.ReadingsAbsent
	block.Topped = vacuumTopped(cards, rows)

	if block.ReadingsAbsent {
		return block
	}
	block.DaysToAccumulate = classDaysToAccumulate(rows, daysToAccumulate)
	if counted == 0 {
		// Every card is expired or without a window: nothing to cover, and
		// nothing to claim as a gap since no quota is being judged.
		block.HasStuckCard = false
		return block
	}

	block.Usable = vacuumUsableTimeline(rows, counted, startMS, endMS)
	block.Gaps = clampSpansToAxis(intersectOutSpans(rows), startMS, endMS)
	return block
}

// vacuumTopped counts cards that are topped: measured tops in the measured pair,
// estimated-only cards in the estimated pair. A card counts in at most one.
func vacuumTopped(cards []VacuumCard, rows []cardResolution) VacuumTopped {
	topped := VacuumTopped{
		Measured:  VacuumCountPair{N: len(cards)},
		Estimated: VacuumCountPair{N: len(cards)},
	}
	for i, row := range rows {
		if isVacuumStale(cards[i]) || cards[i].IsExpired {
			continue
		}
		switch {
		case row.toppedM:
			topped.Measured.M++
		case row.toppedE:
			topped.Estimated.M++
		}
	}
	return topped
}

// vacuumActions decides which buttons a class offers (AC-39).
func vacuumActions(block VacuumClass) []string {
	if len(block.Gaps) > 0 {
		return []string{"stagger", "lending"}
	}
	if block.HasStuckCard {
		return []string{"lending"}
	}
	return nil
}

// vacuumUsableTimeline records the usable count at each instant it changes.
func vacuumUsableTimeline(rows []cardResolution, counted int, startMS, endMS int64) []VacuumSample {
	boundaries := map[int64]bool{startMS: true}
	for _, row := range rows {
		if !row.isCounted {
			continue
		}
		for _, span := range row.out {
			if span.FromMS > startMS && span.FromMS < endMS {
				boundaries[span.FromMS] = true
			}
			if span.ToMS > startMS && span.ToMS < endMS {
				boundaries[span.ToMS] = true
			}
		}
	}
	instants := make([]int64, 0, len(boundaries))
	for at := range boundaries {
		instants = append(instants, at)
	}
	sort.Slice(instants, func(i, j int) bool { return instants[i] < instants[j] })

	samples := make([]VacuumSample, 0, len(instants))
	for _, at := range instants {
		out := 0
		for _, row := range rows {
			if row.isCounted && cardIsOutAt(row, at) {
				out++
			}
		}
		samples = append(samples, VacuumSample{AtMS: at, Count: counted - out})
	}
	return samples
}

// cardIsOutAt reports whether a card is out at an instant. A span's left edge is
// inside it and its right edge is not, so a reset returns quota at once.
func cardIsOutAt(row cardResolution, atMS int64) bool {
	for _, span := range row.out {
		if atMS >= span.FromMS && atMS < span.ToMS {
			return true
		}
	}
	return false
}

// intersectOutSpans returns the stretches during which every counted card is
// out, by intersecting their out-unions. An empty class has no gap.
func intersectOutSpans(rows []cardResolution) []VacuumSpan {
	var accumulated []VacuumSpan
	started := false
	for _, row := range rows {
		if !row.isCounted {
			continue
		}
		if !started {
			// Copy the first card's spans: intersectSpans builds a new slice, but
			// the single-card case returns the row's own slice unwrapped, and a
			// clamp downstream must not edit a card's own stretch.
			accumulated = append([]VacuumSpan(nil), row.out...)
			started = true
			continue
		}
		accumulated = intersectSpans(accumulated, row.out)
		if len(accumulated) == 0 {
			return nil
		}
	}
	return accumulated
}

// clampSpansToAxis keeps every gap inside the drawn range. A gap that began
// before yesterday is trimmed to the left edge; one still running at the edge is
// trimmed to the right. The vacuum does not rebuild gaps that already ended
// before the range, but an ongoing one that started inside it is kept whole.
func clampSpansToAxis(spans []VacuumSpan, startMS, endMS int64) []VacuumSpan {
	clamped := make([]VacuumSpan, 0, len(spans))
	for _, span := range spans {
		from := maxInt64(span.FromMS, startMS)
		to := minInt64(span.ToMS, endMS)
		if to <= from {
			continue
		}
		span.FromMS = from
		span.ToMS = to
		clamped = append(clamped, span)
	}
	if len(clamped) == 0 {
		return nil
	}
	return clamped
}

// splitPlanningGapsForLabour turns a planning gap into a cover wherever labour
// still has a card with quota, and keeps the rest as a gap. The direction is one
// way only: labour's own gaps never become covers (AC-44).
func splitPlanningGapsForLabour(planningGaps []VacuumSpan, labourRows []cardResolution) ([]VacuumSpan, []VacuumSpan) {
	if len(planningGaps) == 0 {
		return nil, nil
	}
	hasCounted := false
	for _, row := range labourRows {
		if row.isCounted {
			hasCounted = true
			break
		}
	}
	// Without a counted labour card there is nothing to cover with.
	if !hasCounted {
		return planningGaps, nil
	}
	// Labour still has quota wherever at least one of its cards does, so labour
	// as a whole is out only where every counted card is out: the intersection
	// of their out-stretches, the same rule the class gaps use. A union would
	// treat one card's outage as the whole class being out and turn a covered
	// stretch into a false gap (AC-44).
	labourOut := intersectOutSpans(labourRows)

	var gaps, covers []VacuumSpan
	for _, gap := range planningGaps {
		cursor := gap.FromMS
		for _, out := range labourOut {
			if out.ToMS <= cursor || out.FromMS >= gap.ToMS {
				continue
			}
			// Labour has quota from the cursor to where it next goes out: this
			// stretch is covered.
			if out.FromMS > cursor {
				covers = append(covers, VacuumSpan{FromMS: cursor, ToMS: minInt64(out.FromMS, gap.ToMS), Evidence: gap.Evidence, Kind: gap.Kind})
			}
			// Labour is out across the overlap: this part stays a gap.
			overlapFrom := maxInt64(cursor, out.FromMS)
			overlapTo := minInt64(gap.ToMS, out.ToMS)
			if overlapTo > overlapFrom {
				gaps = append(gaps, VacuumSpan{FromMS: overlapFrom, ToMS: overlapTo, Evidence: gap.Evidence, Kind: gap.Kind})
			}
			cursor = maxInt64(cursor, out.ToMS)
			if cursor >= gap.ToMS {
				break
			}
		}
		// Labour has quota from the cursor to the gap's end: labour covers it.
		if cursor < gap.ToMS {
			covers = append(covers, VacuumSpan{FromMS: cursor, ToMS: gap.ToMS, Evidence: gap.Evidence, Kind: gap.Kind})
		}
	}
	if len(gaps) == 0 {
		gaps = nil
	}
	if len(covers) == 0 {
		covers = nil
	}
	return gaps, covers
}

// classDaysToAccumulate takes the largest accumulate count among the cards a
// prediction could not judge: the class waits for its slowest card (D3, AC-38).
func classDaysToAccumulate(rows []cardResolution, perCard map[string]int) int {
	worst := 0
	for _, row := range rows {
		if !row.predictionUnknown {
			continue
		}
		if days := perCard[row.lane.AuthIndex]; days > worst {
			worst = days
		}
	}
	return worst
}

// predictionHasVerdict reports whether a prediction judged this card.
func predictionHasVerdict(card VacuumCard) bool {
	return card.Prediction.HasVerdict && card.Prediction.LastsUntilReset != nil
}

// predictionSaysExhausted reports a verdict that the window runs out first.
func predictionSaysExhausted(card VacuumCard) bool {
	return predictionHasVerdict(card) && !*card.Prediction.LastsUntilReset
}

// derefMS returns the pointer's value, or a fallback for nil.
func derefMS(value *int64, fallback int64) int64 {
	if value == nil {
		return fallback
	}
	return *value
}

// isVacuumStale reports whether the newest reading is too old to judge.
func isVacuumStale(card VacuumCard) bool {
	return card.Status == VacuumStatusStale || card.Status == VacuumStatusReadError
}

// clampToAxis keeps an instant inside the drawn range.
func clampToAxis(at, startMS, endMS int64) int64 {
	if at < startMS {
		return startMS
	}
	if at > endMS {
		return endMS
	}
	return at
}

// appendSpan adds a span, then merges touching spans. A merged stretch is
// estimated if any part of it is: an estimate never hides behind a measured line
// (AC-34).
func appendSpan(spans []VacuumSpan, add VacuumSpan) []VacuumSpan {
	if add.ToMS <= add.FromMS {
		return spans
	}
	return mergeSpans(append(spans, add))
}

// mergeSpans sorts and unions touching or overlapping spans.
func mergeSpans(spans []VacuumSpan) []VacuumSpan {
	if len(spans) == 0 {
		return nil
	}
	sorted := make([]VacuumSpan, len(spans))
	copy(sorted, spans)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].FromMS != sorted[j].FromMS {
			return sorted[i].FromMS < sorted[j].FromMS
		}
		return sorted[i].ToMS < sorted[j].ToMS
	})
	merged := make([]VacuumSpan, 0, len(sorted))
	for _, span := range sorted {
		if len(merged) == 0 {
			merged = append(merged, span)
			continue
		}
		last := &merged[len(merged)-1]
		if span.FromMS <= last.ToMS {
			if span.ToMS > last.ToMS {
				last.ToMS = span.ToMS
			}
			if span.Evidence == EvidenceEstimated || last.Evidence == EvidenceEstimated {
				last.Evidence = EvidenceEstimated
				last.Kind = VacuumSegmentExhaustedEstimated
			}
			continue
		}
		merged = append(merged, span)
	}
	return merged
}

// intersectSpans returns the stretches present in both lists. A stretch is
// estimated when either contributor is.
func intersectSpans(a, b []VacuumSpan) []VacuumSpan {
	result := make([]VacuumSpan, 0, len(a)+len(b))
	for _, left := range a {
		for _, right := range b {
			from := maxInt64(left.FromMS, right.FromMS)
			to := minInt64(left.ToMS, right.ToMS)
			if to <= from {
				continue
			}
			evidence := EvidenceMeasured
			kind := VacuumSegmentExhausted
			if left.Evidence == EvidenceEstimated || right.Evidence == EvidenceEstimated {
				evidence = EvidenceEstimated
				kind = VacuumSegmentExhaustedEstimated
			}
			result = append(result, VacuumSpan{FromMS: from, ToMS: to, Evidence: evidence, Kind: kind})
		}
	}
	return mergeSpans(result)
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
