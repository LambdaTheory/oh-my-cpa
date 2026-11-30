package api

import (
	"context"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
)

// A handler with no managed service has no settings table to consult, so the
// engine's switch is closed. The deployment tri-state itself is pinned in
// internal/config and the real assembly in internal/app.
func TestLendingEngineSwitchIsClosedWithoutSettings(t *testing.T) {
	handler := &Handler{cfg: config.Config{Lending: config.LendingConfig{Enabled: nil}}}
	enabled, reason := handler.lendingWriteEnabled(context.Background())
	if enabled || reason != "master_switch_off" {
		t.Fatalf("enabled = %v reason = %q, want off/master_switch_off", enabled, reason)
	}
}
