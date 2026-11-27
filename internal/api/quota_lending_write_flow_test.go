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
