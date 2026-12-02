package api

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
)

/**
 * The subscription advice section's three write endpoints.
 *
 * They change only OMC's own tables (migration 073) and never CPA's
 * configuration, routing or credentials: the advice section is advice, and the
 * operator decides what to do with it. Each handler validates the frozen wire
 * contract (the same SettingsPutRequest / PricesPutRequest / CatalogPutRequest
 * the console type file exports), writes through the advice.Store seam, and
 * records an audit event before and after the write so a change that failed
 * halfway still leaves a trace.
 *
 * The thresholds a class is judged by are deliberately unreadable here: they are
 * compile-time limits (internal/advice/limits.go), not settings, so a body that
 * tries to name one is rejected as an unknown field rather than silently
 * ignored.
 *
 * Routing belongs to P8; this file only provides the implementations.
 */

// SettingsPutRequest is the PUT /settings body (contract: SettingsPutRequest).
// It carries no threshold: those live in code, not in a stored row.
type SettingsPutRequest struct {
	MonthlyBudgetUSD *float64      `json:"monthly_budget_usd"`
	NextPeriod       string        `json:"next_period"`
	Alerts           alertSwitches `json:"alerts"`
}

type alertSwitches struct {
	Expiring  bool `json:"expiring"`
	Exhausted bool `json:"exhausted"`
	Stale     bool `json:"stale"`
}

// SubscriptionInput is one subscription's price and granted amount, saved once
// however many cards share it (AC-60).
type SubscriptionInput struct {
	ID                 *string  `json:"id"`
	Label              string   `json:"label"`
	PriceUSD           *float64 `json:"price_usd"`
	Currency           string   `json:"currency"`
	BillingPeriodHours float64  `json:"billing_period_hours"`
	GrantAmount        *float64 `json:"grant_amount"`
	GrantUnit          string   `json:"grant_unit"`
	GrantPeriodHours   float64  `json:"grant_period_hours"`
	QualityFactor      *float64 `json:"quality_factor"`
	PriceStatus        string   `json:"price_status"`
	VerifiedAtMS       *int64   `json:"verified_at_ms"`
}

// PriceCardInput is one card's link to a subscription. A new subscription
// created from this card's row is seeded from the amounts here when the
// subscription itself left them empty.
type PriceCardInput struct {
	AuthIndex          string   `json:"auth_index"`
	PriceUSD           *float64 `json:"price_usd"`
	Currency           string   `json:"currency"`
	BillingPeriodHours float64  `json:"billing_period_hours"`
	GrantAmount        *float64 `json:"grant_amount"`
	GrantUnit          string   `json:"grant_unit"`
	GrantPeriodHours   float64  `json:"grant_period_hours"`
	QualityFactor      *float64 `json:"quality_factor"`
	SubscriptionID     *string  `json:"subscription_id"`
}

// PricesPutRequest is the PUT /prices body (contract: PricesPutRequest).
type PricesPutRequest struct {
	Subscriptions    []SubscriptionInput `json:"subscriptions"`
	Cards            []PriceCardInput    `json:"cards"`
	NewSubscriptions []SubscriptionInput `json:"new_subscriptions"`
}

// CatalogEntryInput is one catalog row's corrections. The official default is
// not sent back: the server looks it up by provider and plan id (AC-59).
type CatalogEntryInput struct {
	Provider         string   `json:"provider"`
	PlanID           string   `json:"plan_id"`
	PlanNameOverride string   `json:"plan_name_override"`
	TierOverride     string   `json:"tier_override"`
	LargerTier       string   `json:"larger_tier"`
	RenewalAtMS      *int64   `json:"renewal_at_ms"`
	Ownership        string   `json:"ownership"`
	PriceUSD         *float64 `json:"price_usd"`
	GrantAmount      *float64 `json:"grant_amount"`
	GrantUnit        string   `json:"grant_unit"`
	GrantPeriodHours float64  `json:"grant_period_hours"`
	PriceStatus      string   `json:"price_status"`
	VerifiedAtMS     *int64   `json:"verified_at_ms"`
}

// CatalogPutRequest is the PUT /catalog body (contract: CatalogPutRequest).
type CatalogPutRequest struct {
	Entries []CatalogEntryInput `json:"entries"`
}

