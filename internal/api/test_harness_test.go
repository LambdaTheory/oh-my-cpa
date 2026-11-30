package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/auth"
	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/crypto"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

var dashboardDSNCounter atomic.Uint64

func dashboardMemoryDSN(purpose string) string {
	return fmt.Sprintf("file:memdb_%s_%d?mode=memory&cache=shared", purpose, dashboardDSNCounter.Add(1))
}

// startDashboardTestServer wires the real router over a fake CPA so dashboard
// and request-event endpoints are exercised exactly as the product runs them.
func startDashboardTestServer(t *testing.T, handler func(http.ResponseWriter, *http.Request), hooks ...func(*Handler)) (*http.Client, string, *repository.Repository) {
	t.Helper()
	return startDashboardTestServerStoring(t, "config-version: 8\n", handler, hooks...)
}

// startDashboardTestServerStoring is startDashboardTestServer over a gateway
// whose stored configuration file is storedYAML.
func startDashboardTestServerStoring(t *testing.T, storedYAML string, handler func(http.ResponseWriter, *http.Request), hooks ...func(*Handler)) (*http.Client, string, *repository.Repository) {
	t.Helper()
	cipher := testHarnessCipher(t)
	db, err := repository.Open(context.Background(), dashboardMemoryDSN("dashboard"), repository.WithCipher(cipher))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return startDashboardTestServerOn(t, db, cipher, storedYAML, handler, hooks...)
}

