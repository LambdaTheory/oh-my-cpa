package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

// These tests pin the read side's contract, not its layout: the cross-class
// subscription arithmetic P8 owns, the wire field set (a hand-written allowlist
// with no credential material), the empty state when no reading exists, the
// header summary's fallback, and the promise that a read never reaches the
// gateway.

// ---- cross-class subscription: one grant split, not counted twice ----------

// One subscription whose cards sit one-per-class must produce a single Share
// naming both classes, so Allocate splits the one grant. The PRD 5.14 example:
// quota 100, each class needs 60 - labour takes 60 (closed), planning gets the
// remaining 40 (gap 20), and the two shares never sum to more than 100.
func TestSubscriptionAdviceSharesCountCrossClassSubscriptionOnce(t *testing.T) {
	cards := []assemblyCard{
		{rosterCard: rosterCard{AuthIndex: "card-primary", Provider: "codex"}, class: advice.ClassPrimary},
		{rosterCard: rosterCard{AuthIndex: "card-labor", Provider: "commandcode"}, class: advice.ClassLabor},
	}
	grant := 100.0
	price := 100.0
	subByID := map[string]advice.SubscriptionRecord{
		"sub-cross": {
			ID:                 "sub-cross",
			PriceUSD:           &price,
			GrantAmount:        &grant,
			GrantUnit:          "usd",
			GrantPeriodHours:   720,
			BillingPeriodHours: 720,
			QualityFactor:      1,
		},
	}
	links := map[string]string{
		"card-primary": "sub-cross",
		"card-labor":   "sub-cross",
	}
	byClass := map[advice.Class][]assemblyCard{
		advice.ClassPrimary: cards[:1],
		advice.ClassLabor:   cards[1:],
	}

	shares := subscriptionShares(byClass, subByID, links)
	if len(shares) != 1 {
		t.Fatalf("cross-class subscription produced %d shares, want 1: %+v", len(shares), shares)
	}
	share := shares[0]
	if share.GrantRaw != 100 {
		t.Fatalf("grant = %v, want the subscription's 100 once", share.GrantRaw)
	}
	if !hasClass(share.Classes, advice.ClassPrimary) || !hasClass(share.Classes, advice.ClassLabor) {
		t.Fatalf("share classes = %v, want both primary and labor on one pool", share.Classes)
	}

	allocation := advice.Allocate(advice.AllocateInput{
		Subscriptions: shares,
		Demand: map[advice.Class]advice.ClassDemand{
			advice.ClassPrimary: {NeedRaw: 60, Factor: 1},
			advice.ClassLabor:   {NeedRaw: 60, Factor: 1},
		},
		LaborCanCover: true,
	})
	if allocation.Labor.Share.Raw != 60 {
		t.Fatalf("labour share = %v, want 60 (closed)", allocation.Labor.Share.Raw)
	}
	if allocation.Primary.Share.Raw != 40 {
		t.Fatalf("planning share = %v, want the remaining 40", allocation.Primary.Share.Raw)
	}
	if allocation.Labor.Share.Raw+allocation.Primary.Share.Raw > share.GrantRaw {
		t.Fatalf("shares sum to %v, more than the one grant %v - counted twice",
			allocation.Labor.Share.Raw+allocation.Primary.Share.Raw, share.GrantRaw)
	}
	if gap := advice.Shortfall(advice.Fold(60, 1), allocation.Primary.Share); gap.Weighted != 20 {
		t.Fatalf("planning gap = %v, want 20", gap.Weighted)
	}
	if gap := advice.Shortfall(advice.Fold(60, 1), allocation.Labor.Share); gap.Weighted != 0 {
		t.Fatalf("labour gap = %v, want 0 (closed)", gap.Weighted)
	}
}

func hasClass(classes []advice.Class, want advice.Class) bool {
	for _, class := range classes {
		if class == want {
			return true
		}
	}
	return false
}

// ---- usage folding -------------------------------------------------------

