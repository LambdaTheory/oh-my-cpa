package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

func intPtr(value int) *int { return &value }

func seedLendingBatch(t *testing.T, fixture *lendingWriteFixture, id string, expiresAtMS int64) {
	t.Helper()
	err := fixture.repo.CreateLendingBatch(context.Background(), repository.LendingBatchRecord{
		ID:                id,
		PoolID:            "codex:pro",
		Provider:          "codex",
		PlanType:          "pro",
		Source:            "manual",
		Action:            "write",
		Reason:            "按推荐配置",
		Result:            "success",
		RequestedCount:    1,
		AppliedCount:      1,
		CreatedAtMS:       lendingContractNowMS - 60_000,
		RevertExpiresAtMS: expiresAtMS,
	}, []repository.LendingSnapshotRecord{{
		BatchID:     id,
		AuthIndex:   "codex-b",
		Name:        "codex-b.json",
		DisplayName: "codex-b.json",
		OldPriority: intPtr(0),
		NewPriority: -10,
		WriteState:  "written",
	}})
	if err != nil {
		t.Fatalf("seed lending batch: %v", err)
	}
}

func TestLendingRevertPreviewAndExecute(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", fixture.applyBody(t))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply status = %d: %s", response.StatusCode, payload)
	}
	var applied lendingApplyResultDTO
	if err := json.Unmarshal(payload, &applied); err != nil {
		t.Fatal(err)
	}

	previewPath := "/omc/api/v1/management/quota/lending/batches/" + applied.BatchID + "/revert"
	response, payload = fixture.do(t, http.MethodGet, previewPath, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("preview status = %d: %s", response.StatusCode, payload)
	}
	var preview lendingRevertPreviewDTO
	if err := json.Unmarshal(payload, &preview); err != nil {
		t.Fatal(err)
	}
	if preview.RestorableCount != 1 || len(preview.Cards) != 1 || preview.Cards[0].Status != "restore" ||
		preview.Cards[0].RestorePriority != 0 || preview.Cards[0].CurrentPriority == nil || *preview.Cards[0].CurrentPriority != -10 {
		t.Fatalf("preview = %+v, want one card restored from -10 to 0", preview)
	}

	response, payload = fixture.do(t, http.MethodPost, previewPath, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("revert status = %d: %s", response.StatusCode, payload)
	}
	var reverted lendingApplyResultDTO
	if err := json.Unmarshal(payload, &reverted); err != nil {
		t.Fatal(err)
	}
	if reverted.Result != "success" || reverted.Counts.Applied != 1 || reverted.RevertOfBatchID != applied.BatchID {
		t.Fatalf("revert = %+v, want success linked to %s", reverted, applied.BatchID)
	}
	patches := fixture.patchBodies()
	if len(patches) != 2 {
		t.Fatalf("PATCH count = %d, want the write and the restore", len(patches))
	}
	if len(patches[1]) != 2 || patches[1]["priority"] != float64(0) {
		t.Fatalf("restore PATCH = %v, want only name and priority 0", patches[1])
	}

	response, payload = fixture.do(t, http.MethodGet, "/omc/api/v1/management/quota/lending/adjustments", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("adjustments status = %d: %s", response.StatusCode, payload)
	}
	var adjustments lendingAdjustmentsDTO
	if err := json.Unmarshal(payload, &adjustments); err != nil {
		t.Fatal(err)
	}
	if len(adjustments.Items) != 2 || adjustments.Items[0].Action != "revert" || adjustments.Items[1].Action != "write" {
		t.Fatalf("adjustments = %+v, want the revert first and the write second", adjustments.Items)
	}
}

func TestLendingDisabledRefusesEveryWrite(t *testing.T) {
	fixture := startLendingWriteFixture(t, false)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", fixture.applyBody(t))
	if response.StatusCode != http.StatusConflict || !strings.Contains(string(payload), `"code":"lending_disabled"`) {
		t.Fatalf("apply status = %d body = %s, want 409 lending_disabled", response.StatusCode, payload)
	}

	seedLendingBatch(t, fixture, "batch-disabled", lendingContractNowMS+3_600_000)
	previewPath := "/omc/api/v1/management/quota/lending/batches/batch-disabled/revert"
	// Reading is still allowed while the switch is off.
	if response, payload := fixture.do(t, http.MethodGet, previewPath, ""); response.StatusCode != http.StatusOK {
		t.Fatalf("preview status = %d: %s, reads must stay allowed", response.StatusCode, payload)
	}
	response, payload = fixture.do(t, http.MethodPost, previewPath, "")
	if response.StatusCode != http.StatusConflict || !strings.Contains(string(payload), `"code":"lending_disabled"`) {
		t.Fatalf("revert status = %d body = %s, want 409 lending_disabled", response.StatusCode, payload)
	}
	if len(fixture.patchBodies()) != 0 {
		t.Fatal("a closed master switch must not write")
	}
}

