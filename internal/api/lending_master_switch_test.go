package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
)

// TestLendingMasterSwitchShipsOff pins the assembly default: with
// OMCPA_LENDING_ENABLED unset and the settings row still at its shipped value,
// every write path answers lending_disabled and the gateway receives no PATCH.
// The same assertions run on a database upgraded from 068, so a migration that
// forgot the settings row cannot pass either.
func TestLendingMasterSwitchShipsOff(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		upgradedFrom int
	}{
		{"fresh", 0},
		{"upgraded_from_068", 68},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			f := startLendingWriteServerAt(t, nil, testCase.upgradedFrom)
			base := "/omc/api/v1/management/quota/lending"
			managedBase := base + "/managed"

			response, payload := f.do(t, http.MethodGet, base+"/settings", "")
			if response.StatusCode != http.StatusOK {
				t.Fatalf("settings = %d: %s", response.StatusCode, payload)
			}
			var settings lendingSettingsDTO
			if err := json.Unmarshal(payload, &settings); err != nil {
				t.Fatal(err)
			}
			if settings.Enabled || settings.WebEnabled || settings.EnabledSource != "web" {
				t.Fatalf("shipped settings = %+v, want the switch off from the web source", settings)
			}

			// A paused row and a live batch give the resume and revert routes
			// something to act on, so their refusal is the master switch and not a
			// missing target.
			if err := f.repo.SaveManagedProvider(context.Background(), managed.ProviderState{
				Provider:    "codex",
				State:       managed.StatePaused,
				ReasonCode:  managed.ReasonOperatorPaused,
				SinceMS:     lendingContractNowMS,
				UpdatedAtMS: lendingContractNowMS,
			}); err != nil {
				t.Fatal(err)
			}
			seedLendingBatch(t, f, "batch-ships-off", lendingContractNowMS+3_600_000)

			refused := []struct {
				name   string
				method string
				path   string
				body   string
			}{
				{"apply", http.MethodPost, base + "/apply", f.applyBody(t)},
				{"revert", http.MethodPost, base + "/batches/batch-ships-off/revert", ""},
				{"join", http.MethodPost, managedBase + "/providers/codex", "{}"},
				{"resume", http.MethodPost, managedBase + "/providers/codex/resume", ""},
			}
			for _, write := range refused {
				response, payload := f.do(t, write.method, write.path, write.body)
				if response.StatusCode != http.StatusConflict || !containsCode(payload, "lending_disabled") {
					t.Fatalf("%s = %d: %s, want 409 lending_disabled", write.name, response.StatusCode, payload)
				}
			}
			if patches := f.patchBodies(); len(patches) != 0 {
				t.Fatalf("the gateway received %d writes with the switch off: %v", len(patches), patches)
			}

			for _, read := range []string{base + "/settings", managedBase} {
				if response, payload := f.do(t, http.MethodGet, read, ""); response.StatusCode != http.StatusOK {
					t.Fatalf("GET %s = %d: %s", read, response.StatusCode, payload)
				}
			}
		})
	}
}
