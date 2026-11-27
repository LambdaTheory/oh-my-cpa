package app

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/crypto"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

// TestManagedLendingShipsOffInTheRealAssembly pins the deployment default where
// production decides it: the managed service the console routes and the loop share,
// built by newApp from a loaded configuration with OMCPA_LENDING_ENABLED unset. A
// test that wires its own service cannot catch "the assembly treats unset as on".
//
// Both a fresh database and one upgraded from 068 run, so a migration that forgot
// the settings row cannot pass either.
func TestManagedLendingShipsOffInTheRealAssembly(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		upgradedFrom int
	}{
		{name: "fresh"},
		{name: "upgraded_from_068", upgradedFrom: 68},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			ctx := context.Background()
			dataDir := t.TempDir()
			t.Setenv("TZ", "UTC")
			t.Setenv("OMCPA_MASTER_KEY", "app-test-master-key-0123456789abcdef")
			t.Setenv("OMCPA_DATA_DIR", dataDir)
			t.Setenv("OMCPA_USAGE_INGEST_MODE", "off")
			t.Setenv("OMCPA_UPDATE_CHECK_ENABLED", "false")
			// t.Setenv cannot unset, and the parser treats an empty value as unset,
			// which is exactly the shipped deployment: no override.
			t.Setenv("OMCPA_LENDING_ENABLED", "")

			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Lending.Enabled != nil {
				t.Fatalf("the deployment switch must stay unset, got %v", *cfg.Lending.Enabled)
			}
			cfg.DatabasePath = filepath.Join(dataDir, "app.db")
			if testCase.upgradedFrom > 0 {
				cipher, err := crypto.New(cfg.MasterKey)
				if err != nil {
					t.Fatal(err)
				}
				older, err := repository.Open(ctx, cfg.DatabasePath,
					repository.WithMigrationBackup(cipher, filepath.Join(dataDir, "backups"), 3),
					repository.WithMigrationsUntil(testCase.upgradedFrom))
				if err != nil {
					t.Fatalf("open database at %d: %v", testCase.upgradedFrom, err)
				}
				if err := older.Close(); err != nil {
					t.Fatalf("close database at %d: %v", testCase.upgradedFrom, err)
				}
			}

			application, err := New(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = application.Close() })
			if application.managed == nil || application.managed.Service == nil {
				t.Fatal("the assembly did not build the managed service")
			}
			service := application.managed.Service
			if !service.Writable() {
				t.Fatal("the real assembly must hand the loop a writer and an advice source")
			}
			view, err := service.Settings(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if view.Enabled || view.WebEnabled {
				t.Fatalf("managed lending must ship off: %+v", view)
			}
			if view.EnabledSource != "web" {
				t.Fatalf("the switch comes from the settings table: %+v", view)
			}
		})
	}
}