const (
	maxSettingsWriteBytes = 16 << 10
	maxPricesWriteBytes   = 1 << 20
	maxCatalogWriteBytes  = 1 << 20
)

// putSubscriptionAdviceSettings writes the budget, next-period expectation and
// alert switches. A body that names a threshold is refused: the thresholds are
// not settings.
func (h *Handler) putSubscriptionAdviceSettings(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if !h.requireSubscriptionAdviceStore(writer) {
		return
	}
	var body SettingsPutRequest
	if decodeManagementJSON(writer, request, maxSettingsWriteBytes, &body) != nil {
		return
	}
	if body.MonthlyBudgetUSD != nil && *body.MonthlyBudgetUSD < 0 {
		writeError(writer, http.StatusBadRequest, "monthly budget cannot be negative")
		return
	}
	factor, err := nextPeriodFactor(body.NextPeriod)
	if err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	settings := advice.Settings{
		MonthlyBudgetUSD:      body.MonthlyBudgetUSD,
		NextPeriodUsageFactor: factor,
		Alerts: advice.AlertSwitches{
			Expiring:  body.Alerts.Expiring,
			Exhausted: body.Alerts.Exhausted,
			Stale:     body.Alerts.Stale,
		},
	}
	prior, err := h.repo.GetSettings(request.Context())
	if err != nil {
		writeInternalError(writer, fmt.Errorf("read subscription advice settings: %w", err))
		return
	}
	details := settingsChanges(settings, prior)
	if !h.auditSubscriptionAdviceWrite(writer, request, "settings", details) {
		return
	}
	if err := h.repo.PutSettings(request.Context(), settings); err != nil {
		writeInternalError(writer, fmt.Errorf("save subscription advice settings: %w", err))
		return
	}
	_ = h.recordAudit(request, "subscription_advice.settings", "subscription_advice", "settings", "success", details)
	writeJSON(writer, http.StatusOK, map[string]any{"saved": true})
}