func TestSubscriptionAdviceCyclesFromUsageDropsPartialBucket(t *testing.T) {
	const bucketMS = int64(24 * 60 * 60 * 1000)
	now := bucketMS * 10
	points := []usageCyclePoint{
		{AuthIndex: "a", StartMS: bucketMS * 7, TotalTokens: 100},
		{AuthIndex: "a", StartMS: bucketMS * 8, TotalTokens: 50},
		{AuthIndex: "a", StartMS: bucketMS * 8, TotalTokens: 50},  // same bucket, summed
		{AuthIndex: "a", StartMS: bucketMS * 9, TotalTokens: 999}, // ends exactly at now: complete
		{AuthIndex: "a", StartMS: now, TotalTokens: 123},          // has not elapsed yet
	}
	cycles := cyclesFromUsage(points, bucketMS, now)
	if len(cycles) != 3 {
		t.Fatalf("cycles = %d, want 3 complete buckets: %+v", len(cycles), cycles)
	}
	for _, cycle := range cycles {
		if cycle.FromMS == now {
			t.Fatalf("a bucket starting at now was counted as complete")
		}
	}
	if cycles[1].Amount != 100 {
		t.Fatalf("bucket 8 amount = %v, want 100 (50+50)", cycles[1].Amount)
	}
}

// ---- no upstream request on a read (AC-29) -------------------------------

// The read handlers must never reach the gateway. The fixture fails the test if
// it is dialled; every read is then called over a real authenticated router, so
// any upstream call becomes a test failure rather than a silent extra request.
func TestSubscriptionAdviceReadsMakeNoUpstreamRequest(t *testing.T) {
	client, baseURL, _ := startDashboardTestServer(t, func(writer http.ResponseWriter, request *http.Request) {
		t.Errorf("subscription advice read reached the gateway: %s %s", request.Method, request.URL.Path)
		http.Error(writer, "must not be called", http.StatusTeapot)
	})
	for _, path := range []string{
		"/omc/api/v1/management/subscription-advice",
		"/omc/api/v1/management/subscription-advice/vacuum",
		"/omc/api/v1/management/subscription-advice/catalog",
		"/omc/api/v1/management/subscription-advice/summary",
	} {
		response, err := client.Get(baseURL + path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", path, response.StatusCode)
		}
	}
}

// ---- empty state (AC-23) -------------------------------------------------

