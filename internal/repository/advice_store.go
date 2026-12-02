package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
)

// Subscription advice persistence (migration 073).
//
// These tables hold only what OMC cannot observe for itself: what a subscription
// costs, how much quota it grants, which cards share one purchase, the operator's
// catalog corrections, the panel's three settings, and the two daily records the
// daily task keeps. A card's provider, name and quota readings are read from
// where they already live and are never copied here.
//
// The methods below are the advice package's Store seam, so the calculation never
// reaches for a database handle. Reads return an empty slice for an empty table -
// "no subscriptions yet" is a state, not an error - and GetSettings answers with
// defaults when nobody has opened the panel, because a missing row and a row left
// at its defaults must look the same to every reader.

// AdviceRepository is the storage seam the advice package depends on.
var _ advice.Store = (*Repository)(nil)

func (r *Repository) ListSubscriptions(ctx context.Context) ([]advice.SubscriptionRecord, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.db.SQL.QueryContext(ctx, `
		SELECT id, label, price_usd, currency, billing_period_hours, grant_amount,
		       grant_unit, grant_period_hours, grant_source, price_status, verified_at_ms,
		       quality_factor, has_own_pools
		FROM advice_subscriptions
		ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list advice subscriptions: %w", err)
	}
	defer rows.Close()

	records := []advice.SubscriptionRecord{}
	for rows.Next() {
		record, err := scanAdviceSubscription(rows.Scan)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list advice subscriptions: %w", err)
	}
	return records, nil
}

func (r *Repository) GetSubscription(ctx context.Context, id string) (advice.SubscriptionRecord, bool, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return advice.SubscriptionRecord{}, false, errors.New("repository is not initialized")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return advice.SubscriptionRecord{}, false, nil
	}
	row := r.db.SQL.QueryRowContext(ctx, `
		SELECT id, label, price_usd, currency, billing_period_hours, grant_amount,
		       grant_unit, grant_period_hours, grant_source, price_status, verified_at_ms,
		       quality_factor, has_own_pools
		FROM advice_subscriptions
		WHERE id = ?`, id)
	record, err := scanAdviceSubscription(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return advice.SubscriptionRecord{}, false, nil
	}
	if err != nil {
		return advice.SubscriptionRecord{}, false, err
	}
	return record, true, nil
}

func (r *Repository) PutSubscription(ctx context.Context, record advice.SubscriptionRecord) error {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return errors.New("repository is not initialized")
	}
	id := strings.TrimSpace(record.ID)
	if id == "" {
		return errors.New("advice subscription id is required")
	}
	quality := record.QualityFactor
	if quality <= 0 {
		// The panel shows 1 when the operator leaves it blank; storing 0 here
		// would make every weighted comparison zero.
		quality = 1
	}
	now := time.Now().UnixMilli()
	_, err := r.db.SQL.ExecContext(ctx, `
		INSERT INTO advice_subscriptions (
			id, label, price_usd, currency, billing_period_hours, grant_amount,
			grant_unit, grant_period_hours, grant_source, price_status, verified_at_ms,
			quality_factor, has_own_pools, created_at_ms, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			label = excluded.label,
			price_usd = excluded.price_usd,
			currency = excluded.currency,
			billing_period_hours = excluded.billing_period_hours,
			grant_amount = excluded.grant_amount,
			grant_unit = excluded.grant_unit,
			grant_period_hours = excluded.grant_period_hours,
			grant_source = excluded.grant_source,
			price_status = excluded.price_status,
			verified_at_ms = excluded.verified_at_ms,
			quality_factor = excluded.quality_factor,
			has_own_pools = excluded.has_own_pools,
			updated_at_ms = excluded.updated_at_ms`,
		id, strings.TrimSpace(record.Label), nullableFloat(record.PriceUSD), currencyOrDefault(record.Currency),
		record.BillingPeriodHours, nullableFloat(record.GrantAmount), strings.TrimSpace(record.GrantUnit),
		record.GrantPeriodHours, grantSourceOrDefault(record.GrantSource), priceStatusOrDefault(record.PriceStatus),
		nullableInt64(record.VerifiedAtMS), quality, boolToInt(record.HasOwnPools), now, now)
	if err != nil {
		return fmt.Errorf("put advice subscription %q: %w", id, err)
	}
	return nil
}

func (r *Repository) CardSubscription(ctx context.Context, authIndex string) (string, bool, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return "", false, errors.New("repository is not initialized")
	}
	authIndex = strings.TrimSpace(authIndex)
	if authIndex == "" {
		return "", false, nil
	}
	var subscriptionID string
	err := r.db.SQL.QueryRowContext(ctx,
		`SELECT subscription_id FROM advice_card_subscriptions WHERE auth_index = ?`, authIndex).Scan(&subscriptionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("card subscription %q: %w", authIndex, err)
	}
	subscriptionID = strings.TrimSpace(subscriptionID)
	if subscriptionID == "" {
		// A row with no subscription is a card the operator deliberately detached.
		// It is not a link, so it reads as unset rather than as the empty id.
		return "", false, nil
	}
	return subscriptionID, true, nil
}

func (r *Repository) PutCardSubscription(ctx context.Context, authIndex, subscriptionID string) error {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return errors.New("repository is not initialized")
	}
	authIndex = strings.TrimSpace(authIndex)
	if authIndex == "" {
		return errors.New("auth index is required")
	}
	now := time.Now().UnixMilli()
	_, err := r.db.SQL.ExecContext(ctx, `
		INSERT INTO advice_card_subscriptions (auth_index, subscription_id, updated_at_ms)
		VALUES (?, ?, ?)
		ON CONFLICT(auth_index) DO UPDATE SET
			subscription_id = excluded.subscription_id,
			updated_at_ms = excluded.updated_at_ms`,
		authIndex, strings.TrimSpace(subscriptionID), now)
	if err != nil {
		return fmt.Errorf("put card subscription %q: %w", authIndex, err)
	}
	return nil
}

func (r *Repository) ListCatalog(ctx context.Context) ([]advice.CatalogEntry, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.db.SQL.QueryContext(ctx, `
		SELECT provider, plan_id, plan_name, window_kind, period_hours,
		       official_price_usd, official_grant, grant_unit, grant_period_hours,
		       official_source_url, official_checked_on, larger_tier, renewal_at_ms,
		       ownership, plan_name_override, tier_override, price_status, verified_at_ms
		FROM advice_catalog
		ORDER BY provider, plan_id`)
	if err != nil {
		return nil, fmt.Errorf("list advice catalog: %w", err)
	}
	defer rows.Close()

	entries := []advice.CatalogEntry{}
	for rows.Next() {
		var (
			entry       advice.CatalogEntry
			periodHours sql.NullFloat64
			price       sql.NullFloat64
			grant       sql.NullFloat64
			grantPeriod sql.NullFloat64
			renewal     sql.NullInt64
			verified    sql.NullInt64
		)
		if err := rows.Scan(&entry.Provider, &entry.PlanID, &entry.PlanName, &entry.WindowKind,
			&periodHours, &price, &grant, &entry.GrantUnit, &grantPeriod,
			&entry.OfficialSourceURL, &entry.OfficialCheckedOn, &entry.LargerTier, &renewal,
			&entry.Ownership, &entry.PlanNameOverride, &entry.TierOverride, &entry.PriceStatus, &verified); err != nil {
			return nil, fmt.Errorf("scan advice catalog: %w", err)
		}
		entry.PeriodHours = adviceFloatPtr(periodHours)
		entry.OfficialPriceUSD = adviceFloatPtr(price)
		entry.OfficialGrant = adviceFloatPtr(grant)
		entry.GrantPeriodHours = adviceFloatPtr(grantPeriod)
		entry.RenewalAtMS = adviceInt64Ptr(renewal)
		entry.VerifiedAtMS = adviceInt64Ptr(verified)
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list advice catalog: %w", err)
	}
	return entries, nil
}

func (r *Repository) PutCatalog(ctx context.Context, entry advice.CatalogEntry) error {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return errors.New("repository is not initialized")
	}
	provider := strings.TrimSpace(entry.Provider)
	planID := strings.TrimSpace(entry.PlanID)
	if provider == "" || planID == "" {
		return errors.New("advice catalog row needs a provider and a plan id")
	}
	now := time.Now().UnixMilli()
	_, err := r.db.SQL.ExecContext(ctx, `
		INSERT INTO advice_catalog (
			provider, plan_id, plan_name, window_kind, period_hours,
			official_price_usd, official_grant, grant_unit, grant_period_hours,
			official_source_url, official_checked_on, larger_tier, renewal_at_ms,
			ownership, plan_name_override, tier_override, price_status, verified_at_ms, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider, plan_id) DO UPDATE SET
			plan_name = excluded.plan_name,
			window_kind = excluded.window_kind,
			period_hours = excluded.period_hours,
			official_price_usd = excluded.official_price_usd,
			official_grant = excluded.official_grant,
			grant_unit = excluded.grant_unit,
			grant_period_hours = excluded.grant_period_hours,
			official_source_url = excluded.official_source_url,
			official_checked_on = excluded.official_checked_on,
			larger_tier = excluded.larger_tier,
			renewal_at_ms = excluded.renewal_at_ms,
			ownership = excluded.ownership,
			plan_name_override = excluded.plan_name_override,
			tier_override = excluded.tier_override,
			price_status = excluded.price_status,
			verified_at_ms = excluded.verified_at_ms,
			updated_at_ms = excluded.updated_at_ms`,
		provider, planID, strings.TrimSpace(entry.PlanName), strings.TrimSpace(entry.WindowKind),
		nullableFloat(entry.PeriodHours), nullableFloat(entry.OfficialPriceUSD),
		nullableFloat(entry.OfficialGrant), strings.TrimSpace(entry.GrantUnit),
		nullableFloat(entry.GrantPeriodHours), strings.TrimSpace(entry.OfficialSourceURL),
		strings.TrimSpace(entry.OfficialCheckedOn), strings.TrimSpace(entry.LargerTier),
		nullableInt64(entry.RenewalAtMS), ownershipOrDefault(entry.Ownership),
		strings.TrimSpace(entry.PlanNameOverride), strings.TrimSpace(entry.TierOverride),
		priceStatusOrDefault(entry.PriceStatus), nullableInt64(entry.VerifiedAtMS), now)
	if err != nil {
		return fmt.Errorf("put advice catalog %q/%q: %w", provider, planID, err)
	}
	return nil
}

func (r *Repository) GetSettings(ctx context.Context) (advice.Settings, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return advice.Settings{}, errors.New("repository is not initialized")
	}
	var (
		budget    sql.NullFloat64
		factor    float64
		expiring  int
		exhausted int
		stale     int
	)
	err := r.db.SQL.QueryRowContext(ctx, `
		SELECT monthly_budget_usd, next_period_factor, alert_expiring, alert_exhausted, alert_stale
		FROM advice_settings WHERE id = 1`).Scan(&budget, &factor, &expiring, &exhausted, &stale)
	if errors.Is(err, sql.ErrNoRows) {
		return advice.DefaultSettings(), nil
	}
	if err != nil {
		return advice.Settings{}, fmt.Errorf("get advice settings: %w", err)
	}
	return advice.Settings{
		MonthlyBudgetUSD:      adviceFloatPtr(budget),
		NextPeriodUsageFactor: factor,
		Alerts: advice.AlertSwitches{
			Expiring:  expiring != 0,
			Exhausted: exhausted != 0,
			Stale:     stale != 0,
		},
	}, nil
}

func (r *Repository) PutSettings(ctx context.Context, settings advice.Settings) error {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return errors.New("repository is not initialized")
	}
	factor := settings.NextPeriodUsageFactor
	if factor <= 0 {
		factor = advice.DefaultNextPeriodUsageFactor
	}
	now := time.Now().UnixMilli()
	_, err := r.db.SQL.ExecContext(ctx, `
		INSERT INTO advice_settings (
			id, monthly_budget_usd, next_period_factor, alert_expiring, alert_exhausted, alert_stale, updated_at_ms)
		VALUES (1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			monthly_budget_usd = excluded.monthly_budget_usd,
			next_period_factor = excluded.next_period_factor,
			alert_expiring = excluded.alert_expiring,
			alert_exhausted = excluded.alert_exhausted,
			alert_stale = excluded.alert_stale,
			updated_at_ms = excluded.updated_at_ms`,
		nullableFloat(settings.MonthlyBudgetUSD), factor,
		boolToInt(settings.Alerts.Expiring), boolToInt(settings.Alerts.Exhausted), boolToInt(settings.Alerts.Stale), now)
	if err != nil {
		return fmt.Errorf("put advice settings: %w", err)
	}
	return nil
}

func (r *Repository) LatestDaily(ctx context.Context, class advice.Class) (advice.DailyResult, bool, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return advice.DailyResult{}, false, errors.New("repository is not initialized")
	}
	row := r.db.SQL.QueryRowContext(ctx, `
		SELECT day, class, state, closed, gap_side, pick_auth_index, quantity,
		       cost_usd, gain_weighted, basis_json, valid_until_ms
		FROM advice_daily_results
		WHERE class = ?
		ORDER BY day DESC
		LIMIT 1`, string(class))

	var (
		result   advice.DailyResult
		closed   sql.NullInt64
		cost     sql.NullFloat64
		weighted sql.NullFloat64
	)
	err := row.Scan(&result.Day, &result.Class, &result.State, &closed, &result.GapSide,
		&result.PickAuthIndex, &result.Quantity, &cost, &weighted, &result.BasisJSON, &result.ValidUntilMS)
	if errors.Is(err, sql.ErrNoRows) {
		return advice.DailyResult{}, false, nil
	}
	if err != nil {
		return advice.DailyResult{}, false, fmt.Errorf("latest advice result for %s: %w", class, err)
	}
	result.Closed = adviceBoolPtr(closed)
	result.CostUSD = adviceFloatPtr(cost)
	result.GainWeighted = adviceFloatPtr(weighted)
	return result, true, nil
}

func (r *Repository) PutDaily(ctx context.Context, result advice.DailyResult) error {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return errors.New("repository is not initialized")
	}
	if strings.TrimSpace(result.Day) == "" {
		return errors.New("advice result day is required")
	}
	now := time.Now().UnixMilli()
	_, err := r.db.SQL.ExecContext(ctx, `
		INSERT INTO advice_daily_results (
			day, class, state, closed, gap_side, pick_auth_index, quantity,
			cost_usd, gain_weighted, basis_json, valid_until_ms, recorded_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(day, class) DO UPDATE SET
			state = excluded.state,
			closed = excluded.closed,
			gap_side = excluded.gap_side,
			pick_auth_index = excluded.pick_auth_index,
			quantity = excluded.quantity,
			cost_usd = excluded.cost_usd,
			gain_weighted = excluded.gain_weighted,
			basis_json = excluded.basis_json,
			valid_until_ms = excluded.valid_until_ms,
			recorded_at_ms = excluded.recorded_at_ms`,
		result.Day, string(result.Class), string(result.State), nullableBool(result.Closed),
		string(result.GapSide), result.PickAuthIndex, result.Quantity,
		nullableFloat(result.CostUSD), nullableFloat(result.GainWeighted), result.BasisJSON,
		result.ValidUntilMS, now)
	if err != nil {
		return fmt.Errorf("put advice result %s/%s: %w", result.Day, result.Class, err)
	}
	return nil
}

// AddDailyFailure adds to one card's exhausted-quota failure count for a day.
// The count outlives the request detail rows it summarises, so it accumulates
// rather than being replaced.
func (r *Repository) AddDailyFailure(ctx context.Context, day, authIndex string, count int64) error {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return errors.New("repository is not initialized")
	}
	day = strings.TrimSpace(day)
	authIndex = strings.TrimSpace(authIndex)
	if day == "" || authIndex == "" {
		return errors.New("advice failure needs a day and a card")
	}
	if count <= 0 {
		return nil
	}
	now := time.Now().UnixMilli()
	_, err := r.db.SQL.ExecContext(ctx, `
		INSERT INTO advice_daily_failures (day, auth_index, count, updated_at_ms)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(day, auth_index) DO UPDATE SET
			count = advice_daily_failures.count + excluded.count,
			updated_at_ms = excluded.updated_at_ms`,
		day, authIndex, count, now)
	if err != nil {
		return fmt.Errorf("add advice failure %s/%s: %w", day, authIndex, err)
	}
	return nil
}

func (r *Repository) DailyFailures(ctx context.Context, day string) (map[string]int64, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return nil, errors.New("repository is not initialized")
	}
	rows, err := r.db.SQL.QueryContext(ctx,
		`SELECT auth_index, count FROM advice_daily_failures WHERE day = ?`, strings.TrimSpace(day))
	if err != nil {
		return nil, fmt.Errorf("advice failures for %s: %w", day, err)
	}
	defer rows.Close()

	counts := map[string]int64{}
	for rows.Next() {
		var authIndex string
		var count int64
		if err := rows.Scan(&authIndex, &count); err != nil {
			return nil, fmt.Errorf("scan advice failure: %w", err)
		}
		counts[authIndex] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("advice failures for %s: %w", day, err)
	}
	return counts, nil
}

// scanAdviceSubscription adapts one row to the domain record, so the two readers
// above cannot disagree about a column order or a default.
func scanAdviceSubscription(scan func(...any) error) (advice.SubscriptionRecord, error) {
	var (
		record      advice.SubscriptionRecord
		price       sql.NullFloat64
		grant       sql.NullFloat64
		verified    sql.NullInt64
		hasOwnPools int
	)
	if err := scan(&record.ID, &record.Label, &price, &record.Currency, &record.BillingPeriodHours,
		&grant, &record.GrantUnit, &record.GrantPeriodHours, &record.GrantSource,
		&record.PriceStatus, &verified, &record.QualityFactor, &hasOwnPools); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return advice.SubscriptionRecord{}, err
		}
		return advice.SubscriptionRecord{}, fmt.Errorf("scan advice subscription: %w", err)
	}
	record.PriceUSD = adviceFloatPtr(price)
	record.GrantAmount = adviceFloatPtr(grant)
	record.VerifiedAtMS = adviceInt64Ptr(verified)
	record.HasOwnPools = hasOwnPools != 0
	return record, nil
}

func nullableFloat(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableBool(value *bool) any {
	if value == nil {
		return nil
	}
	return boolToInt(*value)
}

func adviceFloatPtr(value sql.NullFloat64) *float64 {
	if !value.Valid {
		return nil
	}
	copied := value.Float64
	return &copied
}

func adviceInt64Ptr(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	copied := value.Int64
	return &copied
}

func adviceBoolPtr(value sql.NullInt64) *bool {
	if !value.Valid {
		return nil
	}
	result := value.Int64 != 0
	return &result
}

func currencyOrDefault(value string) string {
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		return trimmed
	}
	return "USD"
}

func grantSourceOrDefault(value advice.GrantSource) string {
	if value == advice.GrantSourceOfficial {
		return string(advice.GrantSourceOfficial)
	}
	return string(advice.GrantSourceOperator)
}

func priceStatusOrDefault(value advice.PriceStatus) string {
	switch value {
	case advice.PriceManual, advice.PriceVerified:
		return string(value)
	default:
		return string(advice.PriceUnset)
	}
}

func ownershipOrDefault(value advice.Ownership) string {
	if value == advice.OwnershipPersonal {
		return string(advice.OwnershipPersonal)
	}
	return string(advice.OwnershipCompany)
}