// putSubscriptionAdvicePrices writes each subscription's price and grant once,
// plus each card's subscription link. Cards that share a subscription point at
// one id, so its price and grant are recorded once, not per card (AC-60).
func (h *Handler) putSubscriptionAdvicePrices(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if !h.requireSubscriptionAdviceStore(writer) {
		return
	}
	var body PricesPutRequest
	if decodeManagementJSON(writer, request, maxPricesWriteBytes, &body) != nil {
		return
	}

	// Validate everything up front so a bad row rejects the whole save instead
	// of leaving half a panel persisted.
	if err := validateSubscriptionInputs(body.Subscriptions); err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateSubscriptionInputs(body.NewSubscriptions); err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	if err := validatePriceCards(body.Cards); err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}

	// Existing subscriptions keep their id; a new subscription with no id gets
	// one from OMC, and is paired with the card that chose "new subscription"
	// (a card whose subscription_id is null) in request order.
	records := make(map[string]advice.SubscriptionRecord, len(body.Subscriptions)+len(body.NewSubscriptions))
	newOrder := make([]string, 0, len(body.NewSubscriptions))
	seedable := map[string]bool{}
	for _, input := range body.Subscriptions {
		if input.ID == nil || strings.TrimSpace(*input.ID) == "" {
			writeError(writer, http.StatusBadRequest, "each existing subscription needs an id")
			return
		}
		rec, err := subscriptionRecord(*input.ID, input)
		if err != nil {
			writeError(writer, http.StatusBadRequest, err.Error())
			return
		}
		records[rec.ID] = rec
	}
	for _, input := range body.NewSubscriptions {
		id := strings.TrimSpace(derefString(input.ID))
		if id == "" {
			id = uuid.NewString()
		}
		rec, err := subscriptionRecord(id, input)
		if err != nil {
			writeError(writer, http.StatusBadRequest, err.Error())
			return
		}
		records[id] = rec
		newOrder = append(newOrder, id)
		// A brand-new subscription whose amounts are all empty can borrow them
		// from the card row the operator filled, so a purchase entered from the
		// card is not lost.
		seedable[id] = rec.PriceUSD == nil && rec.GrantAmount == nil &&
			rec.BillingPeriodHours == 0 && rec.GrantPeriodHours == 0
	}

	links := make(map[string]string, len(body.Cards))
	priorLinks := make(map[string]string, len(body.Cards))
	nextNew := 0
	for _, card := range body.Cards {
		authIndex := strings.TrimSpace(card.AuthIndex)
		subID := strings.TrimSpace(derefString(card.SubscriptionID))
		if subID == "" && nextNew < len(newOrder) {
			subID = newOrder[nextNew]
			nextNew++
			if seedable[subID] {
				records[subID] = seedFromCard(records[subID], card)
			}
		}
		// An empty subID is ownership the operator has not confirmed; the reader
		// treats it as unknown and refuses to quote a quantity (AC-60), so it is
		// stored as a deliberate blank, not guessed into the last subscription.
		links[authIndex] = subID
	}
	// The audit names what changed, not what was resubmitted, so it needs the
	// stored state to compare against. A read that fails aborts the write rather
	// than recording change details it could not compute.
	priorRecords := make(map[string]advice.SubscriptionRecord, len(records))
	for id := range records {
		existing, found, err := h.repo.GetSubscription(request.Context(), id)
		if err != nil {
			writeInternalError(writer, fmt.Errorf("read subscription %q: %w", id, err))
			return
		}
		if found {
			priorRecords[id] = existing
		}
	}
	for authIndex := range links {
		priorID, found, err := h.repo.CardSubscription(request.Context(), authIndex)
		if err != nil {
			writeInternalError(writer, fmt.Errorf("read card subscription %q: %w", authIndex, err))
			return
		}
		if found {
			priorLinks[authIndex] = priorID
		}
	}

	details := pricesChanges(records, priorRecords, links, priorLinks)
	if !h.auditSubscriptionAdviceWrite(writer, request, "prices", details) {
		return
	}
	for _, rec := range records {
		if err := h.repo.PutSubscription(request.Context(), rec); err != nil {
			writeInternalError(writer, fmt.Errorf("save subscription %q: %w", rec.ID, err))
			return
		}
	}
	for authIndex, subID := range links {
		if err := h.repo.PutCardSubscription(request.Context(), authIndex, subID); err != nil {
			writeInternalError(writer, fmt.Errorf("link card %q: %w", authIndex, err))
			return
		}
	}
	_ = h.recordAudit(request, "subscription_advice.prices", "subscription_advice", "prices", "success", details)
	writeJSON(writer, http.StatusOK, map[string]any{"saved": true, "subscriptions": len(records), "cards": len(links)})
}

// putSubscriptionAdviceCatalog writes one type's operator corrections, keeping
// the vendor default for any amount the operator left empty.
func (h *Handler) putSubscriptionAdviceCatalog(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if !h.requireSubscriptionAdviceStore(writer) {
		return
	}
	var body CatalogPutRequest
	if decodeManagementJSON(writer, request, maxCatalogWriteBytes, &body) != nil {
		return
	}
	entries := make([]advice.CatalogEntry, 0, len(body.Entries))
	for _, input := range body.Entries {
		entry, err := catalogEntry(input)
		if err != nil {
			writeError(writer, http.StatusBadRequest, err.Error())
			return
		}
		entries = append(entries, entry)
	}
	// The persisted row is the baseline for "what changed": an empty operator
	// field means "keep the vendor default", so comparing against the input
	// would report every untouched row as a change.
	priorCatalog := make(map[string]advice.CatalogEntry, len(entries))
	stored, err := h.repo.ListCatalog(request.Context())
	if err != nil {
		writeInternalError(writer, fmt.Errorf("read catalog: %w", err))
		return
	}
	for _, row := range stored {
		priorCatalog[row.Provider+"/"+row.PlanID] = row
	}
	details := catalogChanges(entries, priorCatalog)
	if !h.auditSubscriptionAdviceWrite(writer, request, "catalog", details) {
		return
	}
	for _, entry := range entries {
		if err := h.repo.PutCatalog(request.Context(), entry); err != nil {
			writeInternalError(writer, fmt.Errorf("save catalog %q/%q: %w", entry.Provider, entry.PlanID, err))
			return
		}
	}
	_ = h.recordAudit(request, "subscription_advice.catalog", "subscription_advice", "catalog", "success", details)
	writeJSON(writer, http.StatusOK, map[string]any{"saved": true, "entries": len(entries)})
}