func TestSubscriptionAdviceReadingsAbsentIsAnEmptyState(t *testing.T) {
	handler, _ := adviceWriteTestServer(t)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/management/subscription-advice", nil)
	handler.getSubscriptionAdvice(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "readings_absent" {
		t.Fatalf("empty advice answered %v, want code readings_absent", body)
	}
	if _, present := body["classes"]; present {
		t.Fatalf("the empty state must not carry a class list: %v", body)
	}
}

// ---- summary (AC-53) -----------------------------------------------------

// A handler with no database cannot read the count; the header falls back to the
// bare label, which the summary expresses as unreadable rather than a 500.
func TestSubscriptionAdviceSummaryUnreadableOnFailure(t *testing.T) {
	handler := &Handler{}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/management/subscription-advice/summary", nil)
	handler.getSubscriptionAdviceSummary(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("summary status = %d, want 200", recorder.Code)
	}
	var body adviceSummaryResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Unreadable || body.NeedsTopUpClasses != 0 {
		t.Fatalf("summary = %+v, want unreadable with no count", body)
	}
}

// ---- catalog view keeps official source + check date ---------------------

func TestSubscriptionAdviceCatalogViewCarriesSourceAndDate(t *testing.T) {
	handler, _ := adviceWriteTestServer(t)
	putAdvice(t, handler.putSubscriptionAdviceCatalog,
		`{"entries":[{"provider":"claude","plan_id":"pro","plan_name_override":"Pro (team)","ownership":"company","price_status":"unset"}]}`)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/management/subscription-advice/catalog", nil)
	handler.getSubscriptionAdviceCatalog(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	var body adviceCatalogResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var claude *adviceCatalogDTO
	for index := range body.Entries {
		if body.Entries[index].Provider == "claude" && body.Entries[index].PlanID == "pro" {
			claude = &body.Entries[index]
		}
	}
	if claude == nil {
		t.Fatal("claude/pro missing from the catalog view")
	}
	if claude.OfficialSourceURL == "" || claude.OfficialCheckedOn != advice.OfficialCheckedOn {
		t.Fatalf("catalog row lost its source/date: url=%q checked=%q", claude.OfficialSourceURL, claude.OfficialCheckedOn)
	}
	if claude.PlanName != "Pro (team)" {
		t.Fatalf("plan name = %q, want the operator's override", claude.PlanName)
	}
}

// ---- main read wire shape (allowlist, empty vs populated) ----------------

// A roster with a primary card but no observation still answers the empty state;
// the test pins that a credential-bearing field never appears in the body.
func TestSubscriptionAdviceMainResponseAllowlist(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	seedAdviceRoster(t, repo, "auth-codex-01", "codex")

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/management/subscription-advice", nil)
	handler.getSubscriptionAdvice(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v body=%s", err, recorder.Body.String())
	}
	for _, forbidden := range []string{"source_file", "email", "token", "endpoint", "base_url", "api_key"} {
		if _, present := body[forbidden]; present {
			t.Fatalf("main response leaks %q", forbidden)
		}
	}
	if _, isAbsent := body["code"]; isAbsent {
		// No reading yet: the empty state is the right answer and carries no
		// class list. That shape is pinned by the readings_absent test.
		return
	}
	for _, required := range []string{"generated_at_ms", "coverage_days", "window_days", "classes", "unclassified", "not_in_advice", "alerts", "settings_summary"} {
		if _, present := body[required]; !present {
			t.Fatalf("main response missing required field %q", required)
		}
	}
}

// seedAdviceRoster puts one credential into the discovered roster so a class can
// exist. It needs no gateway: the row is written straight into OMC's table.
func seedAdviceRoster(t *testing.T, repo *repository.Repository, authIndex, provider string) {
	t.Helper()
	now := time.Now().UTC()
	// The discovered-resource row has a foreign key to its instance, which the
	// write-only harness does not create.
	if err := repo.UpsertInstance(context.Background(), domain.CPAInstance{
		ID:                      defaultInstanceID(),
		Name:                    "test",
		BaseURL:                 "http://127.0.0.1:0",
		ManagementKeyCiphertext: []byte("ciphertext"),
		ManagementKeyNonce:      []byte("nonce"),
		CreatedAt:               now,
		UpdatedAt:               now,
	}); err != nil {
		t.Fatal(err)
	}
	resources := []domain.DiscoveredResource{{
		InstanceID:      defaultInstanceID(),
		ResourceKey:     "auth-file:" + authIndex,
		CPAResourceType: "auth-file",
		CPAAuthIndex:    authIndex,
		CPAResourceName: authIndex,
		CPADriver:       provider,
		Status:          domain.ResourceStatusUnclaimed,
		LastSeenAt:      now,
		CreatedAt:       now,
		UpdatedAt:       now,
		Details:         domain.ResourceDetails{Models: []string{"gpt-5"}},
	}}
	if _, err := repo.UpsertDiscoveredResources(context.Background(), defaultInstanceID(), resources, now, false); err != nil {
		t.Fatal(err)
	}
}

// ---- R-1: the coverage bar is a full partition of the vacuum timeline -------

func TestSubscriptionAdviceCoverageSpansCoverAllThreeKinds(t *testing.T) {
	vacuum := advice.VacuumClass{
		Class:       advice.ClassPrimary,
		Lanes:       []advice.VacuumLane{{AuthIndex: "card-a", Segments: []advice.VacuumLaneSegment{{FromMS: 0, ToMS: 1000, Kind: advice.VacuumSegmentAvailable}}}},
		Gaps:        []advice.VacuumSpan{{FromMS: 300, ToMS: 400, Evidence: advice.EvidenceMeasured, Kind: advice.VacuumSegmentExhausted}},
		LaborCovers: []advice.VacuumSpan{{FromMS: 600, ToMS: 700, Evidence: advice.EvidenceEstimated, Kind: advice.VacuumSegmentExhaustedEstimated}},
	}
	primary := coverageSpans(vacuum, true)
	want := []adviceSpanDTO{
		{FromMS: 0, ToMS: 300, Kind: "covered"},
		{FromMS: 300, ToMS: 400, Kind: "gap", Evidence: "measured"},
		{FromMS: 400, ToMS: 600, Kind: "covered"},
		{FromMS: 600, ToMS: 700, Kind: "labor_covers", Evidence: "estimated"},
		{FromMS: 700, ToMS: 1000, Kind: "covered"},
	}
	if len(primary) != len(want) {
		t.Fatalf("primary spans = %+v, want %d spans covering the whole axis", primary, len(want))
	}
	for i, span := range primary {
		if span.FromMS != want[i].FromMS || span.ToMS != want[i].ToMS || span.Kind != want[i].Kind {
			t.Fatalf("primary span %d = %+v, want %+v", i, span, want[i])
		}
	}

	// Labour never draws labor_covers: its own gaps stay gaps and the covered
	// stretches that remain are just covered.
	laborVacuum := vacuum
	laborVacuum.Class = advice.ClassLabor
	labor := coverageSpans(laborVacuum, false)
	for _, span := range labor {
		if span.Kind == "labor_covers" {
			t.Fatalf("labour coverage carried a labor_covers span: %+v", labor)
		}
	}
}

func TestSubscriptionAdviceCoverageSpansClosedClassDrawsCovered(t *testing.T) {
	vacuum := advice.VacuumClass{
		Class: advice.ClassPrimary,
		Lanes: []advice.VacuumLane{{AuthIndex: "card-a", Segments: []advice.VacuumLaneSegment{{FromMS: 10, ToMS: 20, Kind: advice.VacuumSegmentAvailable}}}},
	}
	spans := coverageSpans(vacuum, true)
	if len(spans) != 1 || spans[0].Kind != "covered" || spans[0].FromMS != 10 || spans[0].ToMS != 20 {
		t.Fatalf("closed class coverage = %+v, want one covered span [10,20)", spans)
	}
}

// ---- R-3: a class's demand sums its cards, then folds the class total ------

func TestSubscriptionAdviceClassCyclesSumAcrossCards(t *testing.T) {
	day := int64(24 * 60 * 60 * 1000)
	makeCard := func(auth string, amounts ...float64) assemblyCard {
		card := assemblyCard{rosterCard: rosterCard{AuthIndex: auth, Provider: "codex"}, class: advice.ClassPrimary}
		for i, amount := range amounts {
			start := int64(i) * day
			card.cycles = append(card.cycles, advice.CycleUsage{FromMS: start, ToMS: start + day, Amount: amount})
		}
		return card
	}
	// Two primary cards, each 100/day over the same two days: the class uses
	// 200/day, so its demand must read 200, not 100 (PRD 5.14, AC-54).
	cards := []assemblyCard{
		makeCard("card-a", 100, 100),
		makeCard("card-b", 100, 100),
	}
	classCycles := classCyclesOf(cards)
	if len(classCycles) != 2 {
		t.Fatalf("class cycles = %+v, want one summed cycle per day", classCycles)
	}
	for _, cycle := range classCycles {
		if cycle.Amount != 200 {
			t.Fatalf("class cycle amount = %v, want 200 (two cards of 100)", cycle.Amount)
		}
	}
	demand := advice.ComputeDemand(advice.DemandInput{Cycles: classCycles, ClassPeriodHours: 24, NextPeriodFactor: 1})
	if demand.Need != 200 {
		t.Fatalf("class demand = %v, want 200/day for two 100/day cards", demand.Need)
	}
}

// ---- R-5: the class quality factor folds need, held and gap together -------

func TestSubscriptionAdviceQualityFactorScalesNeedHeldGap(t *testing.T) {
	day := int64(24 * 60 * 60 * 1000)
	now := int64(100 * day)

	assemble := func(factor float64) classState {
		grant := 100.0
		price := 100.0
		subByID := map[string]advice.SubscriptionRecord{
			"sub-a": {ID: "sub-a", PriceUSD: &price, GrantAmount: &grant, GrantUnit: "usd",
				GrantPeriodHours: 24, BillingPeriodHours: 24, QualityFactor: factor},
		}
		links := map[string]string{"card-a": "sub-a"}
		reset := now + 10*day
		used := 0.0
		card := assemblyCard{
			rosterCard:   rosterCard{AuthIndex: "card-a", Provider: "codex", Models: []string{"gpt-5"}},
			class:        advice.ClassPrimary,
			observations: []adviceObservation{{WindowKind: "day", WindowMinutes: 1440, UsedPercent: used, ResetAtMS: &reset, ObservedAtMS: now - 60*60*1000}},
			cycles: []advice.CycleUsage{
				{FromMS: 0, ToMS: day, Amount: 120},
				{FromMS: day, ToMS: 2 * day, Amount: 120},
			},
		}
		states, _, _ := assembleAdvice(now, adviceWindowDays, []assemblyCard{card}, subByID, links, 1, nil)
		for _, state := range states {
			if state.class == advice.ClassPrimary {
				return state
			}
		}
		t.Fatal("primary class missing from the assembled states")
		return classState{}
	}

	one := assemble(1)
	third := assemble(0.3)

	if !almostEqual(one.needWeighted, 120) || !almostEqual(one.heldWeighted, 100) || !almostEqual(one.verdict.Gap.Weighted, 20) {
		t.Fatalf("factor 1 need/held/gap = %v/%v/%v, want 120/100/20", one.needWeighted, one.heldWeighted, one.verdict.Gap.Weighted)
	}
	if !almostEqual(third.needWeighted, 36) || !almostEqual(third.heldWeighted, 30) || !almostEqual(third.verdict.Gap.Weighted, 6) {
		t.Fatalf("factor 0.3 need/held/gap = %v/%v/%v, want 36/30/6 (same scale as need)", third.needWeighted, third.heldWeighted, third.verdict.Gap.Weighted)
	}
	if one.verdict.IsClosed != third.verdict.IsClosed {
		t.Fatalf("closed conclusion changed with the factor: factor1=%v factor0.3=%v", one.verdict.IsClosed, third.verdict.IsClosed)
	}
}

func almostEqual(a, b float64) bool {
	const epsilon = 1e-9
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff < epsilon
}

// ---- R-4: a class with no card still renders its cell ----------------------

func TestSubscriptionAdviceEmptyClassRendersNoCard(t *testing.T) {
	labor := assemblyCard{rosterCard: rosterCard{AuthIndex: "card-lab", Provider: "commandcode", Models: []string{"gpt-5"}}, class: advice.ClassLabor}
	states, _, _ := assembleAdvice(int64(100)*adviceBucketMS, adviceWindowDays, []assemblyCard{labor}, map[string]advice.SubscriptionRecord{}, map[string]string{}, 1, nil)
	if len(states) != 2 {
		t.Fatalf("states = %d, want both classes present (planning then labour)", len(states))
	}
	if states[0].class != advice.ClassPrimary || states[1].class != advice.ClassLabor {
		t.Fatalf("class order = %s,%s, want primary then labor", states[0].class, states[1].class)
	}
	primary := states[0]
	if primary.verdict.State != advice.StateUnknown {
		t.Fatalf("empty class state = %s, want unknown", primary.verdict.State)
	}
	if !hasReason(primary.verdict.Reasons, advice.ReasonNoCard) {
		t.Fatalf("empty class reasons = %v, want no_card", primary.verdict.Reasons)
	}
	if primary.cardCount != 0 || len(primary.providers) != 0 {
		t.Fatalf("empty class card_count=%d providers=%v, want 0 and none", primary.cardCount, primary.providers)
	}
}

func hasReason(reasons []string, want string) bool {
	for _, reason := range reasons {
		if reason == want {
			return true
		}
	}
	return false
}

// ---- R-2: coverage_days is the span of usable readings, not a cycle count ---

func TestSubscriptionAdviceCoverageDaysEarliestReadingToNow(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	now := time.Now().UTC()
	nowMS := now.UnixMilli()
	handler.nowFn = func() time.Time { return now }
	seedAdviceRoster(t, repo, "card-a", "codex")

	// Ten days of daily readings, the earliest exactly ten days back.
	insertAdviceObservations(t, repo, "card-a", nowMS-10*adviceBucketMS, nowMS)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/management/subscription-advice", nil)
	handler.getSubscriptionAdvice(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	var body adviceMainResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v body=%s", err, recorder.Body.String())
	}
	if body.CoverageDays == nil {
		t.Fatalf("coverage_days is null with ten days of readings: %s", recorder.Body.String())
	}
	if *body.CoverageDays != 10 {
		t.Fatalf("coverage_days = %d, want 10 (earliest reading to now)", *body.CoverageDays)
	}
}

// ---- R-7: range_days=30 spans thirty days on the vacuum axis ---------------

func TestSubscriptionAdviceVacuumRangeDaysThirty(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	now := time.Now().UTC()
	nowMS := now.UnixMilli()
	handler.nowFn = func() time.Time { return now }
	seedAdviceRoster(t, repo, "card-a", "codex")
	insertAdviceObservations(t, repo, "card-a", nowMS-adviceBucketMS, nowMS)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/management/subscription-advice/vacuum?range_days=30", nil)
	handler.getSubscriptionAdviceVacuum(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	var body adviceVacuumResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v body=%s", err, recorder.Body.String())
	}
	if body.WindowDays != 30 {
		t.Fatalf("window_days = %d, want 30", body.WindowDays)
	}
	var primary *adviceVacuumClass
	for i := range body.Classes {
		if body.Classes[i].Class == "primary" {
			primary = &body.Classes[i]
		}
	}
	if primary == nil || len(primary.Lanes) == 0 {
		t.Fatalf("primary class has no lanes: %+v", body.Classes)
	}
	// The axis starts at yesterday's midnight; a 30-day horizon must reach about
	// thirty days past that, so the latest lane instant cannot be the 7-day edge.
	var axisEnd int64
	for _, lane := range primary.Lanes {
		for _, segment := range lane.Segments {
			if segment.ToMS > axisEnd {
				axisEnd = segment.ToMS
			}
		}
	}
	wantEnd := body.TodayMS + 29*adviceBucketMS
	if axisEnd != wantEnd {
		t.Fatalf("vacuum axis ends at %d, want %d (today + 29d for range_days=30)", axisEnd, wantEnd)
	}
	// No gap means every class timeline still spans the full horizon; the seven
	// day edge (today + 6d) would be a shorter end.
	if axisEnd <= body.TodayMS+6*adviceBucketMS {
		t.Fatalf("vacuum axis ends at %d, still the seven-day edge", axisEnd)
	}
}

// insertAdviceObservations writes daily standard passive readings from fromMS up
// to and including toMS, so the coverage span has a known earliest instant.
func insertAdviceObservations(t *testing.T, repo *repository.Repository, authIndex string, fromMS, toMS int64) {
	t.Helper()
	stepMS := int64(adviceBucketMS)
	rows := 0
	for base := fromMS; base <= toMS; base += stepMS {
		if _, err := repo.SQL().ExecContext(context.Background(), `
			INSERT INTO quota_observations (
				auth_index, provider, window_kind, scope, model, window_minutes,
				used_percent, reset_at_ms, status, observed_at_ms, event_key, created_at_ms, source)
			VALUES (?, ?, ?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?)`,
			authIndex, "codex", "day", quota.ObservationScopeStandard, "", 1440,
			10.0, "", base, fmt.Sprintf("evt-%s-%d", authIndex, base), base, quota.ObservationSourcePassive,
		); err != nil {
			t.Fatalf("insert observation: %v", err)
		}
		rows++
		if rows > 4000 {
			break
		}
	}
}

// ---- R-6: a failed read answers the last successful result, not a blank ----

func TestSubscriptionAdviceSnapshotFallsBackOnFailure(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	now := time.Now().UTC()
	nowMS := now.UnixMilli()
	handler.nowFn = func() time.Time { return now }
	seedAdviceRoster(t, repo, "card-a", "codex")
	insertAdviceObservations(t, repo, "card-a", nowMS-adviceBucketMS, nowMS)

	first := httptest.NewRecorder()
	handler.getSubscriptionAdvice(first, httptest.NewRequest(http.MethodGet, "/api/v1/management/subscription-advice", nil))
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d body %s", first.Code, first.Body.String())
	}
	var firstBody adviceMainResponse
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatalf("decode first: %v body=%s", err, first.Body.String())
	}
	if firstBody.GeneratedAtMS != nowMS {
		t.Fatalf("first generated_at_ms = %d, want %d", firstBody.GeneratedAtMS, nowMS)
	}

	// Break every later read so the next build cannot succeed, and move the clock
	// forward: a rebuilt state would carry a new timestamp, so a matching one
	// proves the answer is the snapshot, not a fresh read.
	if err := repo.SQL().Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	now = now.Add(2 * time.Hour)

	second := httptest.NewRecorder()
	handler.getSubscriptionAdvice(second, httptest.NewRequest(http.MethodGet, "/api/v1/management/subscription-advice", nil))
	if second.Code != http.StatusOK {
		t.Fatalf("second status = %d, want 200 with the snapshot (AC-23), body %s", second.Code, second.Body.String())
	}
	var secondBody adviceMainResponse
	if err := json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatalf("decode second: %v body=%s", err, second.Body.String())
	}
	if secondBody.GeneratedAtMS != firstBody.GeneratedAtMS {
		t.Fatalf("fallback generated_at_ms = %d, want the snapshot's %d", secondBody.GeneratedAtMS, firstBody.GeneratedAtMS)
	}
	if len(secondBody.Classes) != 2 {
		t.Fatalf("fallback classes = %d, want the snapshot's two cells", len(secondBody.Classes))
	}
}
