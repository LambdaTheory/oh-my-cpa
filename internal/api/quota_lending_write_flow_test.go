package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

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
		Written:     true,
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
		Written:     true,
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

func TestLendingApplyRefusedWhenTheConsoleIsBusy(t *testing.T) {
	fixture := startLendingWriteFixture(t, true)
	if err := fixture.handler.providerWrites.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer fixture.handler.providerWrites.release()
	response, payload := fixture.do(t, http.MethodPost, "/omc/api/v1/management/quota/lending/apply", fixture.applyBody(t))
	if response.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(payload), `"code":"write_busy"`) {
		t.Fatalf("status = %d body = %s, want 503 write_busy", response.StatusCode, payload)
	}
	if len(fixture.patchBodies()) != 0 {
		t.Fatal("a busy console must not write")
	}
}
