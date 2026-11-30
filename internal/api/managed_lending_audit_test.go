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

// G10: the managed control actions and the loop's own pauses must reach the real
// append-only audit trail, not only the in-memory sink the unit tests inject.
// The join, "pause all" and an automatic pause are checked here because they are
// the three rows an operator's audit export is most likely to be asked about.
func TestManagedLendingAuditReachesTheRealTrail(t *testing.T) {
	contract, writer := startManagedLendingContract(t)
	ctx := context.Background()
	service := managed.New(managed.Deps{
		Store:         contract.repo,
		Writer:        writer,
		Notifier:      lending.NopNotifier{},
		Audit:         contract.handler.ManagedAudit(),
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

	base := contract.baseURL + "/omc/api/v1/management/quota/lending"
	if response, payload := doJSON(t, contract.client, http.MethodPut, base+"/settings", `{"enabled":true}`); response.StatusCode != http.StatusOK {
		t.Fatalf("enable = %d: %s", response.StatusCode, payload)
	}
	if response, payload := doJSON(t, contract.client, http.MethodPost, base+"/managed/providers/codex", `{}`); response.StatusCode != http.StatusOK {
		t.Fatalf("join = %d: %s", response.StatusCode, payload)
	}
	if response, payload := doJSON(t, contract.client, http.MethodPost, base+"/managed/pause-all", ""); response.StatusCode != http.StatusOK {
		t.Fatalf("pause-all = %d: %s", response.StatusCode, payload)
	}

	// An automatic pause comes from the loop, not a click: a provider left in the
	// in-flight state by a previous process is paused by the startup reconciliation.
	nowMS := time.UnixMilli(lendingContractNowMS).UnixMilli()
	if err := contract.repo.SaveManagedProvider(ctx, managed.ProviderState{
		Provider:    "claude",
		State:       "executing",
		SinceMS:     nowMS,
		UpdatedAtMS: nowMS,
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.Recover(ctx); err != nil {
		t.Fatal(err)
	}

	rows, err := contract.repo.SQL().QueryContext(ctx,
		`SELECT action, result, target_id, details_json FROM audit_events WHERE action LIKE 'lending.managed.%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type auditRow struct{ action, result, target, details string }
	seen := map[string]auditRow{}
	for rows.Next() {
		var row auditRow
		if err := rows.Scan(&row.action, &row.result, &row.target, &row.details); err != nil {
			t.Fatal(err)
		}
		seen[row.action+"|"+row.target] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	join, ok := seen["lending.managed.join|codex"]
	if !ok || join.result != "success" {
		t.Fatalf("the join must be on the real audit trail: %+v", seen)
	}
	pauseAll, ok := seen["lending.managed.pause_all|codex"]
	if !ok || pauseAll.result != "success" || !strings.Contains(pauseAll.details, `"operator_pause_all"`) {
		t.Fatalf("pause-all must be on the real audit trail with its reason: %+v", pauseAll)
	}
	auto, ok := seen["lending.managed.pause|claude"]
	if !ok || auto.result != "success" {
		t.Fatalf("an automatic pause must be on the real audit trail: %+v", seen)
	}
	var details map[string]any
	if err := json.Unmarshal([]byte(auto.details), &details); err != nil {
		t.Fatal(err)
	}
	if details["source"] != string(lending.SourceAuto) || details["reason_code"] != managed.ReasonRestartUnverified {
		t.Fatalf("the automatic pause must record source and reason: %+v", details)
	}
}