// startDashboardTestServerUpgraded builds a database that stopped at `through`,
// applies every later migration, and serves on it. The router, the repository and
// the migrations are the ones an upgrade really runs; only CPA is a stand-in.
func startDashboardTestServerUpgraded(t *testing.T, through int, handler func(http.ResponseWriter, *http.Request), hooks ...func(*Handler)) (*http.Client, string, *repository.Repository) {
	t.Helper()
	cipher := testHarnessCipher(t)
	path := filepath.Join(t.TempDir(), fmt.Sprintf("upgrade-%d.db", through))
	backupDir := filepath.Join(t.TempDir(), "backups")
	older, err := repository.Open(context.Background(), path,
		repository.WithCipher(cipher),
		repository.WithMigrationBackup(cipher, backupDir, 3),
		repository.WithMigrationsUntil(through))
	if err != nil {
		t.Fatalf("open database at %d: %v", through, err)
	}
	if err := older.Close(); err != nil {
		t.Fatalf("close database at %d: %v", through, err)
	}
	// Reopening is the upgrade: the ledger says `through`, and this Open applies
	// every later migration exactly as a restart after deploy would.
	db, err := repository.Open(context.Background(), path,
		repository.WithCipher(cipher),
		repository.WithMigrationBackup(cipher, backupDir, 3))
	if err != nil {
		t.Fatalf("upgrade database from %d: %v", through, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return startDashboardTestServerOn(t, db, cipher, "config-version: 8\n", handler, hooks...)
}

// testHarnessCipher is created before the repository is opened. Caller key
// identity is a keyed fingerprint, so a repository without the cipher degrades
// every identity to the shared redaction marker and key aliases cannot be
// exercised at all.
func testHarnessCipher(t *testing.T) *crypto.Cipher {
	t.Helper()
	cipher, err := crypto.New("01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

// startDashboardTestServerWithWriteTimeout is startDashboardTestServer over a real
// net/http server whose own write deadline is writeTimeout.
func startDashboardTestServerWithWriteTimeout(t *testing.T, writeTimeout time.Duration, handler func(http.ResponseWriter, *http.Request), hooks ...func(*Handler)) (*http.Client, string, *repository.Repository) {
	t.Helper()
	cipher := testHarnessCipher(t)
	db, err := repository.Open(context.Background(), dashboardMemoryDSN("dashboard"), repository.WithCipher(cipher))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return startDashboardTestServerOnWithWriteTimeout(t, db, cipher, "config-version: 8\n", writeTimeout, handler, hooks...)
}

// startDashboardTestServerOn serves the router over an already open database.
func startDashboardTestServerOn(t *testing.T, db *repository.DB, cipher *crypto.Cipher, storedYAML string, handler func(http.ResponseWriter, *http.Request), hooks ...func(*Handler)) (*http.Client, string, *repository.Repository) {
	t.Helper()
	return startDashboardTestServerOnWithWriteTimeout(t, db, cipher, storedYAML, 0, handler, hooks...)
}

// startDashboardTestServerOnWithWriteTimeout serves the router over an already
// open database and a real net/http server that carries writeTimeout, so a test
// can prove a handler outlives the server-wide deadline it replaced. Zero keeps
// net/http's own value.
func startDashboardTestServerOnWithWriteTimeout(t *testing.T, db *repository.DB, cipher *crypto.Cipher, storedYAML string, writeTimeout time.Duration, handler func(http.ResponseWriter, *http.Request), hooks ...func(*Handler)) (*http.Client, string, *repository.Repository) {
	t.Helper()
	cpaServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer management-secret-value" {
			writer.WriteHeader(http.StatusUnauthorized)
			_, _ = writer.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		// Every stand-in gateway is a v8 one: the console refuses anything older
		// before calling it, which health_test.go covers with its own gateway.
		if request.URL.Path == "/v8/management"+management.MANAGEMENT_V8_PROBE_ENDPOINT {
			_, _ = writer.Write([]byte("8"))
			return
		}
		// A configuration write first reads the stored file, to decide whether it
		// converts a legacy one.
		if request.Method == http.MethodGet && request.URL.Path == "/v0/management/config.yaml" {
			_, _ = writer.Write([]byte(storedYAML))
			return
		}
		if handler != nil {
			handler(writer, request)
			return
		}
		writer.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(cpaServer.Close)

	repo := repository.New(db)
	ciphertext, nonce, err := cipher.Encrypt([]byte("management-secret-value"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := repo.UpsertInstance(context.Background(), domain.CPAInstance{
		ID: "default", Name: "Test CPA", BaseURL: cpaServer.URL,
		ManagementKeyCiphertext: ciphertext, ManagementKeyNonce: nonce,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	authManager, err := auth.New("management-secret-value", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	appHandler := NewHandler(config.Config{BasePath: "/omc", Version: "test", RequestTimeout: 5 * time.Second}, repo, cipher, nil, authManager)
	// Optional per-test wiring (e.g. attaching the pricing service) happens
	// before the router serves; it mirrors the app construction order.
	for _, hook := range hooks {
		hook(appHandler)
	}
	server := httptest.NewUnstartedServer(appHandler.Router())
	if writeTimeout > 0 {
		server.Config.WriteTimeout = writeTimeout
	}
	server.Start()
	t.Cleanup(server.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	login, err := client.Post(server.URL+"/omc/api/auth/login", "application/json", bytes.NewBufferString(`{"password":"management-secret-value"}`))
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	if login.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d", login.StatusCode)
	}
	return client, server.URL, repo
}

func getJSON(t *testing.T, client *http.Client, url string) (*http.Response, []byte) {
	t.Helper()
	response, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, payload
}

// seedEvents stores request records the way the pipeline would.
func seedEvents(t *testing.T, repo *repository.Repository, base time.Time, specs []repository.UsageDecoded) {
	t.Helper()
	if _, err := repo.InsertUsageEvents(context.Background(), decodeSpecs(specs)); err != nil {
		t.Fatal(err)
	}
}

func decodeSpecs(specs []repository.UsageDecoded) []usage.Event {
	events := make([]usage.Event, 0, len(specs))
	for _, spec := range specs {
		events = append(events, spec.Event)
	}
	return events
}

func eventFor(id string, at time.Time, tokens usage.TokenStats, failed bool) usage.Event {
	return usage.Event{
		InstanceID: "default", EventKey: id, RequestID: id, APIGroupKey: "sk-group",
		Model: "gemini-2.5-pro", AuthIndex: "auth-1", AuthType: "oauth",
		Provider: "gemini", Source: "client-a", TimestampMS: at.UnixMilli(),
		Failed: failed, Generate: true, LatencyMS: 250,
		InputTokens: tokens.InputTokens, OutputTokens: tokens.OutputTokens,
		ReasoningTokens: tokens.ReasoningTokens, CachedTokens: tokens.CachedTokens,
		CacheReadTokens: tokens.CacheReadTokens, CacheCreationTokens: tokens.CacheCreationTokens,
		TotalTokens: tokens.TotalTokens,
	}
}

func postJSON(t *testing.T, client *http.Client, url string) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The router refuses a state-changing call without a same-origin header.
	request.Header.Set("Origin", strings.TrimSuffix(url, "/omc/api/v1/usage/ingest/refresh"))
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, payload
}

// newFakeCPA starts a stand-in v8 gateway whose stored file is already in the v8
// layout: it answers the gate's probe and the stored-file read a configuration
// write makes first, so the handler sees only the operations its test is about.
func newFakeCPA(handler http.Handler) *httptest.Server {
	return newFakeCPAStoring("config-version: 8\n", handler)
}

// newFakeCPAStoring is newFakeCPA with a given stored configuration file.
func newFakeCPAStoring(storedYAML string, handler http.Handler) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/v8/management"+management.MANAGEMENT_V8_PROBE_ENDPOINT:
			_, _ = writer.Write([]byte("8"))
		case request.Method == http.MethodGet && request.URL.Path == "/v0/management/config.yaml":
			_, _ = writer.Write([]byte(storedYAML))
		default:
			handler.ServeHTTP(writer, request)
		}
	}))
}
