package demo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// seedSubscriptionAdvice gives the subscription-advice section something to show.
//
// The advice package is a projection over what a deployment already holds: the
// discovered roster, the stored whole-card quota readings, the recorded usage and
// the operator's own subscriptions. The demonstration already seeds traffic for
// the dashboard, but none of it reached those inputs, so the main read answered
// `readings_absent` and the page had nothing to draw. This fills the inputs with
// fake data through the product's own storage writes, so the demonstration
// renders a real verdict rather than an empty state.
//
// It is synthetic throughout: the prices, grants and cards are illustrative
// numbers on the fixture's own anonymous auth indexes, and nothing here contacts
// a gateway or writes CPA (AC-20). It is deliberately small: enough material for
// two classes, one spent card and one unclassified provider, not a full month of
// realistic history - the browser probe is what proves the page reads it.
func seedSubscriptionAdvice(ctx context.Context, repo *repository.Repository, now time.Time) error {
	if repo == nil {
		return errors.New("demo advice seed requires a repository")
	}
	now = now.UTC()
	if err := seedAdviceRoster(ctx, repo, now); err != nil {
		return err
	}
	if err := seedAdviceSubscriptions(ctx, repo, now); err != nil {
		return err
	}
	return seedAdviceObservations(ctx, repo, now)
}

// adviceCard is one demonstration credential's advice identity and the class its
// provider maps into.
type adviceCard struct {
	authIndex string
	provider  string
	name      string
	models    []string
}

// demoAdviceCards covers both classes and one unclassified provider: codex and
// claude are planning, antigravity and kimi are labour, and gemini has no mapping
// so it stays visible outside both.
func demoAdviceCards() []adviceCard {
	return []adviceCard{
		{authIndex: "auth-codex-01", provider: "codex", name: "Codex · team primary", models: []string{"gpt-5-codex", "gpt-5"}},
		{authIndex: "auth-codex-02", provider: "codex", name: "Codex · overflow seat", models: []string{"gpt-5-codex", "gpt-5"}},
		{authIndex: "auth-claude-01", provider: "claude", name: "Claude · work", models: []string{"claude-sonnet-5", "claude-opus-5.5"}},
		{authIndex: "auth-antigravity-01", provider: "antigravity", name: "Antigravity · studio", models: []string{"gemini-3-pro-preview"}},
		{authIndex: "auth-kimi-01", provider: "kimi", name: "Kimi · coding plan", models: []string{"kimi-k3"}},
		{authIndex: "auth-gemini-01", provider: "gemini", name: "Gemini · long context", models: []string{"gemini-3.7-flash"}},
	}
}

// seedAdviceRoster writes the cards straight into the resource table. The
// application's real start-up discovers them through CPA; the fixture writes the
// same rows so the seed works without a running gateway, and the advice reads the
// table either way.
func seedAdviceRoster(ctx context.Context, repo *repository.Repository, now time.Time) error {
	resources := make([]domain.DiscoveredResource, 0, len(demoAdviceCards()))
	for _, card := range demoAdviceCards() {
		resources = append(resources, domain.DiscoveredResource{
			InstanceID:      instanceID,
			ResourceKey:     "auth-index:auth-file:" + card.authIndex,
			CPAResourceType: "auth-file",
			CPAAuthIndex:    card.authIndex,
			CPAResourceName: card.name,
			CPADriver:       card.provider,
			Status:          domain.ResourceStatusUnclaimed,
			LastSeenAt:      now,
			CreatedAt:       now,
			UpdatedAt:       now,
			Details:         domain.ResourceDetails{Models: card.models},
		})
	}
	if _, err := repo.UpsertDiscoveredResources(ctx, instanceID, resources, now, false); err != nil {
		return fmt.Errorf("seed advice roster: %w", err)
	}
	return nil
}

// adviceSubscription is one fake purchase. Two codex cards share the first, so
// the split counts one grant for two cards - the demonstration's "one
// subscription, two cards".
type adviceSubscription struct {
	id          string
	label       string
	priceUSD    float64
	grant       float64
	periodHours float64
	priceStatus advice.PriceStatus
	linkedCards []string
}

func demoAdviceSubscriptions() []adviceSubscription {
	const week = 168.0
	return []adviceSubscription{
		{id: "demo-sub-codex-team", label: "ChatGPT Team · planning", priceUSD: 30, grant: 1_200_000, periodHours: week, priceStatus: advice.PriceVerified,
			linkedCards: []string{"auth-codex-01", "auth-codex-02"}},
		{id: "demo-sub-claude", label: "Claude Max · planning", priceUSD: 100, grant: 900_000, periodHours: week, priceStatus: advice.PriceManual,
			linkedCards: []string{"auth-claude-01"}},
		{id: "demo-sub-antigravity", label: "Antigravity · labour", priceUSD: 20, grant: 600_000, periodHours: week, priceStatus: advice.PriceManual,
			linkedCards: []string{"auth-antigravity-01"}},
	}
}