// TestQuotaLendingExposesRevertCardCount pins the page-refresh contract: the
// overview and the credential detail both carry the batch and the number of cards
// it actually wrote, so the revert bar can say how many cards it would restore
// without a follow-up request.
func TestQuotaLendingExposesRevertCardCount(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", fixture.applyBody(t))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply status = %d: %s", response.StatusCode, payload)
	}
	var applied lendingApplyResultDTO
	if err := json.Unmarshal(payload, &applied); err != nil {
		t.Fatal(err)
	}
	if applied.BatchID == "" || applied.Counts.Applied == 0 {
		t.Fatalf("apply = %+v, want a written batch", applied)
	}

	response, payload = fixture.do(t, http.MethodGet, "/omc/api/v1/management/quota", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("overview status = %d: %s", response.StatusCode, payload)
	}
	var overview struct {
		Lending *lendingOverviewDTO `json:"lending"`
	}
	if err := json.Unmarshal(payload, &overview); err != nil {
		t.Fatal(err)
	}
	if overview.Lending == nil {
		t.Fatal("overview carries no lending object")
	}
	assertRevertPointers(t, findLendingPoolDTO(t, overview.Lending.Pools, "codex:pro"), applied, "manual")

	response, payload = fixture.do(t, http.MethodGet, "/omc/api/v1/management/quota/codex-b", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("detail status = %d: %s", response.StatusCode, payload)
	}
	var detail struct {
		Lending *lendingDetailDTO `json:"lending"`
	}
	if err := json.Unmarshal(payload, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Lending == nil || detail.Lending.Pool == nil {
		t.Fatal("detail carries no lending pool")
	}
	assertRevertPointers(t, detail.Lending.Pool, applied, "manual")
}

func findLendingPoolDTO(t *testing.T, pools []lendingPoolDTO, id string) *lendingPoolDTO {
	t.Helper()
	for index := range pools {
		if pools[index].ID == id {
			return &pools[index]
		}
	}
	t.Fatalf("pool %q is missing from %+v", id, pools)
	return nil
}

func assertRevertPointers(t *testing.T, pool *lendingPoolDTO, applied lendingApplyResultDTO, source string) {
	t.Helper()
	if !pool.RevertAvailable || pool.RevertBatchID != applied.BatchID {
		t.Fatalf("revert pointers = %+v, want the available batch %s", pool, applied.BatchID)
	}
	if pool.RevertExpiresAtMS == nil || *pool.RevertExpiresAtMS <= 0 {
		t.Fatalf("revert_expires_at_ms = %v, want a positive instant", pool.RevertExpiresAtMS)
	}
	if pool.RevertCardCount == nil || *pool.RevertCardCount != applied.Counts.Applied {
		t.Fatalf("revert_card_count = %v, want %d", pool.RevertCardCount, applied.Counts.Applied)
	}
	if pool.RevertSource != source {
		t.Fatalf("revert_source = %q, want %q", pool.RevertSource, source)
	}
}

// latestPool reads the overview's codex pool, which is where the revert bar lives.
func (f *lendingWriteFixture) latestCodexPool(t *testing.T) *lendingPoolDTO {
	t.Helper()
	response, payload := f.do(t, http.MethodGet, "/omc/api/v1/management/quota", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("overview status = %d: %s", response.StatusCode, payload)
	}
	var overview struct {
		Lending *lendingOverviewDTO `json:"lending"`
	}
	if err := json.Unmarshal(payload, &overview); err != nil {
		t.Fatal(err)
	}
	if overview.Lending == nil {
		t.Fatal("overview carries no lending object")
	}
	return findLendingPoolDTO(t, overview.Lending.Pools, "codex:pro")
}

