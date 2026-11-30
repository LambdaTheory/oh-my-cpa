package config

import (
	"strings"
	"testing"
	"time"
)

// TestLendingConfigDefaultsAndTriState pins the deployment contract of
// OMCPA_LENDING_ENABLED: unset follows the web switch, an explicit value overrides
// it, and an empty string is unset. The ranges are pinned because the engine trusts
// these numbers.
func TestLendingConfigDefaultsAndTriState(t *testing.T) {
	for _, name := range []string{
		"OMCPA_LENDING_ENABLED", "OMCPA_LENDING_POOL_INTERVAL", "OMCPA_LENDING_CARD_DAILY_LIMIT",
		"OMCPA_LENDING_WRITE_RETRY", "OMCPA_LENDING_LOOP_INTERVAL",
		"OMCPA_LENDING_REVERT_RETENTION", "OMCPA_LENDING_SNAPSHOT_RETENTION",
	} {
		unsetEnv(t, name)
	}

	cfg, err := loadLendingConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled != nil {
		t.Fatalf("an unset switch must follow the web setting, got %v", *cfg.Enabled)
	}
	if cfg.PoolInterval != DefaultLendingPoolInterval || cfg.LoopInterval != DefaultLendingLoopInterval ||
		cfg.CardDailyLimit != DefaultLendingCardDailyLimit || cfg.WriteRetry != DefaultLendingWriteRetry ||
		cfg.RevertRetention != DefaultLendingRevertRetention || cfg.SnapshotRetention != DefaultLendingSnapshotRetention {
		t.Fatalf("defaults = %+v", cfg)
	}

	t.Setenv("OMCPA_LENDING_ENABLED", "true")
	if cfg, err = loadLendingConfig(); err != nil || cfg.Enabled == nil || !*cfg.Enabled {
		t.Fatalf("explicit true = %+v err=%v", cfg.Enabled, err)
	}
	t.Setenv("OMCPA_LENDING_ENABLED", "false")
	if cfg, err = loadLendingConfig(); err != nil || cfg.Enabled == nil || *cfg.Enabled {
		t.Fatalf("explicit false = %+v err=%v", cfg.Enabled, err)
	}
	t.Setenv("OMCPA_LENDING_ENABLED", "")
	if cfg, err = loadLendingConfig(); err != nil || cfg.Enabled != nil {
		t.Fatalf("an empty switch must be unset, got %+v err=%v", cfg.Enabled, err)
	}

	t.Setenv("OMCPA_LENDING_POOL_INTERVAL", "15m")
	t.Setenv("OMCPA_LENDING_CARD_DAILY_LIMIT", "0")
	t.Setenv("OMCPA_LENDING_WRITE_RETRY", "5")
	t.Setenv("OMCPA_LENDING_LOOP_INTERVAL", "5s")
	cfg, err = loadLendingConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PoolInterval != 15*time.Minute || cfg.CardDailyLimit != 0 || cfg.WriteRetry != 5 || cfg.LoopInterval != 5*time.Second {
		t.Fatalf("parsed values = %+v", cfg)
	}
}

func TestLendingConfigRejectsOutOfRangeValues(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		value string
		want  string
	}{
		{"OMCPA_LENDING_ENABLED", "maybe", "must be true or false"},
		{"OMCPA_LENDING_POOL_INTERVAL", "30s", "between 1m and 24h"},
		{"OMCPA_LENDING_POOL_INTERVAL", "25h", "between 1m and 24h"},
		{"OMCPA_LENDING_LOOP_INTERVAL", "1s", "between 5s and 10m"},
		{"OMCPA_LENDING_LOOP_INTERVAL", "11m", "between 5s and 10m"},
		{"OMCPA_LENDING_CARD_DAILY_LIMIT", "101", "between 0 and 100"},
		{"OMCPA_LENDING_CARD_DAILY_LIMIT", "-1", "between 0 and 100"},
		{"OMCPA_LENDING_WRITE_RETRY", "6", "between 0 and 5"},
		{"OMCPA_LENDING_REVERT_RETENTION", "30m", "between 1h and 720h"},
		{"OMCPA_LENDING_SNAPSHOT_RETENTION", "1h", "between 24h and 8760h"},
	} {
		t.Run(testCase.name+"="+testCase.value, func(t *testing.T) {
			for _, name := range []string{
				"OMCPA_LENDING_ENABLED", "OMCPA_LENDING_POOL_INTERVAL", "OMCPA_LENDING_CARD_DAILY_LIMIT",
				"OMCPA_LENDING_WRITE_RETRY", "OMCPA_LENDING_LOOP_INTERVAL",
				"OMCPA_LENDING_REVERT_RETENTION", "OMCPA_LENDING_SNAPSHOT_RETENTION",
			} {
				unsetEnv(t, name)
			}
			t.Setenv(testCase.name, testCase.value)
			_, err := loadLendingConfig()
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("%s=%q error = %v, want %q", testCase.name, testCase.value, err, testCase.want)
			}
		})
	}
}
