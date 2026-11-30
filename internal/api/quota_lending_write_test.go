package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

// lendingWriteFixture is the console over a fake gateway whose credential list
// it can rewrite. The real handler, router, engine, adapter and migration all
// run; only CPA is a stand-in, which is what lets the test assert the PATCH body
// the gateway actually receives.
type lendingWriteFixture struct {
	client  *http.Client
	baseURL string
	repo    *repository.Repository
	handler *Handler

	mu         sync.Mutex
	priorities map[string]int
	patches    []map[string]any
	reads      int
	// blockNextRoster makes one roster read wait, so a second apply can be tried
	// while the first holds the pool guard.
	blockNextRoster bool
	rosterEntered   chan struct{}
	rosterRelease   chan struct{}
	// failRosterAfterPatch makes the next N roster reads fail once a PATCH has
	// landed, which models a write whose readback is lost.
	failRosterAfterPatch int
	// hangPatchAfterLanded makes every PATCH wait once this many have landed,
	// which models a card whose request runs past the batch budget.
	hangPatches          bool
	hangPatchAfterLanded int
	// batchTimeout overrides the engine's budget for this fixture.
	batchTimeout time.Duration
	// writeTimeout is the real server's own deadline; zero leaves net/http's.
	writeTimeout time.Duration
}

func startLendingWriteFixture(t *testing.T, enabled bool) *lendingWriteFixture {
	t.Helper()
	return startLendingWriteServerAt(t, &enabled, 0)
}

// startLendingWriteFixtureWith lets one test set up the fixture before the engine
// is built, for the windows that are read at construction time.
func startLendingWriteFixtureWith(t *testing.T, configure func(*lendingWriteFixture)) *lendingWriteFixture {
	t.Helper()
	fixture := &lendingWriteFixture{}
	if configure != nil {
		configure(fixture)
	}
	enabled := true
	return startLendingWriteServerOn(t, fixture, &enabled, 0)
}

// startLendingWriteServerAt wires the real handler, engine, adapter and managed
// service over the fake gateway. deployment is the tristate the application reads
// from OMCPA_LENDING_ENABLED: nil leaves the switch to the stored web setting.
// upgradedFrom > 0 builds the database at that migration first, so an upgrade path
// runs the same router a fresh install does.
func startLendingWriteServerAt(t *testing.T, deployment *bool, upgradedFrom int) *lendingWriteFixture {
	t.Helper()
	fixture := &lendingWriteFixture{priorities: map[string]int{
		"codex-a.json": 0,
		"codex-b.json": 0,
	}}
	return startLendingWriteServerOn(t, fixture, deployment, upgradedFrom)
}

func startLendingWriteServerOn(t *testing.T, fixture *lendingWriteFixture, deployment *bool, upgradedFrom int) *lendingWriteFixture {
	t.Helper()
	if fixture.priorities == nil {
		fixture.priorities = map[string]int{
			"codex-a.json": 0,
			"codex-b.json": 0,
		}
	}
	now := time.UnixMilli(lendingContractNowMS).UTC()
	hook := func(appHandler *Handler) {
		appHandler.nowFn = func() time.Time { return now }
		// The test must not wait the production five seconds to prove a busy
		// console refuses a write.
		appHandler.providerWrites.acquireTimeout = 20 * time.Millisecond
		appHandler.cfg.Lending.Enabled = deployment
		if fixture.batchTimeout > 0 {
			appHandler.cfg.Lending.BatchTimeout = fixture.batchTimeout
		}
		engine := appHandler.BuildLendingEngine()
		appHandler.SetLendingEngine(engine)
		// The master switch is one judgment: the settings table combined with the
		// deployment value. Console write tests go through the same seam as
		// production instead of trusting the engine's flag alone.
		appHandler.SetManaged(managed.New(managed.Deps{
			Store:         appHandler.repo,
			Writer:        appHandler.BuildManagedWriter(engine),
			Advice:        appHandler.LendingAdvice,
			Now:           func() time.Time { return now },
			Location:      func() *time.Location { return time.UTC },
			Enabled:       managed.DeploymentSwitch(deployment),
			EnabledSource: managed.DeploymentSource(deployment),
			LoopAllowed:   deployment == nil || *deployment,
		}))
		fixture.handler = appHandler
	}
	var client *http.Client
	var baseURL string
	var repo *repository.Repository
	if upgradedFrom > 0 {
		client, baseURL, repo = startDashboardTestServerUpgraded(t, upgradedFrom, fixture.serve, hook)
	} else {
		client, baseURL, repo = startDashboardTestServerWithWriteTimeout(t, fixture.writeTimeout, fixture.serve, hook)
	}
	fixture.client = client
	fixture.baseURL = baseURL
	fixture.repo = repo
	seedLendingContractSnapshot(t, repo, "codex-a", 88, lendingContractNowMS+int64(3.9*float64(lendingContractDayMS)))
	seedLendingContractSnapshot(t, repo, "codex-b", 40, lendingContractNowMS+int64(2.2727*float64(lendingContractDayMS)))
	return fixture
}