// requireSubscriptionAdviceStore refuses the write when there is no database,
// the same way every other management write does, rather than dereferencing a
// nil repository.
func (h *Handler) requireSubscriptionAdviceStore(writer http.ResponseWriter) bool {
	if h.repo == nil || h.repo.SQL() == nil {
		writeError(writer, http.StatusServiceUnavailable, "database is unavailable")
		return false
	}
	return true
}

// auditSubscriptionAdviceWrite records the attempt and reports whether the
// caller may continue. An advice write whose audit record cannot be written does
// not proceed, matching the management writes' audit-first rule.
func (h *Handler) auditSubscriptionAdviceWrite(writer http.ResponseWriter, request *http.Request, targetID string, details map[string]any) bool {
	if err := h.recordAudit(request, "subscription_advice."+targetID, "subscription_advice", targetID, "attempt", details); err != nil {
		writeError(writer, http.StatusInternalServerError, "audit log failure; subscription advice save aborted")
		return false
	}
	return true
}

// subscriptionRecord validates one subscription input and maps it onto the
// domain record. Quality defaults to 1 (the panel's blank) rather than 0.
func subscriptionRecord(id string, input SubscriptionInput) (advice.SubscriptionRecord, error) {
	if err := nonNegativeAmount("price_usd", input.PriceUSD); err != nil {
		return advice.SubscriptionRecord{}, err
	}
	if err := nonNegativeAmount("grant_amount", input.GrantAmount); err != nil {
		return advice.SubscriptionRecord{}, err
	}
	if input.BillingPeriodHours < 0 {
		return advice.SubscriptionRecord{}, errors.New("billing_period_hours cannot be negative")
	}
	if input.GrantPeriodHours < 0 {
		return advice.SubscriptionRecord{}, errors.New("grant_period_hours cannot be negative")
	}
	quality, err := qualityFactor(input.QualityFactor)
	if err != nil {
		return advice.SubscriptionRecord{}, err
	}
	status, err := normalizePriceStatus(input.PriceStatus)
	if err != nil {
		return advice.SubscriptionRecord{}, err
	}
	return advice.SubscriptionRecord{
		ID:                 strings.TrimSpace(id),
		Label:              strings.TrimSpace(input.Label),
		PriceUSD:           input.PriceUSD,
		Currency:           input.Currency,
		BillingPeriodHours: input.BillingPeriodHours,
		GrantAmount:        input.GrantAmount,
		GrantUnit:          strings.TrimSpace(input.GrantUnit),
		GrantPeriodHours:   input.GrantPeriodHours,
		QualityFactor:      quality,
		PriceStatus:        status,
		VerifiedAtMS:       verifiedAt(status, input.VerifiedAtMS),
	}, nil
}

// seedFromCard fills an empty new subscription from the card row the operator
// filled, so a purchase entered from its card still has its price and grant.
func seedFromCard(rec advice.SubscriptionRecord, card PriceCardInput) advice.SubscriptionRecord {
	if card.PriceUSD != nil {
		rec.PriceUSD = card.PriceUSD
	}
	if strings.TrimSpace(card.Currency) != "" {
		rec.Currency = card.Currency
	}
	if card.BillingPeriodHours > 0 {
		rec.BillingPeriodHours = card.BillingPeriodHours
	}
	if card.GrantAmount != nil {
		rec.GrantAmount = card.GrantAmount
	}
	if strings.TrimSpace(card.GrantUnit) != "" {
		rec.GrantUnit = card.GrantUnit
	}
	if card.GrantPeriodHours > 0 {
		rec.GrantPeriodHours = card.GrantPeriodHours
	}
	if card.QualityFactor != nil {
		rec.QualityFactor = *card.QualityFactor
	}
	return rec
}

