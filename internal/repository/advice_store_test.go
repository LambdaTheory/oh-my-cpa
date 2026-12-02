package repository

import (
	"context"
	"reflect"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
)

// A fresh database gets every advice table; an upgraded one keeps what it had.
// The migration is additive, so the claim to pin is "the tables exist and nothing
// else moved", not a row-by-row copy.
func TestAdviceMigration073CreatesItsTables(t *testing.T) {
	ctx := context.Background()

	fresh := openDatabaseAtMigration(t, 73)
	for _, table := range []string{
		"advice_subscriptions",
		"advice_card_subscriptions",
		"advice_catalog",
		"advice_settings",
		"advice_daily_results",
		"advice_daily_failures",
	} {
		var count int
		if err := fresh.SQL.QueryRowContext(ctx,
			`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("table %q missing after migration 073", table)
		}
	}

	// The upgrade path: a database at 072 gains the tables and keeps its rows.
	upgraded := openDatabaseAtMigration(t, 72)
	if _, err := upgraded.SQL.ExecContext(ctx, `INSERT INTO model_groups
		(id, name, is_preset, created_at_ms, updated_at_ms) VALUES ('keep', '保留', 0, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := upgraded.Migrate(ctx); err != nil {
		t.Fatalf("upgrade 072 -> 073: %v", err)
	}
	var kept int
	if err := upgraded.SQL.QueryRowContext(ctx, `SELECT COUNT(1) FROM model_groups WHERE id = 'keep'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 1 {
		t.Fatal("the upgrade dropped an unrelated row")
	}
	var applied int
	if err := upgraded.SQL.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = 73`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatal("migration 073 not recorded")
	}
}

// Running the migration twice must change nothing. The ledger is what makes the
// second run a no-op: the statements also carry IF NOT EXISTS, so replaying the
// script by hand on a test database cannot fail or reset an operator's prices.
func TestAdviceMigration073IsIdempotentThroughTheLedger(t *testing.T) {
	ctx := context.Background()
	db := openDatabaseAtMigration(t, 73)
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO advice_subscriptions
		(id, label, quality_factor, created_at_ms, updated_at_ms) VALUES ('sub-keep', 'T', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	var count int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(1) FROM advice_subscriptions`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("subscriptions = %d after a second migrate, want the one row kept", count)
	}
}

func adviceTestRepository(t *testing.T) *Repository {
	t.Helper()
	return New(openDatabaseAtMigration(t, 73))
}

func TestAdviceSubscriptionsRoundTrip(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)

	price, grant := 100.0, 300.0
	verified := int64(1_700_000_000_000)
	input := advice.SubscriptionRecord{
		ID:                 "sub-01",
		Label:              "Team",
		PriceUSD:           &price,
		Currency:           "USD",
		BillingPeriodHours: 720,
		GrantAmount:        &grant,
		GrantUnit:          "usd",
		GrantPeriodHours:   720,
		GrantSource:        advice.GrantSourceOfficial,
		PriceStatus:        advice.PriceVerified,
		VerifiedAtMS:       &verified,
		QualityFactor:      0.3,
		HasOwnPools:        true,
	}
	if err := repo.PutSubscription(ctx, input); err != nil {
		t.Fatal(err)
	}

	got, ok, err := repo.GetSubscription(ctx, "sub-01")
	if err != nil || !ok {
		t.Fatalf("GetSubscription = (%+v, %v, %v)", got, ok, err)
	}
	if !reflect.DeepEqual(got, input) {
		t.Fatalf("round trip lost data:\n got %+v\nwant %+v", got, input)
	}

	// A second put is an update, not a second row.
	input.Label = "Team B"
	if err := repo.PutSubscription(ctx, input); err != nil {
		t.Fatal(err)
	}
	all, err := repo.ListSubscriptions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Label != "Team B" {
		t.Fatalf("ListSubscriptions = %+v, want the one updated row", all)
	}
}

// A blank or absent quality factor means 1, never 0: a zero would zero every
// weighted comparison this subscription takes part in.
func TestAdviceSubscriptionDefaultsQualityToOne(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)
	if err := repo.PutSubscription(ctx, advice.SubscriptionRecord{ID: "sub-default"}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := repo.GetSubscription(ctx, "sub-default")
	if err != nil || !ok {
		t.Fatalf("GetSubscription: %v %v", ok, err)
	}
	if got.QualityFactor != 1 {
		t.Fatalf("quality factor = %v, want 1", got.QualityFactor)
	}
	if got.PriceUSD != nil || got.GrantAmount != nil {
		t.Fatal("an unfilled price or grant came back as a number")
	}
	if got.Currency != "USD" || got.GrantSource != advice.GrantSourceOperator || got.PriceStatus != advice.PriceUnset {
		t.Fatalf("defaults = %+v", got)
	}
}

func TestAdviceGetSubscriptionUnknown(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)
	if got, ok, err := repo.GetSubscription(ctx, "nope"); ok || err != nil {
		t.Fatalf("unknown id = (%+v, %v, %v), want not found and no error", got, ok, err)
	}
	if got, ok, err := repo.GetSubscription(ctx, "   "); ok || err != nil {
		t.Fatalf("blank id = (%+v, %v, %v)", got, ok, err)
	}
}

func TestAdviceCardSubscriptionLink(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)

	if id, ok, err := repo.CardSubscription(ctx, "card-a"); ok || err != nil || id != "" {
		t.Fatalf("unlinked card = (%q, %v, %v)", id, ok, err)
	}
	if err := repo.PutCardSubscription(ctx, "card-a", "sub-01"); err != nil {
		t.Fatal(err)
	}
	if err := repo.PutCardSubscription(ctx, "card-b", "sub-01"); err != nil {
		t.Fatal(err)
	}
	if id, ok, err := repo.CardSubscription(ctx, "card-a"); !ok || id != "sub-01" || err != nil {
		t.Fatalf("linked card = (%q, %v, %v)", id, ok, err)
	}

	// Two cards on one subscription is one purchase: both point at the same id.
	if id, _, _ := repo.CardSubscription(ctx, "card-b"); id != "sub-01" {
		t.Fatalf("card-b = %q, want the shared subscription", id)
	}

	// Detaching clears the link but keeps the row, so the card reads as unset.
	if err := repo.PutCardSubscription(ctx, "card-a", ""); err != nil {
		t.Fatal(err)
	}
	if id, ok, err := repo.CardSubscription(ctx, "card-a"); ok || id != "" || err != nil {
		t.Fatalf("detached card = (%q, %v, %v)", id, ok, err)
	}
}

// The link is not a foreign key: removing the subscription must not cascade the
// cards away, because the operator's statement about each card is its own fact.
func TestAdviceCardLinkSurvivesSubscriptionRemoval(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)
	if err := repo.PutSubscription(ctx, advice.SubscriptionRecord{ID: "sub-gone", QualityFactor: 1}); err != nil {
		t.Fatal(err)
	}
	if err := repo.PutCardSubscription(ctx, "card-a", "sub-gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SQL().ExecContext(ctx, `DELETE FROM advice_subscriptions WHERE id = 'sub-gone'`); err != nil {
		t.Fatal(err)
	}
	if id, ok, err := repo.CardSubscription(ctx, "card-a"); !ok || id != "sub-gone" || err != nil {
		t.Fatalf("link after removal = (%q, %v, %v)", id, ok, err)
	}
}

func TestAdviceCatalog(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)

	if entries, err := repo.ListCatalog(ctx); err != nil || len(entries) != 0 || entries == nil {
		t.Fatalf("empty catalog = (%v, %v), want an empty slice", entries, err)
	}

	price, period, grantPeriod := 200.0, 720.0, 720.0
	verified := int64(1_700_000_100_000)
	entry := advice.CatalogEntry{
		Provider:          "claude",
		PlanID:            "max-20x",
		PlanName:          "Max",
		WindowKind:        "monthly",
		PeriodHours:       &period,
		OfficialPriceUSD:  &price,
		GrantUnit:         "usd",
		GrantPeriodHours:  &grantPeriod,
		OfficialSourceURL: "https://example.invalid/official",
		OfficialCheckedOn: "2026-11-30",
		LargerTier:        "Max 20x",
		Ownership:         advice.OwnershipPersonal,
		PlanNameOverride:  "Max 20x",
		TierOverride:      "20x",
		PriceStatus:       advice.PriceManual,
		VerifiedAtMS:      &verified,
	}
	if err := repo.PutCatalog(ctx, entry); err != nil {
		t.Fatal(err)
	}

	entries, err := repo.ListCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("catalog = %+v", entries)
	}
	got := entries[0]
	// The official grant was never stated, so it stays absent rather than becoming
	// zero; the official price and both periods survive.
	if got.OfficialGrant != nil {
		t.Fatalf("official grant = %v, want absent", *got.OfficialGrant)
	}
	if got.OfficialPriceUSD == nil || *got.OfficialPriceUSD != 200 {
		t.Fatalf("official price = %v", got.OfficialPriceUSD)
	}
	if got.Ownership != advice.OwnershipPersonal || got.PriceStatus != advice.PriceManual {
		t.Fatalf("ownership/status = %v/%v", got.Ownership, got.PriceStatus)
	}
	if got.VerifiedAtMS == nil || *got.VerifiedAtMS != verified {
		t.Fatalf("verified = %v", got.VerifiedAtMS)
	}
	if got.OfficialSourceURL != entry.OfficialSourceURL || got.OfficialCheckedOn != "2026-11-30" {
		t.Fatalf("source trail lost: %+v", got)
	}

	// A second put corrects the row rather than adding one.
	entry.PlanNameOverride = "Max 20x (corrected)"
	if err := repo.PutCatalog(ctx, entry); err != nil {
		t.Fatal(err)
	}
	entries, _ = repo.ListCatalog(ctx)
	if len(entries) != 1 || entries[0].PlanNameOverride != "Max 20x (corrected)" {
		t.Fatalf("catalog after update = %+v", entries)
	}
}

func TestAdviceCatalogNeedsAKey(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)
	if err := repo.PutCatalog(ctx, advice.CatalogEntry{Provider: "claude"}); err == nil {
		t.Fatal("a catalog row without a plan id was accepted")
	}
}

// Nobody has opened the panel: the reader must see defaults, not an error, and
// not the zero values that would switch every alert off.
func TestAdviceSettingsDefaults(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)

	got, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.MonthlyBudgetUSD != nil || got.NextPeriodUsageFactor != 1 {
		t.Fatalf("default settings = %+v", got)
	}
	if !got.Alerts.Expiring || !got.Alerts.Exhausted || !got.Alerts.Stale {
		t.Fatalf("default alerts = %+v, want all on", got.Alerts)
	}
}

func TestAdviceSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)

	budget := 500.0
	input := advice.Settings{
		MonthlyBudgetUSD:      &budget,
		NextPeriodUsageFactor: 1.25,
		Alerts:                advice.AlertSwitches{Expiring: true, Exhausted: false, Stale: true},
	}
	if err := repo.PutSettings(ctx, input); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, input) {
		t.Fatalf("settings round trip:\n got %+v\nwant %+v", got, input)
	}

	// Clearing the budget is a real value: nil, not the old number.
	input.MonthlyBudgetUSD = nil
	if err := repo.PutSettings(ctx, input); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.GetSettings(ctx)
	if got.MonthlyBudgetUSD != nil {
		t.Fatalf("cleared budget came back as %v", *got.MonthlyBudgetUSD)
	}
}

func TestAdviceDailyResult(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)

	if got, ok, err := repo.LatestDaily(ctx, advice.ClassPrimary); ok || err != nil {
		t.Fatalf("no results yet = (%+v, %v, %v)", got, ok, err)
	}

	closed := false
	cost, gain := 100.0, 300.0
	result := advice.DailyResult{
		Day:           "2026-12-01",
		Class:         advice.ClassPrimary,
		State:         advice.StateAdvice,
		Closed:        &closed,
		GapSide:       advice.GapPrimary,
		PickAuthIndex: "card-a",
		Quantity:      1,
		CostUSD:       &cost,
		GainWeighted:  &gain,
		BasisJSON:     []byte(`{"need":150}`),
		ValidUntilMS:  1_765_000_000_000,
	}
	if err := repo.PutDaily(ctx, result); err != nil {
		t.Fatal(err)
	}
	got, ok, err := repo.LatestDaily(ctx, advice.ClassPrimary)
	if err != nil || !ok {
		t.Fatalf("LatestDaily = (%+v, %v, %v)", got, ok, err)
	}
	if !reflect.DeepEqual(got, result) {
		t.Fatalf("daily round trip:\n got %+v\nwant %+v", got, result)
	}

	// A newer day wins, and the other class is untouched.
	result.Day = "2026-12-02"
	if err := repo.PutDaily(ctx, result); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := repo.LatestDaily(ctx, advice.ClassPrimary); got.Day != "2026-12-02" {
		t.Fatalf("latest day = %q, want 2026-12-02", got.Day)
	}
	if _, ok, _ := repo.LatestDaily(ctx, advice.ClassLabor); ok {
		t.Fatal("a primary result appeared under labor")
	}
}

// Re-running the same day replaces that day's verdict rather than stacking a
// second row, so "the latest" stays one row per class per day.
func TestAdviceDailyResultIsOneRowPerDayAndClass(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)
	closed := true
	for _, state := range []advice.State{advice.StateDirection, advice.StateEnough} {
		if err := repo.PutDaily(ctx, advice.DailyResult{
			Day: "2026-12-01", Class: advice.ClassLabor, State: state, Closed: &closed,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := repo.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM advice_daily_results WHERE day = '2026-12-01'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("rows for one day and class = %d, want 1", count)
	}
}

// Failures accumulate within a day: the count is the long-lived summary of
// request details that will expire.
func TestAdviceDailyFailuresAccumulate(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)

	if counts, err := repo.DailyFailures(ctx, "2026-12-01"); err != nil || len(counts) != 0 {
		t.Fatalf("empty day = (%v, %v)", counts, err)
	}
	if err := repo.AddDailyFailure(ctx, "2026-12-01", "card-a", 3); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddDailyFailure(ctx, "2026-12-01", "card-a", 2); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddDailyFailure(ctx, "2026-12-01", "card-b", 1); err != nil {
		t.Fatal(err)
	}
	if err := repo.AddDailyFailure(ctx, "2026-12-02", "card-a", 7); err != nil {
		t.Fatal(err)
	}

	counts, err := repo.DailyFailures(ctx, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if counts["card-a"] != 5 || counts["card-b"] != 1 || len(counts) != 2 {
		t.Fatalf("counts = %v, want card-a 5 and card-b 1", counts)
	}

	// A zero or negative add is a no-op, not a row.
	if err := repo.AddDailyFailure(ctx, "2026-12-01", "card-c", 0); err != nil {
		t.Fatal(err)
	}
	if counts, _ := repo.DailyFailures(ctx, "2026-12-01"); len(counts) != 2 {
		t.Fatalf("counts = %v, a zero add created a row", counts)
	}
}

// The write paths reject a row with no key rather than storing an anonymous one.
func TestAdviceWritesNeedKeys(t *testing.T) {
	ctx := context.Background()
	repo := adviceTestRepository(t)
	if err := repo.PutSubscription(ctx, advice.SubscriptionRecord{}); err == nil {
		t.Fatal("subscription without an id was accepted")
	}
	if err := repo.PutCardSubscription(ctx, "", "sub"); err == nil {
		t.Fatal("card link without an auth index was accepted")
	}
	if err := repo.PutDaily(ctx, advice.DailyResult{Class: advice.ClassPrimary}); err == nil {
		t.Fatal("daily result without a day was accepted")
	}
}

// The advice tables are readable through the operator's read-only path and carry
// no hidden table: a missing registration fails the lifecycle test, but this one
// pins that the reader can actually select from them.
func TestAdviceTablesAreRegisteredForReads(t *testing.T) {
	for _, table := range []string{
		"advice_subscriptions",
		"advice_card_subscriptions",
		"advice_catalog",
		"advice_settings",
		"advice_daily_results",
		"advice_daily_failures",
	} {
		if _, ok := QUERY_READABLE_TABLES[table]; !ok {
			t.Fatalf("table %q is not registered for reads", table)
		}
		if _, wrong := QUERY_HIDDEN_TABLES[table]; wrong {
			t.Fatalf("table %q is registered as hidden", table)
		}
		if _, ok := TABLE_LIFECYCLES[table]; !ok {
			t.Fatalf("table %q has no lifecycle", table)
		}
	}
}
