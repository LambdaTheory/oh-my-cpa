package config

import (
	"strings"
	"testing"
	"time"
)

func clearLendingEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"OMCPA_LENDING_REVERT_RETENTION",
		"OMCPA_LENDING_SNAPSHOT_RETENTION",
		"OMCPA_LENDING_POOL_INTERVAL",
		"OMCPA_LENDING_CARD_DAILY_LIMIT",
		"OMCPA_LENDING_WRITE_RETRY",
		"OMCPA_LENDING_LOOP_INTERVAL",
		"OMCPA_LENDING_BATCH_TIMEOUT",
		"OMCPA_LENDING_ENABLED",
	} {
		t.Setenv(name, "")
	}
}

// The feature ships off: an unset OMCPA_LENDING_ENABLED must leave the
// deployment-side switch nil rather than quietly opening the write path.
func TestLendingConfigShipsOffWhenTheSwitchIsUnset(t *testing.T) {
	clearLendingEnv(t)
	lending, err := loadLendingConfig()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if lending.Enabled != nil {
		t.Fatalf("Enabled = %v, want nil (off) when the variable is unset", *lending.Enabled)
	}
}

func TestLendingConfigRejectsSnapshotRetentionShorterThanRevert(t *testing.T) {
	clearLendingEnv(t)
	t.Setenv("OMCPA_LENDING_REVERT_RETENTION", "720h")
	t.Setenv("OMCPA_LENDING_SNAPSHOT_RETENTION", "24h")
	_, err := loadLendingConfig()
	if err == nil || !strings.Contains(err.Error(), "OMCPA_LENDING_SNAPSHOT_RETENTION") {
		t.Fatalf("err = %v, want a snapshot-retention error", err)
	}
}
func TestLendingConfigBatchTimeout(t *testing.T) {
	clearLendingEnv(t)
	lending, err := loadLendingConfig()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if lending.BatchTimeout != DefaultLendingBatchTimeout {
		t.Fatalf("BatchTimeout = %s, want the %s default", lending.BatchTimeout, DefaultLendingBatchTimeout)
	}
	for _, raw := range []string{"10s", "20m"} {
		t.Setenv("OMCPA_LENDING_BATCH_TIMEOUT", raw)
		if _, err := loadLendingConfig(); err == nil || !strings.Contains(err.Error(), "OMCPA_LENDING_BATCH_TIMEOUT") {
			t.Fatalf("value %q: err = %v, want a range error", raw, err)
		}
	}
	t.Setenv("OMCPA_LENDING_BATCH_TIMEOUT", "90s")
	lending, err = loadLendingConfig()
	if err != nil || lending.BatchTimeout != 90*time.Second {
		t.Fatalf("BatchTimeout = %s err = %v, want 90s", lending.BatchTimeout, err)
	}
}