// catalogEntry maps one input onto a catalog row. The official default is read
// from the researched table by provider and plan id, never from the request, and
// an empty operator amount keeps it.
func catalogEntry(input CatalogEntryInput) (advice.CatalogEntry, error) {
	provider := strings.TrimSpace(input.Provider)
	planID := strings.TrimSpace(input.PlanID)
	if provider == "" || planID == "" {
		return advice.CatalogEntry{}, errors.New("each catalog entry needs a provider and a plan id")
	}
	if err := nonNegativeAmount("price_usd", input.PriceUSD); err != nil {
		return advice.CatalogEntry{}, err
	}
	if err := nonNegativeAmount("grant_amount", input.GrantAmount); err != nil {
		return advice.CatalogEntry{}, err
	}
	if input.GrantPeriodHours < 0 {
		return advice.CatalogEntry{}, errors.New("grant_period_hours cannot be negative")
	}
	status, err := normalizePriceStatus(input.PriceStatus)
	if err != nil {
		return advice.CatalogEntry{}, err
	}
	ownership, err := normalizeOwnership(input.Ownership)
	if err != nil {
		return advice.CatalogEntry{}, err
	}
	// The official default is the floor: it is what the row carries when the
	// operator leaves an amount empty, and it always brings its source and date.
	official, _ := advice.CatalogDefault(provider, planID)
	entry := advice.CatalogEntry{
		Provider:          provider,
		PlanID:            planID,
		PlanName:          official.PlanName,
		WindowKind:        official.WindowKind,
		PeriodHours:       official.PeriodHours,
		OfficialPriceUSD:  official.OfficialPriceUSD,
		OfficialGrant:     official.OfficialGrant,
		GrantUnit:         official.GrantUnit,
		GrantPeriodHours:  official.GrantPeriodHours,
		OfficialSourceURL: official.OfficialSourceURL,
		OfficialCheckedOn: official.OfficialCheckedOn,
		LargerTier:        strings.TrimSpace(input.LargerTier),
		RenewalAtMS:       input.RenewalAtMS,
		Ownership:         ownership,
		PlanNameOverride:  strings.TrimSpace(input.PlanNameOverride),
		TierOverride:      strings.TrimSpace(input.TierOverride),
		PriceStatus:       status,
		VerifiedAtMS:      verifiedAt(status, input.VerifiedAtMS),
	}
	// An operator amount overrides the default; an empty one keeps it.
	if input.PriceUSD != nil {
		entry.OfficialPriceUSD = input.PriceUSD
	}
	if input.GrantAmount != nil {
		entry.OfficialGrant = input.GrantAmount
	}
	if strings.TrimSpace(input.GrantUnit) != "" {
		entry.GrantUnit = strings.TrimSpace(input.GrantUnit)
	}
	if input.GrantPeriodHours > 0 {
		hours := input.GrantPeriodHours
		entry.GrantPeriodHours = &hours
	}
	return entry, nil
}

func validateSubscriptionInputs(inputs []SubscriptionInput) error {
	for _, input := range inputs {
		if _, err := subscriptionRecord("placeholder", input); err != nil {
			return err
		}
	}
	return nil
}

func validatePriceCards(cards []PriceCardInput) error {
	for _, card := range cards {
		if strings.TrimSpace(card.AuthIndex) == "" {
			return errors.New("each card needs an auth index")
		}
		if err := nonNegativeAmount("price_usd", card.PriceUSD); err != nil {
			return err
		}
		if err := nonNegativeAmount("grant_amount", card.GrantAmount); err != nil {
			return err
		}
		if card.BillingPeriodHours < 0 {
			return errors.New("billing_period_hours cannot be negative")
		}
		if card.GrantPeriodHours < 0 {
			return errors.New("grant_period_hours cannot be negative")
		}
		if card.QualityFactor != nil && *card.QualityFactor <= 0 {
			return errors.New("quality_factor must be greater than zero")
		}
	}
	return nil
}

func nonNegativeAmount(label string, value *float64) error {
	if value != nil && *value < 0 {
		return fmt.Errorf("%s cannot be negative", label)
	}
	return nil
}

func qualityFactor(value *float64) (float64, error) {
	if value == nil {
		return 1, nil
	}
	if *value <= 0 {
		return 0, errors.New("quality_factor must be greater than zero")
	}
	return *value, nil
}

