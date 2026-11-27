package api

import (
	"context"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
)

// A handler whose deployment switch is unset must report the feature off, which
// is what the PRD says ships.
func TestLendingEnabledDefaultsOff(t *testing.T) {
	handler := &Handler{cfg: config.Config{Lending: config.LendingConfig{Enabled: nil}}}
	enabled, reason := handler.lendingEnabled(context.Background())
	if enabled || reason != "master_switch_off" {
		t.Fatalf("enabled = %v reason = %q, want off/master_switch_off", enabled, reason)
	}
}
