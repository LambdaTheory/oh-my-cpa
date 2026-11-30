package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
)

// recordingManagedWriter satisfies the managed loop's engine seam. The real engine
// belongs to the write slice; these tests are about the routes and their mapping.
type recordingManagedWriter struct {
	calls []managed.WriteRequest
}

func (w *recordingManagedWriter) ApplyPool(_ context.Context, request managed.WriteRequest) (managed.WriteResult, error) {
	w.calls = append(w.calls, request)
	cards := make([]managed.WriteCardResult, 0, len(request.Cards))
	for _, card := range request.Cards {
		value := card.TargetPriority
		cards = append(cards, managed.WriteCardResult{
			AuthIndex:      card.AuthIndex,
			Name:           card.Name,
			Status:         managed.CardApplied,
			OldPriority:    card.CurrentPriority,
			TargetPriority: card.TargetPriority,
			NewPriority:    &value,
		})
	}
	return managed.WriteResult{BatchID: "test-batch", Result: managed.WriteSuccess, Cards: cards}, nil
}

func (w *recordingManagedWriter) LastSet(context.Context, string) (int, bool, error) {
	return 0, false, nil
}

func (w *recordingManagedWriter) RecoverInterrupted(context.Context) (int, error) {
	return 0, nil
}

func startManagedLendingContract(t *testing.T) (quotaLendingContract, *recordingManagedWriter) {
	t.Helper()
	contract, cleanup := startLendingContractServer(t)
	t.Cleanup(cleanup)
	writer := &recordingManagedWriter{}
	service := managed.New(managed.Deps{
		Store:         contract.repo,
		Writer:        writer,
		Notifier:      lending.NopNotifier{},
		Advice:        contract.handler.LendingAdvice,
		Now:           contract.handler.now,
		Location:      func() *time.Location { return time.UTC },
		Enabled:       func(webEnabled bool) bool { return webEnabled },
		EnabledSource: func(bool) string { return "web" },
		LoopAllowed:   true,
		Options: managed.Options{
			PoolInterval:   time.Hour,
			CardDailyLimit: 3,
			WriteRetry:     1,
			LoopInterval:   time.Minute,
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	contract.handler.SetManaged(service)
	return contract, writer
}

func TestManagedLendingRoutes(t *testing.T) {
	contract, writer := startManagedLendingContract(t)
	base := contract.baseURL + "/omc/api/v1/management/quota/lending"

	var settings lendingSettingsDTO
	response, payload := getJSON(t, contract.client, base+"/settings")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET settings = %d: %s", response.StatusCode, payload)
	}
	if err := json.Unmarshal(payload, &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Enabled || settings.EnabledSource != "web" || settings.NotificationLevel != string(lending.NotifyLevelAll) {
		t.Fatalf("default settings = %+v", settings)
	}

	response, payload = doJSON(t, contract.client, http.MethodPut, base+"/settings", `{"enabled":true,"notification_level":"pause_failure"}`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("PUT settings = %d: %s", response.StatusCode, payload)
	}
	if err := json.Unmarshal(payload, &settings); err != nil {
		t.Fatal(err)
	}
	if !settings.Enabled || settings.NotificationLevel != string(lending.NotifyLevelPauseFailure) {
		t.Fatalf("updated settings = %+v", settings)
	}

	var overview struct {
		Lending lendingOverviewDTO `json:"lending"`
	}
	getLendingContractJSON(t, contract.client, contract.baseURL+"/omc/api/v1/management/quota", &overview)
	if !overview.Lending.WriteEnabled {
		t.Fatalf("write_enabled = %v, want true", overview.Lending.WriteEnabled)
	}
	if len(overview.Lending.Pools) != 1 {
		t.Fatalf("pools = %+v", overview.Lending.Pools)
	}
	pool := overview.Lending.Pools[0]
	if pool.ManagedState != managed.StateNotManaged || !pool.ManagedEligible || pool.ManagedEligibilityReason != "" {
		t.Fatalf("pool managed fields = %+v", pool)
	}

	response, payload = doJSON(t, contract.client, http.MethodPost, base+"/managed/providers/codex", `{}`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("join = %d: %s", response.StatusCode, payload)
	}
	var joined managedJoinResponse
	if err := json.Unmarshal(payload, &joined); err != nil {
		t.Fatal(err)
	}
	if joined.Managed.State != managed.StateRunning || len(joined.Applies) != 1 || len(writer.calls) != 1 {
		t.Fatalf("join = %+v calls=%d", joined, len(writer.calls))
	}
	if joined.Applies[0].Source != string(lending.SourceManual) || joined.Applies[0].Counts.Applied == 0 {
		t.Fatalf("join apply = %+v", joined.Applies[0])
	}

	var listed managedProvidersResponse
	getLendingContractJSON(t, contract.client, base+"/managed", &listed)
	if len(listed.Providers) != 1 || listed.Providers[0].Provider != "codex" || listed.Providers[0].State != managed.StateRunning {
		t.Fatalf("managed providers = %+v", listed.Providers)
	}

	response, payload = doJSON(t, contract.client, http.MethodPost, base+"/managed/providers/codex/pause", "")
	if response.StatusCode != http.StatusOK || !strings.Contains(string(payload), `"operator_paused"`) {
		t.Fatalf("pause = %d: %s", response.StatusCode, payload)
	}
	// Resuming re-enters hosting; the loop only writes after a fresh reading confirms the change.
	response, payload = doJSON(t, contract.client, http.MethodPost, base+"/managed/providers/codex/resume", "")
	if response.StatusCode != http.StatusOK || !strings.Contains(string(payload), `"state":"running"`) || !strings.Contains(string(payload), "awaiting_next_reading") {
		t.Fatalf("resume = %d: %s", response.StatusCode, payload)
	}
	response, payload = doJSON(t, contract.client, http.MethodPost, base+"/managed/pause-all", "")
	if response.StatusCode != http.StatusOK || !strings.Contains(string(payload), `"operator_pause_all"`) {
		t.Fatalf("pause-all = %d: %s", response.StatusCode, payload)
	}
	response, payload = doJSON(t, contract.client, http.MethodDelete, base+"/managed/providers/codex", "")
	if response.StatusCode != http.StatusOK || !strings.Contains(string(payload), `"not_managed"`) {
		t.Fatalf("exit = %d: %s", response.StatusCode, payload)
	}
	response, payload = doJSON(t, contract.client, http.MethodPost, base+"/managed/providers/codex/pause", "")
	if response.StatusCode != http.StatusConflict || !strings.Contains(string(payload), `"lending_not_managed"`) {
		t.Fatalf("pause unmanaged = %d: %s", response.StatusCode, payload)
	}

	// The master switch is one cut: off refuses join before the already-managed check.
	response, payload = doJSON(t, contract.client, http.MethodPut, base+"/settings", `{"enabled":false}`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("disable = %d: %s", response.StatusCode, payload)
	}
	response, payload = doJSON(t, contract.client, http.MethodPost, base+"/managed/providers/claude", `{}`)
	if response.StatusCode != http.StatusConflict || !strings.Contains(string(payload), `"lending_disabled"`) {
		t.Fatalf("join while disabled = %d: %s", response.StatusCode, payload)
	}
}

// The daily-limit cap is part of the reason sentence, so it has to cross the
// allowlist: a console that reads only `daily_count` cannot name the limit. The
// field is omitted when a pause predates it, never emitted as a zero.
func TestManagedStatusCarriesTheDailyLimitCap(t *testing.T) {
	paused := projectManagedStatus(managed.ProviderStatus{
		Provider:   "codex",
		State:      managed.StatePaused,
		ReasonCode: managed.ReasonDailyLimit,
		ReasonValues: managed.ReasonValues{
			CardName:   "卡 A",
			DailyCount: 5,
			DailyLimit: 5,
		},
	})
	values := reasonValuesOnTheWire(t, paused)
	if values["daily_count"] != float64(5) || values["daily_limit"] != float64(5) {
		t.Fatalf("the status must carry the count and the cap: %+v", values)
	}

	legacy := projectManagedStatus(managed.ProviderStatus{
		Provider:     "codex",
		State:        managed.StatePaused,
		ReasonCode:   managed.ReasonDailyLimit,
		ReasonValues: managed.ReasonValues{CardName: "卡 A", DailyCount: 5},
	})
	values = reasonValuesOnTheWire(t, legacy)
	if _, sent := values["daily_limit"]; sent {
		t.Fatalf("a cap-less pause must omit daily_limit rather than send 0: %+v", values)
	}
}

func reasonValuesOnTheWire(t *testing.T, status managedStatusDTO) map[string]any {
	t.Helper()
	payload, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		ReasonValues map[string]any `json:"reason_values"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded.ReasonValues
}

func TestManagedLendingRejectsUnknownBodyFields(t *testing.T) {
	contract, _ := startManagedLendingContract(t)
	base := contract.baseURL + "/omc/api/v1/management/quota/lending"

	response, payload := doJSON(t, contract.client, http.MethodPut, base+"/settings", `{"enabled":true,"bogus":1}`)
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(payload), `"invalid_request"`) {
		t.Fatalf("unknown settings field = %d: %s", response.StatusCode, payload)
	}
	response, payload = doJSON(t, contract.client, http.MethodPost, base+"/managed/providers/codex", `{"cards":[{"auth_index":"a","target_priority":1,"raw_content":"x"}]}`)
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(payload), `"invalid_request"`) {
		t.Fatalf("unknown join field = %d: %s", response.StatusCode, payload)
	}
}

func TestManagedLendingEligibilityRejectsUntouchableProviders(t *testing.T) {
	contract, _ := startManagedLendingContract(t)
	base := contract.baseURL + "/omc/api/v1/management/quota/lending"

	if _, payload := doJSON(t, contract.client, http.MethodPut, base+"/settings", `{"enabled":true}`); !strings.Contains(string(payload), `"enabled":true`) {
		t.Fatalf("enable failed: %s", payload)
	}
	response, payload := doJSON(t, contract.client, http.MethodPost, base+"/managed/providers/xai", `{}`)
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(payload), `"lending_provider_not_manageable"`) {
		t.Fatalf("join unpooled provider = %d: %s", response.StatusCode, payload)
	}
}
