package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
	"github.com/oh-my-cpa/oh-my-cpa/internal/auth"
	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
)

// adviceWriteTestServer builds a Handler over a fresh in-memory database with
// migration 073 applied, so the advice writes exercise the real repository and
// the real tables. The write methods are called directly: routing is P8's job,
// and wiring it here would test the router, not the write contract.
func adviceWriteTestServer(t *testing.T) (*Handler, *repository.Repository) {
	t.Helper()
	cipher := testHarnessCipher(t)
	db, err := repository.Open(context.Background(), dashboardMemoryDSN("advice-writes"), repository.WithCipher(cipher))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := repository.New(db)
	authManager, err := auth.New("management-secret-value", "/omc", "")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(config.Config{BasePath: "/omc", Version: "test", RequestTimeout: 5 * time.Second}, repo, cipher, nil, authManager)
	return handler, repo
}

// putAdvice calls one write method with a JSON body and returns the recorder.
func putAdvice(t *testing.T, method func(http.ResponseWriter, *http.Request), body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPut, "/omc/api/v1/management/subscription-advice/x", bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	method(recorder, request)
	return recorder
}

func TestSubscriptionAdviceSettingsRoundTrip(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)

	body := `{"monthly_budget_usd": 200, "next_period": "more",
		"alerts": {"expiring": true, "exhausted": false, "stale": true}}`
	if recorder := putAdvice(t, handler.putSubscriptionAdviceSettings, body); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}

	settings, err := repo.GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if settings.MonthlyBudgetUSD == nil || *settings.MonthlyBudgetUSD != 200 {
		t.Fatalf("budget = %v, want 200", settings.MonthlyBudgetUSD)
	}
	if settings.NextPeriodUsageFactor != 1.25 {
		t.Fatalf("next-period factor = %v, want 1.25", settings.NextPeriodUsageFactor)
	}
	if !settings.Alerts.Expiring || settings.Alerts.Exhausted || !settings.Alerts.Stale {
		t.Fatalf("alerts = %+v", settings.Alerts)
	}

	// A null budget lifts the ceiling; a cleared field is null, not omitted.
	body = `{"monthly_budget_usd": null, "next_period": "same", "alerts": {"expiring": false, "exhausted": false, "stale": false}}`
	if recorder := putAdvice(t, handler.putSubscriptionAdviceSettings, body); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	settings, err = repo.GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if settings.MonthlyBudgetUSD != nil {
		t.Fatalf("budget should be cleared, got %v", *settings.MonthlyBudgetUSD)
	}
	if settings.NextPeriodUsageFactor != advice.DefaultNextPeriodUsageFactor {
		t.Fatalf("factor = %v, want %v", settings.NextPeriodUsageFactor, advice.DefaultNextPeriodUsageFactor)
	}
}