func (f *lendingWriteFixture) serve(writer http.ResponseWriter, request *http.Request) {
	switch {
	case request.Method == http.MethodGet && request.URL.Path == "/v8/management/credentials":
		f.mu.Lock()
		f.reads++
		blocked := f.blockNextRoster
		entered := f.rosterEntered
		release := f.rosterRelease
		if blocked {
			f.blockNextRoster = false
		}
		fail := f.failRosterAfterPatch > 0 && len(f.patches) > 0
		if fail {
			f.failRosterAfterPatch--
		}
		f.mu.Unlock()
		if blocked {
			close(entered)
			<-release
		}
		if fail {
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		f.mu.Lock()
		first := f.priorities["codex-a.json"]
		second := f.priorities["codex-b.json"]
		f.mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(writer, `{"files":[
			{"id":"file-a","name":"codex-a.json","auth_index":"codex-a","type":"codex","provider":"codex","disabled":false,"runtime_only":false,"priority":%d,"email":"ops@acme-labs.example","models":[{"id":"gpt-5-codex","display_name":"GPT-5 Codex"},{"id":"gpt-5","display_name":"GPT-5"}]},
			{"id":"file-b","name":"codex-b.json","auth_index":"codex-b","type":"codex","provider":"codex","disabled":false,"runtime_only":false,"priority":%d,"models":[{"id":"gpt-5-codex","display_name":"GPT-5 Codex"}]}
		]}`, first, second)
	case request.Method == http.MethodPatch && request.URL.Path == "/v8/management/credentials/fields":
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		// A hanging card waits instead of answering, so the engine's own deadline
		// fires and the card is reported unknown instead of applied.
		if f.hangPatches && len(f.patches) >= f.hangPatchAfterLanded {
			f.mu.Unlock()
			<-request.Context().Done()
			return
		}
		f.patches = append(f.patches, body)
		if name, ok := body["name"].(string); ok {
			if priority, ok := body["priority"].(float64); ok {
				f.priorities[name] = int(priority)
			}
		}
		f.mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{}`))
	default:
		writer.WriteHeader(http.StatusNotFound)
	}
}

func (f *lendingWriteFixture) rosterReads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func (f *lendingWriteFixture) patchBodies() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.patches...)
}

func (f *lendingWriteFixture) do(t *testing.T, method, path, body string) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(method, f.baseURL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Origin", f.baseURL)
	response, err := f.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	return response, []byte(readBody(t, response))
}

// applyBody asks the page's own projection what to write, so the test cannot
// pass with a number the advice never suggested.
func (f *lendingWriteFixture) applyBody(t *testing.T) string {
	t.Helper()
	var overview struct {
		Lending lendingOverviewDTO `json:"lending"`
	}
	getLendingContractJSON(t, f.client, f.baseURL+"/omc/api/v1/management/quota", &overview)
	if len(overview.Lending.Pools) != 1 {
		t.Fatalf("pools = %+v, want the codex pool", overview.Lending.Pools)
	}
	type card struct {
		AuthIndex       string `json:"auth_index"`
		Name            string `json:"name"`
		CurrentPriority *int   `json:"current_priority"`
		TargetPriority  int    `json:"target_priority"`
	}
	cards := []card{}
	for _, row := range overview.Lending.Pools[0].Cards {
		if row.NeedsChange == nil || !*row.NeedsChange || row.SuggestedPriority == nil {
			continue
		}
		cards = append(cards, card{
			AuthIndex:       row.AuthIndex,
			Name:            row.Name,
			CurrentPriority: row.Priority,
			TargetPriority:  *row.SuggestedPriority,
		})
	}
	if len(cards) == 0 {
		t.Fatal("the fixture produced no card that needs a write")
	}
	encoded, err := json.Marshal(map[string]any{"pool_id": "codex:pro", "cards": cards})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// R-5: the batch budget can equal the server's own 30-second write deadline, and
// the engine still has to record and read back after the budget is spent. The
// connection must stay open long enough for the per-card outcome to arrive; a
// client that gets a dead socket instead has no result page at all.
func TestLendingApplySendsTheCardOutcomesWhenTheBatchBudgetRunsOut(t *testing.T) {
	fixture := startLendingWriteFixtureWith(t, func(fixture *lendingWriteFixture) {
		// The fixture's own seed, with b lifted above its -10 suggestion: both
		// cards need a write, b's lands first and a's hangs past the budget.
		fixture.priorities = map[string]int{"codex-a.json": 0, "codex-b.json": 20}
		// Only the first PATCH (b) is served; every later one hangs.
		fixture.hangPatchAfterLanded = 1
		fixture.hangPatches = true
		// Enough for the first card's PATCH and readback, not the second's hang.
		fixture.batchTimeout = 3 * time.Second
		// The server's own deadline is shorter than the batch budget: the old
		// server-wide cut-off is exactly the collision this test pins.
		fixture.writeTimeout = 1 * time.Second
	})
	body := fixture.applyBody(t)

	startedAt := time.Now()
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", body)
	// The engine's own deadline, not the connection's, ends the card in flight.
	if elapsed := time.Since(startedAt); elapsed < fixture.batchTimeout {
		t.Fatalf("the request returned in %v, before the batch budget was spent", elapsed)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply status = %d: %s", response.StatusCode, payload)
	}
	var result lendingApplyResultDTO
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatalf("decode apply: %v", err)
	}
	if result.Result != "partial" || result.ReasonCode != "batch_timeout" {
		t.Fatalf("result = %s/%s, want partial/batch_timeout", result.Result, result.ReasonCode)
	}
	statuses := map[string]string{}
	for _, card := range result.Cards {
		statuses[card.Name] = card.Status
	}
	if len(statuses) != 2 || statuses["codex-b.json"] != "applied" || statuses["codex-a.json"] != "unknown" {
		t.Fatalf("per-card outcomes = %+v, want the whole sheet back", statuses)
	}
}

// The extension is scoped to the batch handlers: a route that runs no batch keeps
// the server's own deadline.
func TestOrdinaryRoutesKeepTheirWriteDeadline(t *testing.T) {
	handler := testHandler(t, "")
	handler.cfg.Lending.BatchTimeout = 2 * time.Minute
	writer := &quotaDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	startedAt := time.Now()
	handler.getLendingSettings(writer, httptest.NewRequest(http.MethodGet, "/api/v1/management/quota/lending/settings", nil))
	if !writer.writeDeadline.IsZero() {
		t.Fatalf("an ordinary route moved the write deadline to %v (in %v); it must stay the server's",
			writer.writeDeadline, writer.writeDeadline.Sub(startedAt))
	}
}

// Extending the deadline does not outlive the client: a request the client
// abandons still returns, and the batch it started is not left writing.
func TestLendingApplyKeepsClientCancellation(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	body := fixture.applyBody(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseRoster := func() { releaseOnce.Do(func() { close(release) }) }
	fixture.blockNextRoster = true
	fixture.rosterEntered = entered
	fixture.rosterRelease = release
	t.Cleanup(releaseRoster)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fixture.baseURL+"/omc/api/v1/management/quota/lending/apply", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", fixture.baseURL)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if response, err := fixture.client.Do(request); err == nil {
			response.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the apply never reached the gateway")
	}
	cancel()
	releaseRoster()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a cancelled apply did not return; the extended deadline outlived the client")
	}
}

func TestLendingApplyWritesOnlyThePriorityField(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	body := fixture.applyBody(t)

	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply status = %d: %s", response.StatusCode, payload)
	}
	var result lendingApplyResultDTO
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatalf("decode apply: %v", err)
	}
	if result.Result != "success" || result.Counts.Applied != 1 {
		t.Fatalf("result = %s counts = %+v, want one applied card", result.Result, result.Counts)
	}
	if result.Cards[0].Status != "applied" || result.Cards[0].NewPriority == nil || *result.Cards[0].NewPriority != -10 {
		t.Fatalf("card = %+v, want applied at -10", result.Cards[0])
	}

	patches := fixture.patchBodies()
	if len(patches) != 1 {
		t.Fatalf("PATCH count = %d, want 1", len(patches))
	}
	if len(patches[0]) != 2 {
		t.Fatalf("PATCH body = %v, want exactly name and priority", patches[0])
	}
	if patches[0]["name"] != "codex-b.json" || patches[0]["priority"] != float64(-10) {
		t.Fatalf("PATCH body = %v, want name/priority of the recomputed card", patches[0])
	}

	adjustmentsResponse, adjustmentsPayload := fixture.do(t, http.MethodGet, "/omc/api/v1/management/quota/lending/adjustments", "")
	if adjustmentsResponse.StatusCode != http.StatusOK {
		t.Fatalf("adjustments status = %d: %s", adjustmentsResponse.StatusCode, adjustmentsPayload)
	}
	var adjustments lendingAdjustmentsDTO
	if err := json.Unmarshal(adjustmentsPayload, &adjustments); err != nil {
		t.Fatal(err)
	}
	if len(adjustments.Items) != 1 {
		t.Fatalf("adjustments = %+v, want one row", adjustments.Items)
	}
	row := adjustments.Items[0]
	// An unset priority is stored as NULL, not as the number zero.
	if row.Action != "write" || row.Result != "success" || row.Source != "manual" ||
		row.OldPriority != nil || row.NewPriority != -10 ||
		row.BatchID != result.BatchID {
		t.Fatalf("adjustment = %+v, want the manual write this batch made", row)
	}
}

func TestLendingApplyRejectsUnlistedFields(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply",
		`{"pool_id":"codex:pro","source":"auto","cards":[]}`)
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(payload), `"code":"invalid_request"`) {
		t.Fatalf("status = %d body = %s, want 400 invalid_request", response.StatusCode, payload)
	}
	response, payload = fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply",
		`{"pool_id":"codex:pro","cards":[{"auth_index":"codex-b","name":"codex-b.json","target_priority":-10}]}`)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d body = %s, want 400 for a missing current_priority", response.StatusCode, payload)
	}
	if len(fixture.patchBodies()) != 0 {
		t.Fatal("a rejected request must not reach CPA")
	}
}

// R-4: current_priority is required, but its value may be an explicit null for a
// card with no priority set. A *json.RawMessage cannot tell null from absent, so
// the page's null used to be rejected as a malformed sheet even though the
// contract (2.1: int | null) allows it. Null is compared as 0, like the engine.
func TestLendingApplyAcceptsAnExplicitNullCurrentPriority(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply",
		`{"pool_id":"codex:pro","cards":[{"auth_index":"codex-b","name":"codex-b.json","current_priority":null,"target_priority":-10}]}`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d body = %s, want an explicit null accepted", response.StatusCode, payload)
	}
	var result lendingApplyResultDTO
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	if result.Result != "success" || result.Counts.Applied != 1 {
		t.Fatalf("result = %s counts = %+v, want one applied card", result.Result, result.Counts)
	}
	card := result.Cards[0]
	if card.Status != "applied" || card.OldPriority != nil {
		t.Fatalf("card = %+v, want applied with the unset side left null", card)
	}
	patches := fixture.patchBodies()
	if len(patches) != 1 || patches[0]["name"] != "codex-b.json" || patches[0]["priority"] != float64(-10) {
		t.Fatalf("PATCH bodies = %v, want codex-b at -10", patches)
	}

	response, payload = fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply",
		`{"pool_id":"codex:pro","cards":[{"auth_index":"codex-b","name":"codex-b.json","current_priority":"x","target_priority":-10}]}`)
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(payload), `"code":"invalid_request"`) {
		t.Fatalf("status = %d body = %s, want 400 for a non-integer current_priority", response.StatusCode, payload)
	}
}

func TestLendingApplyRejectsUnknownCardField(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply",
		`{"pool_id":"codex:pro","cards":[{"auth_index":"codex-b","name":"codex-b.json","current_priority":0,"target_priority":-10,"weight":1}]}`)
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(payload), `"code":"invalid_request"`) {
		t.Fatalf("status = %d body = %s, want 400 invalid_request for an unknown card field", response.StatusCode, payload)
	}
	if len(fixture.patchBodies()) != 0 {
		t.Fatal("a rejected card must not reach CPA")
	}
}

func TestLendingDisabledAnswersBeforeReadingTheBody(t *testing.T) {
	fixture := startLendingWriteFixture(t, false)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", `{"pool_id":`)
	if response.StatusCode != http.StatusConflict || !strings.Contains(string(payload), `"code":"lending_disabled"`) {
		t.Fatalf("status = %d body = %s, a closed switch must answer 409 before decoding", response.StatusCode, payload)
	}
}

func TestLendingAdjustmentsRejectsBadCursor(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	response, payload := fixture.do(t, http.MethodGet, "/omc/api/v1/management/quota/lending/adjustments?cursor=not-a-cursor", "")
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(payload), `"code":"invalid_request"`) {
		t.Fatalf("status = %d body = %s, want 400 invalid_request", response.StatusCode, payload)
	}
}

func TestLendingRetryReportsAlreadyEffectiveCard(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	body := fixture.applyBody(t)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("first apply status = %d: %s", response.StatusCode, payload)
	}
	var first lendingApplyResultDTO
	if err := json.Unmarshal(payload, &first); err != nil {
		t.Fatal(err)
	}
	if first.Counts.Applied != 1 || len(fixture.patchBodies()) != 1 {
		t.Fatalf("first apply = %+v patches = %d, want one write", first, len(fixture.patchBodies()))
	}

	// The same confirmation sheet sent again: the number is already in place, so
	// the retry reports already_applied instead of skipping it as a concurrent edit.
	response, payload = fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("retry status = %d: %s", response.StatusCode, payload)
	}
	var retry lendingApplyResultDTO
	if err := json.Unmarshal(payload, &retry); err != nil {
		t.Fatal(err)
	}
	if retry.Result != "success" || retry.Counts.Applied != 1 || retry.Cards[0].Status != "already_applied" {
		t.Fatalf("retry = %+v, want success with already_applied", retry)
	}
	if len(fixture.patchBodies()) != 1 {
		t.Fatalf("patches = %d, a retry that is already effective must not write again", len(fixture.patchBodies()))
	}
}