func seedAdviceSubscriptions(ctx context.Context, repo *repository.Repository, now time.Time) error {
	verifiedAt := now.UnixMilli()
	for _, sub := range demoAdviceSubscriptions() {
		record := advice.SubscriptionRecord{
			ID:                 sub.id,
			Label:              sub.label,
			PriceUSD:           demoFloat(sub.priceUSD),
			Currency:           "USD",
			BillingPeriodHours: sub.periodHours,
			GrantAmount:        demoFloat(sub.grant),
			GrantUnit:          "tokens",
			GrantPeriodHours:   sub.periodHours,
			GrantSource:        advice.GrantSourceOperator,
			PriceStatus:        sub.priceStatus,
			VerifiedAtMS:       &verifiedAt,
			QualityFactor:      1,
		}
		if err := repo.PutSubscription(ctx, record); err != nil {
			return fmt.Errorf("seed advice subscription %q: %w", sub.id, err)
		}
		for _, card := range sub.linkedCards {
			if err := repo.PutCardSubscription(ctx, card, sub.id); err != nil {
				return fmt.Errorf("link advice card %q to %q: %w", card, sub.id, err)
			}
		}
	}
	settings := advice.DefaultSettings()
	settings.MonthlyBudgetUSD = demoFloat(500)
	if err := repo.PutSettings(ctx, settings); err != nil {
		return fmt.Errorf("seed advice settings: %w", err)
	}
	return nil
}

// adviceReading is one fake whole-card window. `used` at 100 is "used up", which
// the vacuum timeline reads as a gap labour may cover.
type adviceReading struct {
	authIndex string
	provider  string
	model     string
	used      float64
	resetIn   time.Duration
}

func demoAdviceReadings(now time.Time) []adviceReading {
	return []adviceReading{
		// Planning, healthy.
		{authIndex: "auth-codex-01", provider: "codex", model: "gpt-5-codex", used: 42, resetIn: 3 * 24 * time.Hour},
		{authIndex: "auth-codex-02", provider: "codex", model: "gpt-5-codex", used: 18, resetIn: 3 * 24 * time.Hour},
		// Planning, spent: the gap labour covers.
		{authIndex: "auth-claude-01", provider: "claude", model: "claude-sonnet-5", used: 100, resetIn: 2 * 24 * time.Hour},
	}
}

// seedAdviceObservations records the readings the way a live deployment does:
// one request record carrying the provider's own quota headers, then the
// passive backfill that folds such records into the observation timeline.
//
// Writing a passive row directly is not exposed on the repository, and the
// active write path is a different source the advice read deliberately ignores,
// so the backfill is the one route that produces a reading the page counts. The
// models are ones the price book already covers, so the records stay priced like
// the rest of the seeded history.
func seedAdviceObservations(ctx context.Context, repo *repository.Repository, now time.Time) error {
	events := make([]usage.Event, 0, len(demoAdviceReadings(now)))
	for index, reading := range demoAdviceReadings(now) {
		resetAt := now.Add(reading.resetIn).Unix()
		events = append(events, usage.Event{
			InstanceID:      instanceID,
			EventKey:        fmt.Sprintf("demo-advice-%02d", index),
			RequestID:       fmt.Sprintf("req_advice_%02d", index),
			Provider:        reading.provider,
			AuthIndex:       reading.authIndex,
			Model:           reading.model,
			TimestampMS:     now.Add(-time.Duration(index+1) * time.Minute).UnixMilli(),
			Generate:        true,
			LatencyMS:       6000,
			InputTokens:     12_000,
			OutputTokens:    3_000,
			TotalTokens:     15_000,
			ExecutorType:    "gateway",
			ServiceTier:     "default",
			ResponseModel:   reading.model,
			ResponseHeaders: adviceHeaderSnapshot(reading.provider, reading.used, resetAt),
		})
	}
	if _, err := repo.InsertUsageEvents(ctx, events); err != nil {
		return fmt.Errorf("seed advice reading events: %w", err)
	}
	// The backfill walks events by id from the oldest, so one bounded batch cannot
	// reach records appended after a year of seeded history. Loop until it stops
	// considering rows; a repeated pass over already-folded ids costs nothing
	// because the insert is keyed and the watermark only moves forward.
	for {
		considered, err := repo.BackfillQuotaObservations(ctx, 20000)
		if err != nil {
			return fmt.Errorf("backfill advice observations: %w", err)
		}
		if considered == 0 {
			return nil
		}
	}
}

// adviceHeaderSnapshot renders the upstream headers a provider publishes a
// whole-card reading in, in the shape the passive reader parses.
func adviceHeaderSnapshot(provider string, used float64, resetUnix int64) string {
	headers := map[string][]string{}
	switch provider {
	case "codex":
		headers["x-codex-primary-window-minutes"] = []string{"10080"}
		headers["x-codex-primary-used-percent"] = []string{fmt.Sprintf("%.0f", used)}
		headers["x-codex-primary-reset-at"] = []string{fmt.Sprintf("%d", resetUnix)}
	case "claude":
		headers["anthropic-ratelimit-unified-7d-utilization"] = []string{fmt.Sprintf("%.2f", used/100)}
		headers["anthropic-ratelimit-unified-7d-reset"] = []string{fmt.Sprintf("%d", resetUnix)}
	default:
		return ""
	}
	return usage.EncodeResponseHeaders(usage.FilterResponseHeaders(headers))
}

func demoFloat(value float64) *float64 { return &value }
