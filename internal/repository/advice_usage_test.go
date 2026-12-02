package repository

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
)

// These reads are the raw material P3's pure functions consume. The claims to
// pin are narrower than the calculations: the right rows are selected, the class
// classification is enforced, the window is exactly the caller's, and a card
// with no reading is distinguishable from a card reading zero.

func insertAdviceUsageEvent(t *testing.T, repo *Repository, eventKey, authIndex, provider, model string,
	atMS, outputTokens, latencyMS, failed, generate, failStatus int64) {
	t.Helper()
	_, err := repo.SQL().Exec(`
		INSERT INTO usage_events (
			instance_id, event_key, api_group_key, provider, auth_type, model, model_alias,
			auth_index, timestamp_ms, failed, generate, latency_ms, input_tokens, output_tokens,
			total_tokens, cost_nanos, pricing_status, fail_status_code, created_at_ms)
		VALUES ('default', ?, 'group', ?, 'oauth', ?, '', ?, ?, ?, ?, ?, 0, ?, ?, 100,
			'priced', ?, 0)`,
		eventKey, provider, model, authIndex, atMS, failed, generate, latencyMS, outputTokens,
		outputTokens, failStatus)
	if err != nil {
		t.Fatal(err)
	}
}

func insertAdviceObservation(t *testing.T, repo *Repository, authIndex, provider, kind string,
	windowMinutes int, usedPercent float64, resetAt *int64, observedAtMS int64, eventKey string) {
	t.Helper()
	_, err := repo.SQL().Exec(`
		INSERT INTO quota_observations (
			auth_index, provider, window_kind, window_minutes, used_percent, reset_at_ms,
			status, observed_at_ms, event_key, created_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, 'ok', ?, ?, 0)`,
		authIndex, provider, kind, windowMinutes, usedPercent, resetAt, observedAtMS, eventKey)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAdviceUsageEmptyReadsAreNotErrors(t *testing.T) {
	ctx := context.Background()
	repo := usageTestRepository(t)
	baseMS := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

	points, err := repo.QueryAdviceUsage(ctx, AdviceUsageQuery{
		InstanceID: "default", Class: advice.ClassPrimary,
		Credentials: []string{"codex-1"}, FromMS: baseMS, ToMS: baseMS + DayBucketMS - 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if points == nil || len(points) != 0 {
		t.Fatalf("no rows read as %#v, want an empty non-nil slice", points)
	}

	samples, err := repo.QueryAdviceTPSSamples(ctx, AdviceTPSSampleQuery{
		Class: advice.ClassPrimary, Credentials: []string{"codex-1"},
		FromMS: baseMS, ToMS: baseMS + DayBucketMS - 1,
	})
	if err != nil || samples == nil || len(samples) != 0 {
		t.Fatalf("no TPS rows = %#v (err %v), want empty", samples, err)
	}

	// A named credential with no rows still gets an evidence entry: the caller
	// must be able to tell "this card had no reading" from "this card was not
	// asked about", and the observed flags stay false rather than becoming false
	// evidence.
	evidence, err := repo.QueryAdviceCardEvidence(ctx, AdviceCardEvidenceQuery{
		Class: advice.ClassPrimary, Credentials: []string{"codex-1"},
		FromMS: baseMS, ToMS: baseMS + DayBucketMS - 1, NowMS: baseMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	card, ok := evidence["codex-1"]
	if !ok {
		t.Fatal("a named credential with no rows lost its evidence entry")
	}
	if len(card.Observations) != 0 || card.NewestObservedAtMS != 0 || card.Attempts != 0 {
		t.Fatalf("empty card evidence = %+v, want zero material", card)
	}
	if card.IsCooldownObserved {
		// The caller did not report the error push as connected, so an empty
		// cooldown set says nothing about this card.
		t.Fatal("cooldown observed without the error push reported")
	}
	if card.IsDisabledObserved || card.IsPriorityObserved {
		t.Fatal("a card with no local disable or priority row must report both unobserved")
	}

	empty, err := repo.QueryAdviceCardEvidence(ctx, AdviceCardEvidenceQuery{Class: advice.ClassPrimary})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("no credentials = %#v (err %v), want an empty map", empty, err)
	}
}

func TestAdviceUsageAggregatesByCardModelAndBucket(t *testing.T) {
	ctx := context.Background()
	repo := usageTestRepository(t)
	day0 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

	insertAdviceUsageEvent(t, repo, "e1", "codex-1", "codex", "gpt-5", day0+time.Hour.Milliseconds(), 100, 1000, 0, 1, 0)
	insertAdviceUsageEvent(t, repo, "e2", "codex-1", "codex", "gpt-5", day0+2*time.Hour.Milliseconds(), 200, 2000, 0, 1, 0)
	insertAdviceUsageEvent(t, repo, "e3", "codex-1", "codex", "gpt-5", day0+DayBucketMS+time.Hour.Milliseconds(), 400, 4000, 0, 1, 0)
	insertAdviceUsageEvent(t, repo, "e4", "codex-1", "codex", "gpt-6", day0+time.Hour.Milliseconds(), 50, 500, 0, 1, 0)

	points, err := repo.QueryAdviceUsage(ctx, AdviceUsageQuery{
		InstanceID: "default", Class: advice.ClassPrimary, Credentials: []string{"codex-1", "codex-1"},
		FromMS: day0, ToMS: day0 + 2*DayBucketMS - 1, BucketMS: DayBucketMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Three groups: day 0 gpt-5 (2 requests), day 0 gpt-6 (1), day 1 gpt-5 (1).
	if len(points) != 3 {
		t.Fatalf("points = %d %+v, want 3", len(points), points)
	}
	if points[0].AuthIndex != "codex-1" || points[0].Model != "gpt-5" || points[0].StartMS != day0 ||
		points[0].Requests != 2 || points[0].OutputTokens != 300 || points[0].TotalTokens != 300 || points[0].CostNanos != 200 {
		t.Fatalf("day 0 gpt-5 point = %+v", points[0])
	}
	if points[1].Model != "gpt-6" || points[1].Requests != 1 || points[1].OutputTokens != 50 {
		t.Fatalf("day 0 gpt-6 point = %+v", points[1])
	}
	if points[2].StartMS != day0+DayBucketMS || points[2].Requests != 1 || points[2].OutputTokens != 400 {
		t.Fatalf("day 1 point = %+v", points[2])
	}

	// The window is the caller's, inclusive at both ends: a record just outside
	// it is not slipped in by an alignment step.
	clipped, err := repo.QueryAdviceUsage(ctx, AdviceUsageQuery{
		InstanceID: "default", Class: advice.ClassPrimary, Credentials: []string{"codex-1"},
		FromMS: day0, ToMS: day0 + DayBucketMS - 1, BucketMS: DayBucketMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range clipped {
		if point.StartMS >= day0+DayBucketMS {
			t.Fatalf("window leaked a later bucket: %+v", point)
		}
	}
}

func TestAdviceUsageKeepsUnclassifiedProviderOutOfAClass(t *testing.T) {
	ctx := context.Background()
	repo := usageTestRepository(t)
	baseMS := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

	insertAdviceUsageEvent(t, repo, "codex", "codex-1", "codex", "gpt-5", baseMS+1000, 100, 1000, 0, 1, 0)
	insertAdviceUsageEvent(t, repo, "claude", "claude-1", "anthropic", "claude-4", baseMS+2000, 200, 1000, 0, 1, 0)
	// A plugin provider is not in the classification table. Its credential was
	// named in the query, but it must contribute nothing to either class.
	insertAdviceUsageEvent(t, repo, "plugin-1", "plugin-1", "some-plugin", "mystery", baseMS+3000, 900, 1000, 0, 1, 0)
	insertAdviceUsageEvent(t, repo, "plugin-2", "plugin-1", "some-plugin", "mystery", baseMS+4000, 900, 1000, 0, 1, 0)

	credentials := []string{"codex-1", "claude-1", "plugin-1"}
	points, err := repo.QueryAdviceUsage(ctx, AdviceUsageQuery{
		InstanceID: "default", Class: advice.ClassPrimary, Credentials: credentials,
		FromMS: baseMS, ToMS: baseMS + DayBucketMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for _, point := range points {
		if point.AuthIndex == "plugin-1" {
			t.Fatalf("an unclassified provider's usage reached the class: %+v", point)
		}
		total += point.Requests
	}
	if total != 2 {
		t.Fatalf("primary requests = %d, want the codex and claude rows only (2)", total)
	}

	samples, err := repo.QueryAdviceTPSSamples(ctx, AdviceTPSSampleQuery{
		Class: advice.ClassPrimary, Credentials: credentials, FromMS: baseMS, ToMS: baseMS + DayBucketMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 {
		t.Fatalf("TPS samples = %d, want 2 without the plugin rows", len(samples))
	}
	for _, sample := range samples {
		if sample.AuthIndex == "plugin-1" {
			t.Fatalf("an unclassified provider's request reached TPS: %+v", sample)
		}
	}

	evidence, err := repo.QueryAdviceCardEvidence(ctx, AdviceCardEvidenceQuery{
		Class: advice.ClassPrimary, Credentials: credentials, FromMS: baseMS, ToMS: baseMS + DayBucketMS, NowMS: baseMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := evidence["plugin-1"].Attempts; got != 0 {
		t.Fatalf("plugin attempts counted into the class = %d, want 0", got)
	}
	if got := evidence["codex-1"].Attempts; got != 1 {
		t.Fatalf("codex attempts = %d, want 1", got)
	}
	if got := evidence["claude-1"].Attempts; got != 1 {
		t.Fatalf("anthropic alias attempts = %d, want 1", got)
	}
}

func TestAdviceTPSSamplesKeepTheFlagsTheFilterNeeds(t *testing.T) {
	ctx := context.Background()
	repo := usageTestRepository(t)
	baseMS := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

	for index := 0; index < 20; index++ {
		insertAdviceUsageEvent(t, repo, "ok-"+strconv.Itoa(index), "codex-1", "codex", "gpt-5",
			baseMS+int64(index)*1000, 100, 1000, 0, 1, 0)
	}
	insertAdviceUsageEvent(t, repo, "failed", "codex-1", "codex", "gpt-5", baseMS+500, 10, 10000, 1, 1, 429)
	insertAdviceUsageEvent(t, repo, "warmup", "codex-1", "codex", "gpt-5", baseMS+600, 10, 10000, 0, 0, 0)
	insertAdviceUsageEvent(t, repo, "empty", "codex-1", "codex", "gpt-5", baseMS+700, 0, 10000, 0, 1, 0)

	samples, err := repo.QueryAdviceTPSSamples(ctx, AdviceTPSSampleQuery{
		Class: advice.ClassPrimary, Credentials: []string{"codex-1"}, FromMS: baseMS, ToMS: baseMS + DayBucketMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 23 {
		t.Fatalf("samples = %d, want every request row (23)", len(samples))
	}
	candidates := make([]advice.TPSCandidate, 0, len(samples))
	for _, sample := range samples {
		candidates = append(candidates, advice.TPSCandidate{
			TPSKey: advice.TPSKey{AuthIndex: sample.AuthIndex, Model: sample.Model},
			RequestSample: advice.RequestSample{
				OutputTokens: sample.OutputTokens, DurationMS: sample.DurationMS,
				IsFailed: sample.IsFailed, IsWarmup: sample.IsWarmup,
			},
		})
	}
	rows := advice.SummarizeTPS(candidates)
	if len(rows) != 1 {
		t.Fatalf("TPS rows = %+v, want one (model, card) row", rows)
	}
	if rows[0].Samples != 20 || !rows[0].IsShown {
		t.Fatalf("usable samples = %d shown=%v, want the 20 unfiltered requests", rows[0].Samples, rows[0].IsShown)
	}
	if got := rows[0].TPS; got < 99.999 || got > 100.001 {
		t.Fatalf("TPS = %v, want 100 tokens/s from the usable rows alone", got)
	}
}

func TestAdviceCardEvidenceCollectsLowUseFlags(t *testing.T) {
	ctx := context.Background()
	repo := usageTestRepository(t)
	baseMS := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	nowMS := baseMS + 2*DayBucketMS

	reset := nowMS + DayBucketMS
	insertAdviceObservation(t, repo, "codex-1", "codex", "weekly", 168*60, 100, &reset, baseMS+DayBucketMS, "o1")
	insertAdviceObservation(t, repo, "codex-1", "codex", "weekly", 168*60, 5, &reset, baseMS+2*DayBucketMS, "o2")

	for index := 0; index < 6; index++ {
		failed, status := int64(0), int64(0)
		switch index {
		case 2, 3:
			failed, status = 1, 429
		case 4:
			failed, status = 1, 500
		case 5:
			// A failure recorded before status codes were kept. It counts as a
			// failure but must not invent an "other" class.
			failed, status = 1, 0
		}
		insertAdviceUsageEvent(t, repo, "attempt-"+strconv.Itoa(index), "codex-1", "codex", "gpt-5",
			baseMS+int64(index)*1000, 100, 1000, failed, 1, status)
	}

	if _, err := repo.SQL().Exec(`
		INSERT INTO error_events (instance_id, event_key, auth_index, quota_exceeded, next_recover_at_ms, timestamp_ms, created_at_ms)
		VALUES ('default', 'cooldown', 'codex-1', 1, ?, ?, 0)`, nowMS+time.Hour.Milliseconds(), nowMS); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SQL().Exec(`
		INSERT INTO quota_lending_priority_baseline (auth_index, name, provider, priority, source, batch_id, updated_at_ms)
		VALUES ('codex-1', 'n', 'codex', 7, 'manual', 'b', 0)`); err != nil {
		t.Fatal(err)
	}
	insertAdviceDiscoveredCredential(t, repo, "codex-1", `{"disabled":true}`, "ready", nowMS)
	// An automation row that disagrees with the discovery record pins which one
	// the read trusts: the state OMC rewrites on its next sweep is not the flag.
	if _, err := repo.SQL().Exec(`
		INSERT INTO account_automation_accounts (auth_index, provider, name, is_adopted, is_enabled, state)
		VALUES ('codex-1', 'codex', 'n', 1, 1, 'monitoring')`); err != nil {
		t.Fatal(err)
	}

	evidence, err := repo.QueryAdviceCardEvidence(ctx, AdviceCardEvidenceQuery{
		Class: advice.ClassPrimary, Credentials: []string{"codex-1", "codex-2"},
		FromMS: baseMS, ToMS: nowMS, NowMS: nowMS, ErrorsPushConnected: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	card := evidence["codex-1"]
	if len(card.Observations) != 2 || card.Observations[0].UsedPercent != 100 || card.Observations[1].UsedPercent != 5 {
		t.Fatalf("observations = %+v, want oldest-first 100 then 5", card.Observations)
	}
	if card.NewestObservedAtMS != baseMS+2*DayBucketMS {
		t.Fatalf("newest observation = %d", card.NewestObservedAtMS)
	}
	if card.Attempts != 6 || card.FailedAttempts != 4 || card.Successes != 2 {
		t.Fatalf("attempts=%d failed=%d successes=%d, want 6/4/2", card.Attempts, card.FailedAttempts, card.Successes)
	}
	if card.StatusClasses["429"] != 2 || card.StatusClasses["5xx"] != 1 {
		t.Fatalf("status classes = %+v, want 429:2 and 5xx:1", card.StatusClasses)
	}
	if _, invented := card.StatusClasses["other"]; invented {
		t.Fatalf("a failure with no recorded status was labelled other: %+v", card.StatusClasses)
	}
	if !card.IsCooling || !card.IsCooldownObserved {
		t.Fatalf("cooldown = cooling %v observed %v, want true/true", card.IsCooling, card.IsCooldownObserved)
	}
	if !card.IsDisabledObserved || !card.IsDisabled {
		t.Fatalf("disable = observed %v disabled %v, want true/true", card.IsDisabledObserved, card.IsDisabled)
	}
	if !card.IsPriorityObserved || card.Priority != 7 {
		t.Fatalf("priority = observed %v value %d, want true/7", card.IsPriorityObserved, card.Priority)
	}

	unadopted := evidence["codex-2"]
	if unadopted.IsDisabledObserved || unadopted.IsPriorityObserved || unadopted.NewestObservedAtMS != 0 {
		t.Fatalf("unadopted card = %+v, want every optional source unobserved", unadopted)
	}
}

func TestAdviceCardEvidenceSeparatesStaleFromMissing(t *testing.T) {
	ctx := context.Background()
	repo := usageTestRepository(t)
	baseMS := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	fromMS := baseMS + 5*DayBucketMS
	toMS := fromMS + 2*DayBucketMS

	// The fresh card read an hour before the window ends. The stale card's only
	// reading predates the window, so it has no reading inside it at all. Both
	// are requested; only the fresh one may carry a timestamp.
	insertAdviceObservation(t, repo, "codex-fresh", "codex", "weekly", 168*60, 12, nil, toMS-time.Hour.Milliseconds(), "fresh")
	insertAdviceObservation(t, repo, "codex-stale", "codex", "weekly", 168*60, 4, nil, baseMS, "stale")

	evidence, err := repo.QueryAdviceCardEvidence(ctx, AdviceCardEvidenceQuery{
		Class: advice.ClassPrimary, Credentials: []string{"codex-fresh", "codex-stale"},
		FromMS: fromMS, ToMS: toMS, NowMS: toMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := evidence["codex-fresh"].NewestObservedAtMS; got != toMS-time.Hour.Milliseconds() {
		t.Fatalf("fresh newest reading = %d", got)
	}
	if got := evidence["codex-stale"].NewestObservedAtMS; got != 0 {
		t.Fatalf("stale card reports a reading inside the window: %d", got)
	}
	if len(evidence["codex-stale"].Observations) != 0 {
		t.Fatalf("stale card observations leaked into the window: %+v", evidence["codex-stale"].Observations)
	}
}

func insertAdviceDiscoveredCredential(t *testing.T, repo *Repository, authIndex, detailsJSON, status string, lastSeenAt int64) {
	t.Helper()
	_, err := repo.SQL().Exec(`
		INSERT INTO discovered_resources (
			id, instance_id, resource_key, cpa_resource_type, cpa_auth_index,
			cpa_resource_name, cpa_driver, protocol_driver, protocol_display,
			details_json, status, last_seen_at, created_at, updated_at)
		VALUES (?, 'default', ?, 'auth-file', ?, 'n', 'codex', 'openai', 'Codex',
			?, ?, ?, 0, 0)`,
		"res-"+authIndex, "key-"+authIndex, authIndex, detailsJSON, status, lastSeenAt)
	if err != nil {
		t.Fatal(err)
	}
}

// A credential disabled in CPA, with no automation row at all, must read as
// disabled: PRD 5.15 takes the flag from the discovery record. Reading the
// automation state instead reported "unobserved" for this card, so the judgement
// fell through to a later cause.
func TestAdviceCardEvidenceReadsDisabledFromDiscovery(t *testing.T) {
	ctx := context.Background()
	repo := usageTestRepository(t)
	baseMS := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

	insertAdviceDiscoveredCredential(t, repo, "codex-off", `{"disabled":true}`, "ready", baseMS)
	insertAdviceDiscoveredCredential(t, repo, "codex-on", `{"disabled":false}`, "ready", baseMS)

	evidence, err := repo.QueryAdviceCardEvidence(ctx, AdviceCardEvidenceQuery{
		Class:       advice.ClassPrimary,
		Credentials: []string{"codex-off", "codex-on", "codex-unknown"},
		FromMS:      baseMS, ToMS: baseMS + DayBucketMS, NowMS: baseMS + DayBucketMS,
	})
	if err != nil {
		t.Fatal(err)
	}
	if off := evidence["codex-off"]; !off.IsDisabledObserved || !off.IsDisabled {
		t.Fatalf("disabled credential = observed %v disabled %v, want true/true", off.IsDisabledObserved, off.IsDisabled)
	}
	if on := evidence["codex-on"]; !on.IsDisabledObserved || on.IsDisabled {
		t.Fatalf("enabled credential = observed %v disabled %v, want true/false", on.IsDisabledObserved, on.IsDisabled)
	}
	if unknown := evidence["codex-unknown"]; unknown.IsDisabledObserved {
		t.Fatalf("credential with no discovery row read as observed")
	}
}

// The error push only delivers while the gateway's errors channel is connected.
// Until the caller says it was, the reader must not claim the cooldown was
// observed, or a card cooling with the push down gets a later cause instead of
// "undetermined".
func TestAdviceCardEvidenceCooldownNeedsLiveErrorsPush(t *testing.T) {
	ctx := context.Background()
	repo := usageTestRepository(t)
	baseMS := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	nowMS := baseMS + 2*DayBucketMS

	if _, err := repo.SQL().Exec(`
		INSERT INTO error_events (instance_id, event_key, auth_index, quota_exceeded, next_recover_at_ms, timestamp_ms, created_at_ms)
		VALUES ('default', 'cooldown', 'codex-1', 1, ?, ?, 0)`, nowMS+time.Hour.Milliseconds(), nowMS); err != nil {
		t.Fatal(err)
	}

	query := AdviceCardEvidenceQuery{
		Class: advice.ClassPrimary, Credentials: []string{"codex-1"},
		FromMS: baseMS, ToMS: nowMS, NowMS: nowMS,
	}
	evidence, err := repo.QueryAdviceCardEvidence(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	card := evidence["codex-1"]
	if card.IsCooldownObserved || card.IsCooling {
		t.Fatalf("cooldown = observed %v cooling %v with the push down, want false/false", card.IsCooldownObserved, card.IsCooling)
	}

	// Everything after the cooldown step is readable and points at "not turned
	// to". The push flag alone must decide between that cause and "undetermined".
	later := advice.LowUseEvidence{
		UsePercentAtCycleEnd: []float64{6, 4},
		IsDisabledObserved:   true,
		IsExhaustedObserved:  true,
		IsAttemptObserved:    true,
		Attempts:             10,
		IsPriorityObserved:   true,
		Priority:             1,
		ClassPeerPriority:    9,
		ClassPeerSuccesses:   100,
	}
	control := later
	control.IsCooldownObserved = true
	if judged := advice.AssessLowUse(control); judged.Reason != advice.LowUseReasonNotTurned {
		t.Fatalf("control judgement = %q, want %q", judged.Reason, advice.LowUseReasonNotTurned)
	}
	later.IsCooldownObserved = card.IsCooldownObserved
	later.IsCooling = card.IsCooling
	if judged := advice.AssessLowUse(later); judged.Reason != advice.LowUseReasonUndetermined {
		t.Fatalf("judgement with the push down = %q, want %q", judged.Reason, advice.LowUseReasonUndetermined)
	}

	query.ErrorsPushConnected = true
	evidence, err = repo.QueryAdviceCardEvidence(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	card = evidence["codex-1"]
	if !card.IsCooldownObserved || !card.IsCooling {
		t.Fatalf("cooldown = observed %v cooling %v with the push up, want true/true", card.IsCooldownObserved, card.IsCooling)
	}
	later.IsCooldownObserved = card.IsCooldownObserved
	later.IsCooling = card.IsCooling
	if judged := advice.AssessLowUse(later); judged.Reason != advice.LowUseReasonCooling {
		t.Fatalf("judgement with the push up = %q, want %q", judged.Reason, advice.LowUseReasonCooling)
	}
}
