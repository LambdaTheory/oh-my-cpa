package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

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