func TestSubscriptionAdviceSettingsRejectsBadInput(t *testing.T) {
	handler, _ := adviceWriteTestServer(t)
	cases := []struct {
		name string
		body string
	}{
		{"negative budget", `{"monthly_budget_usd": -1, "next_period": "same", "alerts": {}}`},
		{"unknown next_period", `{"monthly_budget_usd": null, "next_period": "sometimes", "alerts": {}}`},
		// Thresholds are compile-time limits, not settings: a body that names one
		// is rejected rather than silently ignored.
		{"threshold is not a setting", `{"monthly_budget_usd": null, "next_period": "same", "stale_after_days": 5, "alerts": {}}`},
		{"malformed json", `{"monthly_budget_usd":`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if recorder := putAdvice(t, handler.putSubscriptionAdviceSettings, tc.body); recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

// Two cards on one subscription must produce one subscription row whose price
// and grant are counted once - the whole point of AC-60.
func TestSubscriptionAdvicePricesDedupeSharedSubscription(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	body := `{
		"subscriptions": [{"id": "sub-team", "label": "Team", "price_usd": 100,
			"currency": "USD", "billing_period_hours": 720,
			"grant_amount": 300, "grant_unit": "usd", "grant_period_hours": 720,
			"quality_factor": null, "price_status": "manual", "verified_at_ms": null}],
		"cards": [
			{"auth_index": "card-a", "price_usd": null, "currency": "USD", "billing_period_hours": 0,
			 "grant_amount": null, "grant_unit": "", "grant_period_hours": 0, "quality_factor": null, "subscription_id": "sub-team"},
			{"auth_index": "card-b", "price_usd": null, "currency": "USD", "billing_period_hours": 0,
			 "grant_amount": null, "grant_unit": "", "grant_period_hours": 0, "quality_factor": null, "subscription_id": "sub-team"}
		],
		"new_subscriptions": []
	}`
	if recorder := putAdvice(t, handler.putSubscriptionAdvicePrices, body); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	subs, err := repo.ListSubscriptions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 {
		t.Fatalf("want exactly one subscription, got %d: %+v", len(subs), subs)
	}
	if subs[0].PriceUSD == nil || *subs[0].PriceUSD != 100 {
		t.Fatalf("subscription price = %v, want 100", subs[0].PriceUSD)
	}
	if subs[0].GrantAmount == nil || *subs[0].GrantAmount != 300 {
		t.Fatalf("subscription grant = %v, want 300", subs[0].GrantAmount)
	}
	for _, card := range []string{"card-a", "card-b"} {
		subID, found, err := repo.CardSubscription(context.Background(), card)
		if err != nil || !found || subID != "sub-team" {
			t.Fatalf("card %s link = %q found=%v err=%v", card, subID, found, err)
		}
	}
}

// A card with no subscription is stored as an unconfirmed link, which the reader
// sees as "unknown" and refuses to quote; it must not be guessed onto a
// neighbouring subscription.
func TestSubscriptionAdvicePricesLeaveUnknownOwnershipUnconfirmed(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	body := `{
		"subscriptions": [{"id": "sub-team", "label": "Team", "price_usd": 100,
			"currency": "USD", "billing_period_hours": 720, "grant_amount": 300,
			"grant_unit": "usd", "grant_period_hours": 720, "quality_factor": null,
			"price_status": "manual", "verified_at_ms": null}],
		"cards": [{"auth_index": "card-x", "price_usd": null, "currency": "USD",
			"billing_period_hours": 0, "grant_amount": null, "grant_unit": "",
			"grant_period_hours": 0, "quality_factor": null, "subscription_id": null}],
		"new_subscriptions": []
	}`
	if recorder := putAdvice(t, handler.putSubscriptionAdvicePrices, body); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	if _, found, err := repo.CardSubscription(context.Background(), "card-x"); err != nil || found {
		t.Fatalf("an unlinked card must read as unconfirmed: found=%v err=%v", found, err)
	}
}

// A "new subscription" with no id receives an OMC id and is linked to the card
// that chose it; when the subscription row is empty it borrows the card's
// amounts so a purchase entered from the card is not lost.
func TestSubscriptionAdvicePricesCreateNewSubscriptionFromCard(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	body := `{
		"subscriptions": [],
		"cards": [{"auth_index": "card-new", "price_usd": 250, "currency": "USD",
			"billing_period_hours": 720, "grant_amount": 500, "grant_unit": "usd",
			"grant_period_hours": 720, "quality_factor": 0.8, "subscription_id": null}],
		"new_subscriptions": [{"id": null, "label": "Bought", "price_usd": null,
			"currency": "", "billing_period_hours": 0, "grant_amount": null,
			"grant_unit": "", "grant_period_hours": 0, "quality_factor": null,
			"price_status": "unset", "verified_at_ms": null}]
	}`
	if recorder := putAdvice(t, handler.putSubscriptionAdvicePrices, body); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	subID, found, err := repo.CardSubscription(context.Background(), "card-new")
	if err != nil || !found || subID == "" {
		t.Fatalf("new card should be linked to a generated subscription: id=%q found=%v err=%v", subID, found, err)
	}
	sub, ok, err := repo.GetSubscription(context.Background(), subID)
	if err != nil || !ok {
		t.Fatalf("generated subscription %q not stored: ok=%v err=%v", subID, ok, err)
	}
	if sub.PriceUSD == nil || *sub.PriceUSD != 250 {
		t.Fatalf("seeded price = %v, want 250", sub.PriceUSD)
	}
	if sub.GrantAmount == nil || *sub.GrantAmount != 500 {
		t.Fatalf("seeded grant = %v, want 500", sub.GrantAmount)
	}
	if sub.QualityFactor != 0.8 {
		t.Fatalf("seeded quality = %v, want 0.8", sub.QualityFactor)
	}
}

func TestSubscriptionAdvicePricesQualityDefaultsToOne(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	body := `{
		"subscriptions": [{"id": "sub-1", "label": "", "price_usd": null, "currency": "USD",
			"billing_period_hours": 0, "grant_amount": null, "grant_unit": "",
			"grant_period_hours": 0, "quality_factor": null, "price_status": "unset", "verified_at_ms": null}],
		"cards": [], "new_subscriptions": []
	}`
	if recorder := putAdvice(t, handler.putSubscriptionAdvicePrices, body); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	sub, ok, err := repo.GetSubscription(context.Background(), "sub-1")
	if err != nil || !ok {
		t.Fatalf("subscription not stored: ok=%v err=%v", ok, err)
	}
	// An all-empty save still persists (AC-14: nothing filled is still valid),
	// and the blank quality becomes 1.
	if sub.PriceUSD != nil || sub.GrantAmount != nil {
		t.Fatalf("empty amounts should stay 待填: price=%v grant=%v", sub.PriceUSD, sub.GrantAmount)
	}
	if sub.QualityFactor != 1 {
		t.Fatalf("quality = %v, want 1", sub.QualityFactor)
	}
}

func TestSubscriptionAdvicePricesRejectsOutOfRange(t *testing.T) {
	handler, _ := adviceWriteTestServer(t)
	cases := []struct {
		name string
		body string
	}{
		{"negative price", `{"subscriptions":[{"id":"s","label":"","price_usd":-5,"currency":"USD","billing_period_hours":0,"grant_amount":null,"grant_unit":"","grant_period_hours":0,"quality_factor":null,"price_status":"unset","verified_at_ms":null}],"cards":[],"new_subscriptions":[]}`},
		{"zero quality", `{"subscriptions":[{"id":"s","label":"","price_usd":null,"currency":"USD","billing_period_hours":0,"grant_amount":null,"grant_unit":"","grant_period_hours":0,"quality_factor":0,"price_status":"unset","verified_at_ms":null}],"cards":[],"new_subscriptions":[]}`},
		{"existing subscription without id", `{"subscriptions":[{"id":null,"label":"","price_usd":null,"currency":"USD","billing_period_hours":0,"grant_amount":null,"grant_unit":"","grant_period_hours":0,"quality_factor":null,"price_status":"unset","verified_at_ms":null}],"cards":[],"new_subscriptions":[]}`},
		{"card without auth index", `{"subscriptions":[],"cards":[{"auth_index":"","price_usd":null,"currency":"USD","billing_period_hours":0,"grant_amount":null,"grant_unit":"","grant_period_hours":0,"quality_factor":null,"subscription_id":null}],"new_subscriptions":[]}`},
		{"bad price status", `{"subscriptions":[{"id":"s","label":"","price_usd":null,"currency":"USD","billing_period_hours":0,"grant_amount":null,"grant_unit":"","grant_period_hours":0,"quality_factor":null,"price_status":"whatever","verified_at_ms":null}],"cards":[],"new_subscriptions":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if recorder := putAdvice(t, handler.putSubscriptionAdvicePrices, tc.body); recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

// An operator price overrides the official default; an empty one keeps it, and
// the row always carries the source link and check date it came from.
func TestSubscriptionAdviceCatalogKeepsOfficialDefaults(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	body := `{"entries":[
		{"provider":"claude","plan_id":"pro","plan_name_override":"Pro (team)","tier_override":"1x",
		 "larger_tier":"max","renewal_at_ms":null,"ownership":"company",
		 "price_usd":null,"grant_amount":null,"grant_unit":"","grant_period_hours":0,
		 "price_status":"unset","verified_at_ms":null},
		{"provider":"commandcode","plan_id":"max-20x","plan_name_override":"","tier_override":"20x",
		 "larger_tier":"","renewal_at_ms":null,"ownership":"personal",
		 "price_usd":150,"grant_amount":400,"grant_unit":"credit","grant_period_hours":720,
		 "price_status":"verified","verified_at_ms":null}
	]}`
	if recorder := putAdvice(t, handler.putSubscriptionAdviceCatalog, body); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
	}
	catalog, err := repo.ListCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]advice.CatalogEntry{}
	for _, entry := range catalog {
		byKey[entry.Provider+"/"+entry.PlanID] = entry
	}
	claude := byKey["claude/pro"]
	if claude.OfficialPriceUSD == nil || *claude.OfficialPriceUSD != 20 {
		t.Fatalf("claude/pro should keep its official price 20, got %v", claude.OfficialPriceUSD)
	}
	if claude.OfficialSourceURL == "" || claude.OfficialCheckedOn != advice.OfficialCheckedOn {
		t.Fatalf("claude/pro lost its source/date: url=%q checked=%q", claude.OfficialSourceURL, claude.OfficialCheckedOn)
	}
	if claude.PlanNameOverride != "Pro (team)" || claude.TierOverride != "1x" {
		t.Fatalf("corrections not stored: %+v", claude)
	}
	code := byKey["commandcode/max-20x"]
	if code.OfficialPriceUSD == nil || *code.OfficialPriceUSD != 150 {
		t.Fatalf("operator price override not applied: %v", code.OfficialPriceUSD)
	}
	if code.OfficialGrant == nil || *code.OfficialGrant != 400 {
		t.Fatalf("operator grant override not applied: %v", code.OfficialGrant)
	}
	if code.Ownership != advice.OwnershipPersonal {
		t.Fatalf("ownership = %q, want personal", code.Ownership)
	}
	if code.PriceStatus != advice.PriceVerified || code.VerifiedAtMS == nil {
		t.Fatalf("verified price should carry a check time: status=%q at=%v", code.PriceStatus, code.VerifiedAtMS)
	}
}

func TestSubscriptionAdviceCatalogRejectsBadInput(t *testing.T) {
	handler, _ := adviceWriteTestServer(t)
	cases := []struct{ name, body string }{
		{"missing provider", `{"entries":[{"provider":"","plan_id":"pro"}]}`},
		{"missing plan", `{"entries":[{"provider":"claude","plan_id":""}]}`},
		{"negative price", `{"entries":[{"provider":"claude","plan_id":"pro","price_usd":-1}]}`},
		{"bad ownership", `{"entries":[{"provider":"claude","plan_id":"pro","ownership":"shared"}]}`},
		{"unknown field", `{"entries":[{"provider":"claude","plan_id":"pro","stale_after_days":3}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if recorder := putAdvice(t, handler.putSubscriptionAdviceCatalog, tc.body); recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

// The audit has to say what changed, with values, not only how many rows were
// touched (plan P10 §5). Saving twice, then moving one card's price and
// ownership, must leave a second prices audit whose details name only those two
// changes and carry the new numbers.
func TestSubscriptionAdvicePricesAuditRecordsOnlyChangedValues(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	first := `{
		"subscriptions": [
			{"id": "sub-a", "label": "A", "price_usd": 100, "currency": "USD",
			 "billing_period_hours": 720, "grant_amount": 300, "grant_unit": "usd",
			 "grant_period_hours": 720, "quality_factor": 1, "price_status": "manual", "verified_at_ms": null},
			{"id": "sub-b", "label": "B", "price_usd": 50, "currency": "USD",
			 "billing_period_hours": 720, "grant_amount": 100, "grant_unit": "usd",
			 "grant_period_hours": 720, "quality_factor": 1, "price_status": "manual", "verified_at_ms": null}
		],
		"cards": [
			{"auth_index": "card-a", "subscription_id": "sub-a"},
			{"auth_index": "card-b", "subscription_id": "sub-b"}
		],
		"new_subscriptions": []
	}`
	if recorder := putAdvice(t, handler.putSubscriptionAdvicePrices, first); recorder.Code != http.StatusOK {
		t.Fatalf("first save status = %d body %s", recorder.Code, recorder.Body.String())
	}

	// Move one card onto the other subscription and change sub-a's price.
	second := `{
		"subscriptions": [
			{"id": "sub-a", "label": "A", "price_usd": 120, "currency": "USD",
			 "billing_period_hours": 720, "grant_amount": 300, "grant_unit": "usd",
			 "grant_period_hours": 720, "quality_factor": 1, "price_status": "manual", "verified_at_ms": null},
			{"id": "sub-b", "label": "B", "price_usd": 50, "currency": "USD",
			 "billing_period_hours": 720, "grant_amount": 100, "grant_unit": "usd",
			 "grant_period_hours": 720, "quality_factor": 1, "price_status": "manual", "verified_at_ms": null}
		],
		"cards": [
			{"auth_index": "card-a", "subscription_id": "sub-a"},
			{"auth_index": "card-b", "subscription_id": "sub-a"}
		],
		"new_subscriptions": []
	}`
	if recorder := putAdvice(t, handler.putSubscriptionAdvicePrices, second); recorder.Code != http.StatusOK {
		t.Fatalf("second save status = %d body %s", recorder.Code, recorder.Body.String())
	}

	details := latestAuditDetails(t, repo, "subscription_advice.prices")
	subscriptions, ok := details["subscriptions"].([]any)
	if !ok || len(subscriptions) != 1 {
		t.Fatalf("want exactly one changed subscription, got %#v", details["subscriptions"])
	}
	sub := subscriptions[0].(map[string]any)
	if sub["subscription_id"] != "sub-a" {
		t.Fatalf("changed subscription = %v, want sub-a", sub["subscription_id"])
	}
	price, ok := sub["price"].(map[string]any)
	if !ok || price["usd"] != float64(120) || price["currency"] != "USD" || price["period_hours"] != float64(720) {
		t.Fatalf("changed price = %#v, want 120 USD / 720h", sub["price"])
	}
	if _, present := sub["grant"]; present {
		t.Fatalf("an unchanged grant must not appear: %#v", sub["grant"])
	}
	if _, present := sub["quality_factor"]; present {
		t.Fatalf("an unchanged quality factor must not appear: %#v", sub["quality_factor"])
	}

	cards, ok := details["cards"].([]any)
	if !ok || len(cards) != 1 {
		t.Fatalf("want exactly one changed card link, got %#v", details["cards"])
	}
	card := cards[0].(map[string]any)
	if card["auth_index"] != "card-b" || card["from"] != "sub-b" || card["to"] != "sub-a" {
		t.Fatalf("changed card = %#v, want card-b sub-b -> sub-a", card)
	}
}

// latestAuditDetails returns the details of the newest audit row for one action,
// so a test reads exactly what the second save recorded.
func latestAuditDetails(t *testing.T, repo *repository.Repository, action string) map[string]any {
	t.Helper()
	events, err := repo.ListAuditEvents(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Action == action {
			return event.Details
		}
	}
	t.Fatalf("no audit event for %q", action)
	return nil
}

// Every advice write leaves an audit trail: an attempt before the change and a
// success after it.
func TestSubscriptionAdviceWritesAreAudited(t *testing.T) {
	handler, repo := adviceWriteTestServer(t)
	putAdvice(t, handler.putSubscriptionAdviceSettings,
		`{"monthly_budget_usd": 50, "next_period": "same", "alerts": {"expiring": true, "exhausted": true, "stale": true}}`)
	putAdvice(t, handler.putSubscriptionAdviceCatalog,
		`{"entries":[{"provider":"claude","plan_id":"pro","ownership":"company","price_usd":null,"price_status":"unset"}]}`)

	events, err := repo.ListAuditEvents(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, event := range events {
		seen[event.Action+"/"+event.Result] = true
	}
	for _, want := range []string{
		"subscription_advice.settings/attempt",
		"subscription_advice.settings/success",
		"subscription_advice.catalog/attempt",
		"subscription_advice.catalog/success",
	} {
		if !seen[want] {
			t.Errorf("audit event %q not recorded; got %v", want, seen)
		}
	}
}

// The write handlers must not echo the credential or any key material: a save
// answer only says it happened.
func TestSubscriptionAdviceWriteResponsesCarryNoSecrets(t *testing.T) {
	handler, _ := adviceWriteTestServer(t)
	recorder := putAdvice(t, handler.putSubscriptionAdviceSettings,
		`{"monthly_budget_usd": 50, "next_period": "same", "alerts": {}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	var decoded map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"auth_index", "key", "token", "password", "secret"} {
		if _, present := decoded[forbidden]; present {
			t.Errorf("response leaks %q: %s", forbidden, recorder.Body.String())
		}
	}
	if strings.Contains(strings.ToLower(recorder.Body.String()), "management-secret") {
		t.Fatalf("response leaks the management key: %s", recorder.Body.String())
	}
}