// Q-11: a revert is refused while the provider is hosted or waiting, so the bar
// must not be shown in those states; once paused it comes back. The bar is a
// promise the API has to keep.
func TestRevertBarHidesWhileHostingAndReturnsAfterPause(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", fixture.applyBody(t))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply status = %d: %s", response.StatusCode, payload)
	}
	var applied lendingApplyResultDTO
	if err := json.Unmarshal(payload, &applied); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	for _, state := range []string{managed.StateRunning, managed.StateIdle} {
		if err := fixture.repo.SaveManagedProvider(ctx, managed.ProviderState{Provider: "codex", State: state}); err != nil {
			t.Fatal(err)
		}
		pool := fixture.latestCodexPool(t)
		if pool.RevertAvailable || pool.RevertBatchID != "" || pool.RevertSource != "" {
			t.Fatalf("%s must not offer a revert the API would refuse: %+v", state, pool)
		}
	}

	if err := fixture.repo.SaveManagedProvider(ctx, managed.ProviderState{Provider: "codex", State: managed.StatePaused}); err != nil {
		t.Fatal(err)
	}
	assertRevertPointers(t, fixture.latestCodexPool(t), applied, "manual")
}

// Q-11: an automatic batch is revertable on the same terms as a manual one, and
// revert_source tells the bar which label to use.
func TestRevertBarOffersAutomaticBatches(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", fixture.applyBody(t))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply status = %d: %s", response.StatusCode, payload)
	}
	var applied lendingApplyResultDTO
	if err := json.Unmarshal(payload, &applied); err != nil {
		t.Fatal(err)
	}
	if len(applied.Cards) == 0 || applied.Cards[0].NewPriority == nil {
		t.Fatalf("apply = %+v, want at least one written card", applied)
	}
	card := applied.Cards[0]
	ctx := context.Background()
	err := fixture.repo.CreateLendingBatch(ctx, repository.LendingBatchRecord{
		ID:                "batch-auto",
		PoolID:            "codex:pro",
		Provider:          "codex",
		PlanType:          "pro",
		Source:            "auto",
		Action:            "write",
		Reason:            "The recommended order changed",
		Result:            "success",
		RequestedCount:    1,
		AppliedCount:      1,
		CreatedAtMS:       lendingContractNowMS + 1_000,
		RevertExpiresAtMS: lendingContractNowMS + 3_600_000,
	}, []repository.LendingSnapshotRecord{{
		BatchID:     "batch-auto",
		AuthIndex:   card.AuthIndex,
		Name:        card.Name,
		DisplayName: card.DisplayName,
		OldPriority: card.OldPriority,
		NewPriority: *card.NewPriority,
		WriteState:  lending.SnapshotWritten,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.repo.SaveManagedProvider(ctx, managed.ProviderState{Provider: "codex", State: managed.StatePaused}); err != nil {
		t.Fatal(err)
	}

	pool := fixture.latestCodexPool(t)
	if !pool.RevertAvailable || pool.RevertBatchID != "batch-auto" {
		t.Fatalf("the automatic batch must be the revert target: %+v", pool)
	}
	if pool.RevertSource != "auto" {
		t.Fatalf("revert_source = %q, want auto", pool.RevertSource)
	}
	if pool.RevertCardCount == nil || *pool.RevertCardCount != 1 {
		t.Fatalf("revert_card_count = %v, want 1", pool.RevertCardCount)
	}
}

// G2: a needs_review batch is exactly the case where a card may already hold the
// value OMC sent even though the snapshot never recorded it. The page must keep
// the revert entry point for that pending row, compare the live value, and omit
// revert_card_count when applied_count is still 0 (the write could not read the
// value back) so the bar does not say it restored nothing.
func TestRevertBarOffersANeedsReviewBatchWithAPendingSnapshot(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	if _, err := fixture.repo.SQL().Exec(`CREATE TRIGGER reject_snapshot_state
		BEFORE UPDATE ON quota_lending_write_snapshots
		WHEN NEW.write_state <> 'pending'
		BEGIN SELECT RAISE(FAIL, 'snapshot state unavailable'); END`); err != nil {
		t.Fatalf("install the snapshot refusal trigger: %v", err)
	}
	// PATCH lands, then both readbacks fail: the card is unknown, so the batch is
	// needs_review with applied_count still 0.
	fixture.mu.Lock()
	fixture.failRosterAfterPatch = 2
	fixture.mu.Unlock()
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", fixture.applyBody(t))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("apply status = %d: %s", response.StatusCode, payload)
	}
	var applied lendingApplyResultDTO
	if err := json.Unmarshal(payload, &applied); err != nil {
		t.Fatal(err)
	}
	if applied.Result != lending.BatchNeedsReview || applied.Counts.Applied != 0 {
		t.Fatalf("apply = %s counts = %+v, want needs_review with no applied card", applied.Result, applied.Counts)
	}
	if len(applied.Cards) != 1 || applied.Cards[0].Status != "unknown" {
		t.Fatalf("cards = %+v, want one unknown card", applied.Cards)
	}

	ctx := context.Background()
	batch, err := fixture.repo.LatestRevertableLendingBatch(ctx, "codex:pro", lendingContractNowMS+1_000)
	if err != nil || batch == nil || batch.ID != applied.BatchID || batch.Result != lending.BatchNeedsReview || batch.AppliedCount != 0 {
		t.Fatalf("revertable batch = %+v err = %v, want the needs_review batch", batch, err)
	}
	snapshots, err := fixture.repo.LendingSnapshots(ctx, batch.ID)
	if err != nil || len(snapshots) != 1 || snapshots[0].WriteState != lending.SnapshotPending {
		t.Fatalf("snapshots = %+v err = %v, want one pending snapshot", snapshots, err)
	}

	pool := fixture.latestCodexPool(t)
	if !pool.RevertAvailable || pool.RevertBatchID != batch.ID || pool.RevertSource != "manual" {
		t.Fatalf("revert pointers = %+v, want the needs_review batch", pool)
	}
	if pool.RevertCardCount != nil {
		t.Fatalf("revert_card_count = %d, want the field omitted when applied_count is 0", *pool.RevertCardCount)
	}

	// The revert path itself still works once the database accepts snapshot rows.
	if _, err := fixture.repo.SQL().Exec(`DROP TRIGGER reject_snapshot_state`); err != nil {
		t.Fatalf("drop the snapshot refusal trigger: %v", err)
	}
	response, payload = fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/batches/"+batch.ID+"/revert", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("revert status = %d: %s", response.StatusCode, payload)
	}
	fixture.mu.Lock()
	restored := fixture.priorities["codex-b.json"]
	fixture.mu.Unlock()
	if restored != 0 {
		t.Fatalf("priority after revert = %d, want the pre-write value 0", restored)
	}
}