func nextPeriodFactor(period string) (float64, error) {
	switch strings.TrimSpace(period) {
	case "", "same":
		return advice.DefaultNextPeriodUsageFactor, nil
	case "more":
		return 1.25, nil
	case "double":
		return 2, nil
	default:
		return 0, errors.New("next_period must be same, more or double")
	}
}

func normalizePriceStatus(value string) (advice.PriceStatus, error) {
	switch advice.PriceStatus(strings.TrimSpace(value)) {
	case "", advice.PriceUnset:
		return advice.PriceUnset, nil
	case advice.PriceManual:
		return advice.PriceManual, nil
	case advice.PriceVerified:
		return advice.PriceVerified, nil
	default:
		return "", errors.New("price_status must be unset, manual or verified")
	}
}

func normalizeOwnership(value string) (advice.Ownership, error) {
	switch advice.Ownership(strings.TrimSpace(value)) {
	case "", advice.OwnershipCompany:
		return advice.OwnershipCompany, nil
	case advice.OwnershipPersonal:
		return advice.OwnershipPersonal, nil
	default:
		return "", errors.New("ownership must be company or personal")
	}
}

// verifiedAt keeps a verified price's check time honest: if the operator marks a
// price verified without naming when, the save time stands in for it.
func verifiedAt(status advice.PriceStatus, atMS *int64) *int64 {
	if status != advice.PriceVerified || atMS != nil {
		return atMS
	}
	now := time.Now().UnixMilli()
	return &now
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// settingsChanges is the audit detail for one settings save: only the settings
// whose stored value the request actually changes, each with its new value.
// Auditing the whole body would record "the operator resubmitted the panel" on
// every save rather than "the budget moved from 200 to 250".
func settingsChanges(next, prior advice.Settings) map[string]any {
	changes := map[string]any{}
	if budgetChanged(next.MonthlyBudgetUSD, prior.MonthlyBudgetUSD) {
		changes["budget_usd"] = floatValue(next.MonthlyBudgetUSD)
	}
	if next.NextPeriodUsageFactor != prior.NextPeriodUsageFactor {
		changes["next_period_factor"] = next.NextPeriodUsageFactor
	}
	alerts := map[string]bool{}
	if next.Alerts.Expiring != prior.Alerts.Expiring {
		alerts["expiring"] = next.Alerts.Expiring
	}
	if next.Alerts.Exhausted != prior.Alerts.Exhausted {
		alerts["exhausted"] = next.Alerts.Exhausted
	}
	if next.Alerts.Stale != prior.Alerts.Stale {
		alerts["stale"] = next.Alerts.Stale
	}
	if len(alerts) > 0 {
		changes["alerts"] = alerts
	}
	return changes
}

// pricesChanges reports each subscription whose price, grant, quality or status
// moved, plus each card whose subscription link changed. A subscription or card
// the store has never seen is new, so all of its values count as changes.
func pricesChanges(next, prior map[string]advice.SubscriptionRecord, links, priorLinks map[string]string) map[string]any {
	changedSubs := make([]map[string]any, 0, len(next))
	for _, id := range sortedKeys(next) {
		rec := next[id]
		existing, _ := prior[id]
		fields := subscriptionChanges(rec, existing)
		if len(fields) == 0 {
			continue
		}
		fields["subscription_id"] = id
		changedSubs = append(changedSubs, fields)
	}
	changedCards := make([]map[string]any, 0, len(links))
	for _, authIndex := range sortedKeys(links) {
		subID := links[authIndex]
		priorID := priorLinks[authIndex]
		if subID == priorID {
			continue
		}
		changedCards = append(changedCards, map[string]any{
			"auth_index": authIndex,
			"from":       priorLinkValue(priorID),
			"to":         linkValue(subID),
		})
	}
	changes := map[string]any{}
	if len(changedSubs) > 0 {
		changes["subscriptions"] = changedSubs
	}
	if len(changedCards) > 0 {
		changes["cards"] = changedCards
	}
	return changes
}

// catalogChanges reports each catalog row whose operator-owned fields moved,
// with the vendor default and its source for the corrected row. A value the
// operator left empty keeps the stored value, so it is not a change here.
func catalogChanges(next []advice.CatalogEntry, prior map[string]advice.CatalogEntry) map[string]any {
	changed := make([]map[string]any, 0, len(next))
	for _, entry := range next {
		key := entry.Provider + "/" + entry.PlanID
		fields := catalogEntryChanges(entry, prior[key])
		if len(fields) == 0 {
			continue
		}
		fields["provider"] = entry.Provider
		fields["plan_id"] = entry.PlanID
		changed = append(changed, fields)
	}
	if len(changed) == 0 {
		return map[string]any{}
	}
	return map[string]any{"entries": changed}
}

func subscriptionChanges(next, prior advice.SubscriptionRecord) map[string]any {
	fields := map[string]any{}
	if !equalFloatPtr(next.PriceUSD, prior.PriceUSD) {
		fields["price"] = map[string]any{
			"usd":          floatValue(next.PriceUSD),
			"currency":     currencyOrDefaultValue(next.Currency),
			"period_hours": next.BillingPeriodHours,
		}
	}
	if !equalFloatPtr(next.GrantAmount, prior.GrantAmount) || next.GrantUnit != prior.GrantUnit || next.GrantPeriodHours != prior.GrantPeriodHours {
		fields["grant"] = map[string]any{
			"amount":       floatValue(next.GrantAmount),
			"unit":         next.GrantUnit,
			"period_hours": next.GrantPeriodHours,
		}
	}
	if next.QualityFactor != prior.QualityFactor {
		fields["quality_factor"] = next.QualityFactor
	}
	nextStatus := priceStatusOrDefaultValue(next.PriceStatus)
	if nextStatus != priceStatusOrDefaultValue(prior.PriceStatus) {
		fields["price_status"] = string(nextStatus)
	}
	return fields
}

func catalogEntryChanges(next, prior advice.CatalogEntry) map[string]any {
	fields := map[string]any{}
	if next.Ownership != prior.Ownership {
		fields["ownership"] = string(next.Ownership)
	}
	if !equalFloatPtr(next.OfficialPriceUSD, prior.OfficialPriceUSD) || prior.Provider == "" {
		fields["price"] = map[string]any{"usd": floatValue(next.OfficialPriceUSD)}
	}
	if !equalFloatPtr(next.OfficialGrant, prior.OfficialGrant) || next.GrantUnit != prior.GrantUnit || !equalFloatPtr(next.GrantPeriodHours, prior.GrantPeriodHours) {
		fields["grant"] = map[string]any{
			"amount":       floatValue(next.OfficialGrant),
			"unit":         next.GrantUnit,
			"period_hours": floatValue(next.GrantPeriodHours),
		}
	}
	if next.PlanNameOverride != prior.PlanNameOverride {
		fields["plan_name_override"] = next.PlanNameOverride
	}
	if next.TierOverride != prior.TierOverride {
		fields["tier_override"] = next.TierOverride
	}
	if next.LargerTier != prior.LargerTier {
		fields["larger_tier"] = next.LargerTier
	}
	if !equalInt64Ptr(next.RenewalAtMS, prior.RenewalAtMS) {
		fields["renewal_at_ms"] = int64PtrValue(next.RenewalAtMS)
	}
	if priceStatusOrDefaultValue(next.PriceStatus) != priceStatusOrDefaultValue(prior.PriceStatus) {
		fields["price_status"] = string(priceStatusOrDefaultValue(next.PriceStatus))
	}
	if next.OfficialSourceURL != prior.OfficialSourceURL || prior.Provider == "" {
		fields["source_url"] = next.OfficialSourceURL
		fields["checked_on"] = next.OfficialCheckedOn
	}
	return fields
}

func linkValue(subID string) string {
	if subID == "" {
		return "unconfirmed"
	}
	return subID
}

func priorLinkValue(subID string) any {
	if subID == "" {
		return nil
	}
	return subID
}

func budgetChanged(next, prior *float64) bool {
	return !equalFloatPtr(next, prior)
}

func equalFloatPtr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func equalInt64Ptr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func floatValue(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func int64PtrValue(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func currencyOrDefaultValue(value string) string {
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		return trimmed
	}
	return "USD"
}

func priceStatusOrDefaultValue(value advice.PriceStatus) advice.PriceStatus {
	switch value {
	case advice.PriceManual, advice.PriceVerified:
		return value
	default:
		return advice.PriceUnset
	}
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
