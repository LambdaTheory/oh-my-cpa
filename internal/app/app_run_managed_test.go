package app

import (
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/managed"
)

// G10: Run is the only production caller of the managed loop's Recover. Without
// it a provider left in the in-flight state by a previous process is never
// reconciled, and every row a crash left half written stays as it was. The test
// seeds that row, starts Run on a free port and waits for the reconciliation to
// land before cancelling.
func TestRunReconcilesTheManagedLoop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dataDir := t.TempDir()
	t.Setenv("TZ", "UTC")
	t.Setenv("OMCPA_MASTER_KEY", "app-test-master-key-0123456789abcdef")
	t.Setenv("OMCPA_DATA_DIR", dataDir)
	t.Setenv("OMCPA_USAGE_INGEST_MODE", "off")
	t.Setenv("OMCPA_UPDATE_CHECK_ENABLED", "false")
	// Lending ships off, which still reconciles: the startup pass is what moves a
	// half-written provider to paused/master_switch_off.
	t.Setenv("OMCPA_LENDING_ENABLED", "")
	t.Setenv("OMCPA_QUOTA_SCHEDULER_ENABLED", "false")
	listenAddr := freeListenAddr(t)
	t.Setenv("OMCPA_LISTEN_ADDR", listenAddr)

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DatabasePath = filepath.Join(dataDir, "app.db")
	application, err := New(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if application.managed == nil {
		_ = application.Close()
		t.Fatal("the assembly did not build the managed loop")
	}
	nowMS := time.Now().UnixMilli()
	if err := application.repo.SaveManagedProvider(ctx, managed.ProviderState{
		Provider:    "codex",
		State:       "executing",
		SinceMS:     nowMS,
		UpdatedAtMS: nowMS,
	}); err != nil {
		_ = application.Close()
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- application.Run(ctx) }()
	t.Cleanup(func() { _ = application.Close() })

	// The row is the condition; the ticker is only the check cadence, and the
	// deadline is hang protection. Waiting on the record itself is what makes the
	// claim "Run started the loop" rather than "Run started and something happened".
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(30 * time.Second)
	for {
		state, found, err := application.repo.GetManagedProvider(ctx, "codex")
		if err == nil && found && state.State == managed.StatePaused {
			// The row was left mid-write, so the startup pass names the restart.
			// The master switch is off too, but a paused provider keeps its own
			// reason rather than being overwritten by the switch.
			if state.ReasonCode != managed.ReasonRestartUnverified {
				t.Fatalf("the startup pass must name the interrupted write: %+v", state)
			}
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Run returned before reconciling the managed loop: %v", err)
		case <-deadline:
			t.Fatalf("the managed loop never reconciled the seeded provider: state=%+v err=%v", state, err)
		case <-ticker.C:
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run stopped with an error: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Run did not stop after its context was cancelled")
	}
}

// freeListenAddr reserves a port for the duration of the call and hands the
// address back so the test never collides with another listener.
func freeListenAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}