func TestLendingRevertExpiredAndMissing(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	seedLendingBatch(t, fixture, "batch-expired", lendingContractNowMS-1)
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/batches/batch-expired/revert", "")
	if response.StatusCode != http.StatusConflict || !strings.Contains(string(payload), `"code":"revert_expired"`) {
		t.Fatalf("status = %d body = %s, want 409 revert_expired", response.StatusCode, payload)
	}
	response, payload = fixture.do(t, http.MethodGet, "/omc/api/v1/management/quota/lending/batches/absent/revert", "")
	if response.StatusCode != http.StatusNotFound || !strings.Contains(string(payload), `"code":"lending_batch_not_found"`) {
		t.Fatalf("status = %d body = %s, want 404 lending_batch_not_found", response.StatusCode, payload)
	}
}

func lendingRowCount(t *testing.T, fixture *lendingWriteFixture, table string) int {
	t.Helper()
	var count int
	if err := fixture.repo.SQL().QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return count
}

func TestLendingApplyRefusedWhenTheConsoleIsBusy(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	if err := fixture.handler.providerWrites.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer fixture.handler.providerWrites.release()
	body := fixture.applyBody(t)
	reads := fixture.rosterReads()
	batches := lendingRowCount(t, fixture, "quota_lending_write_batches")
	adjustments := lendingRowCount(t, fixture, "quota_lending_adjustments")
	audits := lendingRowCount(t, fixture, "audit_events")
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", body)
	if response.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(payload), `"code":"write_busy"`) {
		t.Fatalf("status = %d body = %s, want 503 write_busy", response.StatusCode, payload)
	}
	if len(fixture.patchBodies()) != 0 {
		t.Fatal("a busy console must not write")
	}
	if fixture.rosterReads() != reads {
		t.Fatal("a busy console must not read CPA")
	}
	if lendingRowCount(t, fixture, "quota_lending_write_batches") != batches ||
		lendingRowCount(t, fixture, "quota_lending_adjustments") != adjustments ||
		lendingRowCount(t, fixture, "audit_events") != audits {
		t.Fatal("a refused batch must not create a batch row, an adjustment row or an audit event")
	}
}

// A second apply for the same pool answers 409 while the first one holds the
// pool guard, so the operator learns which batch is running instead of waiting.
func TestLendingBatchBusyAnswersConflict(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	body := fixture.applyBody(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	fixture.mu.Lock()
	fixture.blockNextRoster = true
	fixture.rosterEntered = entered
	fixture.rosterRelease = release
	fixture.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		request, err := http.NewRequest(http.MethodPost,
			fixture.baseURL+"/omc/api/v1/management/quota/lending/apply", strings.NewReader(body))
		if err != nil {
			return
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", fixture.baseURL)
		response, err := fixture.client.Do(request)
		if err == nil {
			response.Body.Close()
		}
	}()
	<-entered
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", body)
	if response.StatusCode != http.StatusConflict ||
		!strings.Contains(string(payload), `"code":"lending_batch_busy"`) ||
		!strings.Contains(string(payload), `"active_batch_id"`) {
		t.Fatalf("status = %d body = %s, want 409 lending_batch_busy with the active batch", response.StatusCode, payload)
	}
	close(release)
	<-done
}

func TestLendingRevertNotAllowedForARevertBatch(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	if err := fixture.repo.CreateLendingBatch(context.Background(), repository.LendingBatchRecord{
		ID: "batch-revert", PoolID: "codex:pro", Provider: "codex", PlanType: "pro",
		Source: "manual", Action: "revert", Reason: "撤回", Result: "success",
		RevertOfBatchID: "batch-write", RequestedCount: 1, AppliedCount: 1,
		CreatedAtMS: lendingContractNowMS - 60_000, RevertExpiresAtMS: 0,
	}, nil); err != nil {
		t.Fatal(err)
	}
	response, payload := fixture.do(t, http.MethodPost,
		"/omc/api/v1/management/quota/lending/batches/batch-revert/revert", "")
	if response.StatusCode != http.StatusConflict || !strings.Contains(string(payload), `"code":"revert_not_allowed"`) {
		t.Fatalf("status = %d body = %s, want 409 revert_not_allowed", response.StatusCode, payload)
	}
}

// failingLendingStore overrides one persistence call while every other method
// still behaves like the real adapter.
type failingLendingStore struct {
	lending.Store
}

func (failingLendingStore) CreateBatch(context.Context, lending.Batch, []lending.Snapshot) error {
	return errors.New("database is full")
}

// A failed batch header is a record failure, not a CPA failure.
func TestLendingRecordFailureAnswers500(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	fixture.handler.lending = lending.New(
		failingLendingStore{Store: lendingStore{repo: fixture.repo}},
		nil,
		fixture.handler.nowFn,
		lending.Options{Enabled: func(context.Context) (bool, string) { return true, "" }},
	)
	response, payload := fixture.do(t, http.MethodPost,
		"/omc/api/v1/management/quota/lending/apply", fixture.applyBody(t))
	if response.StatusCode != http.StatusInternalServerError || !strings.Contains(string(payload), `"code":"lending_record_failed"`) {
		t.Fatalf("status = %d body = %s, want 500 lending_record_failed", response.StatusCode, payload)
	}
}

type unreadableLendingStore struct {
	lending.Store
}

func (unreadableLendingStore) Batch(context.Context, string) (lending.Batch, error) {
	return lending.Batch{}, fmt.Errorf("%w: %v", lending.ErrStoreUnavailable, errors.New("database is unreadable"))
}

// A failed read of the lending tables is OMC's database, not CPA: the console
// must not tell the operator CPA is down.
func TestLendingStoreReadFailureIsNotReportedAsCPA(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	fixture.handler.lending = lending.New(
		unreadableLendingStore{Store: lendingStore{repo: fixture.repo}},
		nil,
		fixture.handler.nowFn,
		lending.Options{Enabled: func(context.Context) (bool, string) { return true, "" }},
	)
	response, payload := fixture.do(t, http.MethodGet,
		"/omc/api/v1/management/quota/lending/batches/any/revert", "")
	if response.StatusCode != http.StatusInternalServerError || !strings.Contains(string(payload), `"code":"lending_store_error"`) {
		t.Fatalf("status = %d body = %s, want 500 lending_store_error", response.StatusCode, payload)
	}
}

// The adapter is what turns a repository error into the store sentinel; without
// this the handler would fall back to the CPA mapping.
func TestLendingStoreAdapterWrapsReadFailures(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	store := lendingStore{repo: fixture.repo}
	if err := fixture.repo.SQL().Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Batch(context.Background(), "any"); !errors.Is(err, lending.ErrStoreUnavailable) {
		t.Fatalf("err = %v, want ErrStoreUnavailable", err)
	}
}
