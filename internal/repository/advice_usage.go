package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/oh-my-cpa/oh-my-cpa/internal/advice"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
)

// Subscription advice reads usage material, it never changes it.
//
// The advice package decides what a class needs from cycles, throughput and
// low-use evidence; this file only hands it the raw rows those decisions are
// built from. Every read takes its window from the caller: the daily task and
// the page ask about different spans, and a reader that reached for the clock
// would make the same query answer differently at midnight.
//
// A read is scoped to one class by classifying each row's provider with the
// same table the page uses. A row whose provider is unclassified is dropped even
// if its credential was named in the query, because a credential's class is
// decided by who issued it: an unclassified provider must never leak its usage
// into a class the operator did not put it in.

// AdviceUsageQuery is one class's usage over a caller-chosen window.
type AdviceUsageQuery struct {
	InstanceID string
	// Class is the class the rows are kept for.
	Class advice.Class
	// Credentials are the class's card auth indexes. Empty reads nothing.
	Credentials []string
	// FromMS and ToMS are inclusive.
	FromMS int64
	ToMS   int64
	// BucketMS splits the series on the epoch grid; zero returns one row per
	// (card, model) for the whole window. The caller picks it to line up with
	// the cycles it already knows.
	BucketMS int64
}

// AdviceUsagePoint is one (card, model, bucket)'s recorded usage.
//
// Amounts are the same additive measures the usage facts carry, so a caller can
// sum tokens or cost into a cycle without re-reading request records.
type AdviceUsagePoint struct {
	AuthIndex      string
	Model          string
	StartMS        int64
	Requests       int64
	Failures       int64
	InputTokens    int64
	OutputTokens   int64
	TotalTokens    int64
	CostNanos      int64
	PricedRequests int64
	CostedRequests int64
}

// QueryAdviceUsage reads one class's usage from the permanent facts plus the
// request records the facts do not cover yet.
//
// It reuses QueryUsageFacts rather than scanning usage_events: the facts already
// answer a long window from whole days and quarter hours, and the read composes
// them with the unfolded records in one statement so a fold committing mid-read
// cannot count a request twice. Grouping by provider as well as card and model is
// what lets an unclassified provider be filtered out before its usage reaches a
// class.
func (r *Repository) QueryAdviceUsage(ctx context.Context, query AdviceUsageQuery) ([]AdviceUsagePoint, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return nil, errors.New("repository is not initialized")
	}
	credentials := uniqueAdviceCredentials(query.Credentials)
	if len(credentials) == 0 {
		return []AdviceUsagePoint{}, nil
	}
	if query.ToMS < query.FromMS {
		return nil, errors.New("advice usage window is negative")
	}
	result, err := r.QueryUsageFacts(ctx, UsageFactQuery{
		InstanceID: query.InstanceID,
		FromMS:     query.FromMS,
		ToMS:       query.ToMS,
		BucketMS:   query.BucketMS,
		Dimensions: []UsageDimension{UsageDimensionCredential, UsageDimensionProvider, UsageDimensionModel},
		Filters:    map[UsageDimension][]string{UsageDimensionCredential: credentials},
	})
	if err != nil {
		return nil, fmt.Errorf("query advice usage: %w", err)
	}

	// A credential normally carries one provider, but the fact rows are grouped
	// by provider too, so the same (card, model, bucket) can arrive more than
	// once. Merge it while classifying each row, so the class never sees half of
	// a credential that also appears under an unclassified provider.
	type key struct {
		authIndex string
		model     string
		startMS   int64
	}
	merged := map[key]*AdviceUsagePoint{}
	for _, row := range result.Rows {
		if len(row.Keys) != 3 {
			return nil, fmt.Errorf("advice usage row has %d keys, want 3", len(row.Keys))
		}
		provider := row.Keys[1]
		if advice.ClassifyProvider(provider) != query.Class {
			continue
		}
		entry := key{authIndex: row.Keys[0], model: row.Keys[2], startMS: row.StartMS}
		point, ok := merged[entry]
		if !ok {
			point = &AdviceUsagePoint{AuthIndex: entry.authIndex, Model: entry.model, StartMS: entry.startMS}
			merged[entry] = point
		}
		point.Requests += row.Requests
		point.Failures += row.Failures
		point.InputTokens += row.InputTokens
		point.OutputTokens += row.OutputTokens
		point.TotalTokens += row.TotalTokens
		point.CostNanos += row.CostNanos
		point.PricedRequests += row.PricedRequests
		point.CostedRequests += row.CostedRequests
	}

	points := make([]AdviceUsagePoint, 0, len(merged))
	for _, point := range merged {
		points = append(points, *point)
	}
	sort.Slice(points, func(i, j int) bool {
		if points[i].StartMS != points[j].StartMS {
			return points[i].StartMS < points[j].StartMS
		}
		if points[i].AuthIndex != points[j].AuthIndex {
			return points[i].AuthIndex < points[j].AuthIndex
		}
		return points[i].Model < points[j].Model
	})
	return points, nil
}

// AdviceTPSSampleQuery is the per-request material for (model, card) throughput.
type AdviceTPSSampleQuery struct {
	Class advice.Class
	// Credentials are the class's card auth indexes. Empty reads nothing.
	Credentials []string
	// FromMS and ToMS are inclusive and should not reach past request-detail
	// retention, because only the records carry per-request output and duration.
	FromMS int64
	ToMS   int64
}

// AdviceTPSSample is one request's contribution to a (model, card) throughput.
//
// The raw flags are kept rather than filtered here: ComputeTPS already owns the
// definition of a usable sample, and a row that reached the database is exactly
// the material a caller needs to explain why a figure was withheld.
type AdviceTPSSample struct {
	AuthIndex    string
	Model        string
	OutputTokens int64
	DurationMS   int64
	IsFailed     bool
	IsWarmup     bool
}

// QueryAdviceTPSSamples reads one class's request records for throughput.
//
// Throughput is total output over total time, so it needs each request's own
// output and duration; the fact tables only keep their sums, which would let a
// failed or warmed-up request lower a card's speed without anyone being able to
// see why. The query is a per-credential seek on idx_usage_events_auth_time, not
// a scan: the auth index is the leading column and the window narrows it further.
func (r *Repository) QueryAdviceTPSSamples(ctx context.Context, query AdviceTPSSampleQuery) ([]AdviceTPSSample, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return nil, errors.New("repository is not initialized")
	}
	credentials := uniqueAdviceCredentials(query.Credentials)
	if len(credentials) == 0 {
		return []AdviceTPSSample{}, nil
	}
	if query.ToMS < query.FromMS {
		return nil, errors.New("advice TPS window is negative")
	}

	samples := []AdviceTPSSample{}
	for _, authIndex := range credentials {
		rows, err := r.db.SQL.QueryContext(ctx, `
			SELECT COALESCE(NULLIF(TRIM(provider), ''), 'unknown'), model, output_tokens, latency_ms, failed, generate
			FROM usage_events INDEXED BY idx_usage_events_auth_time
			WHERE auth_index = ? AND timestamp_ms >= ? AND timestamp_ms <= ?`,
			authIndex, query.FromMS, query.ToMS)
		if err != nil {
			return nil, fmt.Errorf("query advice TPS samples for %q: %w", authIndex, err)
		}
		for rows.Next() {
			var provider, model string
			var outputTokens, durationMS int64
			var failed, generate int64
			if err := rows.Scan(&provider, &model, &outputTokens, &durationMS, &failed, &generate); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan advice TPS sample: %w", err)
			}
			if advice.ClassifyProvider(provider) != query.Class {
				continue
			}
			samples = append(samples, AdviceTPSSample{
				AuthIndex:    authIndex,
				Model:        model,
				OutputTokens: outputTokens,
				DurationMS:   durationMS,
				IsFailed:     failed != 0,
				IsWarmup:     generate == 0,
			})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("read advice TPS samples for %q: %w", authIndex, err)
		}
		rows.Close()
	}
	sort.Slice(samples, func(i, j int) bool {
		if samples[i].AuthIndex != samples[j].AuthIndex {
			return samples[i].AuthIndex < samples[j].AuthIndex
		}
		return samples[i].Model < samples[j].Model
	})
	return samples, nil
}

// AdviceQuotaObservation is one whole-card quota reading inside the window.
type AdviceQuotaObservation struct {
	WindowKind    string
	WindowMinutes int
	UsedPercent   float64
	ResetAtMS     *int64
	ObservedAtMS  int64
}

// AdviceCardEvidenceQuery is one class's low-use material.
type AdviceCardEvidenceQuery struct {
	Class       advice.Class
	Credentials []string
	// FromMS and ToMS bound the two cycles the low-use judgement reads.
	FromMS int64
	ToMS   int64
	// NowMS is the caller's evaluation instant, used for the cooldown check.
	// It is an argument, not time.Now, so the evidence for one day is fixed.
	NowMS int64
	// ErrorsPushConnected says the gateway's errors channel was connected when
	// the caller collected the evidence. The push is best-effort and delivers
	// only while that channel is up, so the reader needs the caller's report to
	// tell "no error seen" from "nobody was listening".
	ErrorsPushConnected bool
}

// AdviceCardEvidence is the raw material for one card's low-use judgement.
//
// It deliberately stops short of AssessLowUse. The pure function needs the
// two cycle-end percentages and the observed/missing flags; turning a reading
// history into those percentages is a cycle decision that belongs beside the
// rest of the day's arithmetic, not in the table reader.
type AdviceCardEvidence struct {
	AuthIndex string
	// Observations are the card's whole-card standard-window readings in the
	// window, oldest first. Successive reset instants mark its cycles.
	Observations []AdviceQuotaObservation
	// NewestObservedAtMS is zero when the card has no reading in the window.
	NewestObservedAtMS int64
	// Attempts and FailedAttempts count requests in the window.
	Attempts       int64
	FailedAttempts int64
	// StatusClasses breaks failed attempts into the wire classes the page
	// names: "429", "401", "403", "5xx" and "other". A failure whose status was
	// never recorded is left out rather than labelled "other".
	StatusClasses map[string]int64
	Successes     int64

	// IsDisabledObserved says the discovery record holds a current row for this
	// credential. A credential the gateway never reported cannot be read as
	// enabled: the caller must say "undetermined" instead of naming a later
	// cause.
	IsDisabledObserved bool
	IsDisabled         bool
	// IsCooldownObserved says the error push was connected, so an empty cooldown
	// set means "no cooldown seen". An unread push must not be read as "no
	// cooldown": a card can be cooling while the push is down.
	IsCooldownObserved bool
	IsCooling          bool
	// IsPriorityObserved says OMC has a recorded lending priority for the card.
	// The priority is OMC's last written value, which is the one the lending
	// page also starts from.
	IsPriorityObserved bool
	Priority           int64
}

// QueryAdviceCardEvidence reads each card's low-use material.
//
// One card's sources are read together so the observed flags describe the same
// window: a card whose attempt history was readable but whose quota reading was
// not should not have half its evidence silently treated as absent.
func (r *Repository) QueryAdviceCardEvidence(ctx context.Context, query AdviceCardEvidenceQuery) (map[string]AdviceCardEvidence, error) {
	if r == nil || r.db == nil || r.db.SQL == nil {
		return nil, errors.New("repository is not initialized")
	}
	credentials := uniqueAdviceCredentials(query.Credentials)
	if len(credentials) == 0 {
		return map[string]AdviceCardEvidence{}, nil
	}
	if query.ToMS < query.FromMS {
		return nil, errors.New("advice evidence window is negative")
	}

	evidence := make(map[string]AdviceCardEvidence, len(credentials))
	for _, authIndex := range credentials {
		card, err := r.adviceObservationEvidence(ctx, query, authIndex)
		if err != nil {
			return nil, err
		}
		attempts, err := r.adviceAttemptEvidence(ctx, query, authIndex)
		if err != nil {
			return nil, err
		}
		card.Attempts = attempts.Attempts
		card.FailedAttempts = attempts.FailedAttempts
		card.StatusClasses = attempts.StatusClasses
		card.Successes = attempts.Successes
		if card.IsDisabledObserved, card.IsDisabled, err = r.adviceDisabledEvidence(ctx, authIndex); err != nil {
			return nil, err
		}
		if card.IsPriorityObserved, card.Priority, err = r.advicePriorityEvidence(ctx, authIndex); err != nil {
			return nil, err
		}
		evidence[authIndex] = card
	}

	// Cooldown is read for the whole set once, and only while the caller reports
	// the error push as connected. An absent row then means "no error seen"; with
	// the push down the rows only cover the hours it was up, so both flags stay
	// false and the judgement stops at "undetermined".
	if query.ErrorsPushConnected {
		cooldowns, err := r.BatchCorrelatedCooldowns(ctx, credentialKeys(evidence), query.NowMS)
		if err != nil {
			return nil, fmt.Errorf("advice cooldown evidence: %w", err)
		}
		for authIndex, card := range evidence {
			card.IsCooldownObserved = true
			if cooldown, ok := cooldowns[authIndex]; ok {
				card.IsCooling = cooldown.IsActive
			}
			evidence[authIndex] = card
		}
	}
	return evidence, nil
}

func (r *Repository) adviceObservationEvidence(ctx context.Context, query AdviceCardEvidenceQuery, authIndex string) (AdviceCardEvidence, error) {
	card := AdviceCardEvidence{AuthIndex: authIndex, Observations: []AdviceQuotaObservation{}}
	rows, err := r.db.SQL.QueryContext(ctx, `
		SELECT provider, window_kind, window_minutes, used_percent, reset_at_ms, observed_at_ms
		FROM quota_observations INDEXED BY idx_quota_observations_credential
		WHERE auth_index = ? AND observed_at_ms >= ? AND observed_at_ms <= ? AND scope = 'standard'
		ORDER BY observed_at_ms ASC, id ASC`,
		authIndex, query.FromMS, query.ToMS)
	if err != nil {
		return card, fmt.Errorf("query advice quota evidence for %q: %w", authIndex, err)
	}
	defer rows.Close()
	for rows.Next() {
		var provider string
		var observation AdviceQuotaObservation
		var resetAt sql.NullInt64
		if err := rows.Scan(&provider, &observation.WindowKind, &observation.WindowMinutes,
			&observation.UsedPercent, &resetAt, &observation.ObservedAtMS); err != nil {
			return card, fmt.Errorf("scan advice quota evidence: %w", err)
		}
		if advice.ClassifyProvider(provider) != query.Class {
			continue
		}
		if resetAt.Valid {
			reset := resetAt.Int64
			observation.ResetAtMS = &reset
		}
		card.Observations = append(card.Observations, observation)
		if observation.ObservedAtMS > card.NewestObservedAtMS {
			card.NewestObservedAtMS = observation.ObservedAtMS
		}
	}
	if err := rows.Err(); err != nil {
		return card, fmt.Errorf("read advice quota evidence for %q: %w", authIndex, err)
	}
	return card, nil
}

type adviceAttemptEvidence struct {
	Attempts       int64
	FailedAttempts int64
	StatusClasses  map[string]int64
	Successes      int64
}

func (r *Repository) adviceAttemptEvidence(ctx context.Context, query AdviceCardEvidenceQuery, authIndex string) (adviceAttemptEvidence, error) {
	evidence := adviceAttemptEvidence{StatusClasses: map[string]int64{}}
	// Group by provider so each row can be classified before it contributes: a
	// credential that also appears under an unclassified provider must not lend
	// that provider's failures to this class's count.
	rows, err := r.db.SQL.QueryContext(ctx, `
		SELECT COALESCE(NULLIF(TRIM(provider), ''), 'unknown'),
		       COUNT(1),
		       COALESCE(SUM(failed != 0), 0),
		       COALESCE(SUM(CASE WHEN failed != 0 AND fail_status_code = 429 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN failed != 0 AND fail_status_code = 401 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN failed != 0 AND fail_status_code = 403 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN failed != 0 AND fail_status_code >= 500 AND fail_status_code < 600 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN failed != 0 AND fail_status_code != 0
		                               AND fail_status_code NOT IN (401, 403, 429)
		                               AND (fail_status_code < 500 OR fail_status_code >= 600) THEN 1 ELSE 0 END), 0)
		FROM usage_events INDEXED BY idx_usage_events_auth_time
		WHERE auth_index = ? AND timestamp_ms >= ? AND timestamp_ms <= ?
		GROUP BY COALESCE(NULLIF(TRIM(provider), ''), 'unknown')`,
		authIndex, query.FromMS, query.ToMS)
	if err != nil {
		return evidence, fmt.Errorf("query advice attempt evidence for %q: %w", authIndex, err)
	}
	defer rows.Close()
	for rows.Next() {
		var provider string
		var attempts, failed, status429, status401, status403, status5xx, statusOther int64
		if err := rows.Scan(&provider, &attempts, &failed, &status429, &status401, &status403, &status5xx, &statusOther); err != nil {
			return evidence, fmt.Errorf("scan advice attempt evidence: %w", err)
		}
		if advice.ClassifyProvider(provider) != query.Class {
			continue
		}
		evidence.Attempts += attempts
		evidence.FailedAttempts += failed
		if status429 > 0 {
			evidence.StatusClasses["429"] += status429
		}
		if status401 > 0 {
			evidence.StatusClasses["401"] += status401
		}
		if status403 > 0 {
			evidence.StatusClasses["403"] += status403
		}
		if status5xx > 0 {
			evidence.StatusClasses["5xx"] += status5xx
		}
		if statusOther > 0 {
			evidence.StatusClasses["other"] += statusOther
		}
	}
	if err := rows.Err(); err != nil {
		return evidence, fmt.Errorf("read advice attempt evidence for %q: %w", authIndex, err)
	}
	evidence.Successes = evidence.Attempts - evidence.FailedAttempts
	if evidence.Successes < 0 {
		evidence.Successes = 0
	}
	return evidence, nil
}

// adviceDisabledEvidence reads the credential's last synced disabled flag from
// the resource discovery record.
//
// The automation table is not the source. Its state holds a decision OMC made
// and rewrites it on the next sweep, and a credential disabled outside OMC never
// gets a row there at all, so a disable OMC did not perform reads as enabled.
// PRD 5.15 names the discovery record for this reason: it carries what the
// gateway reported at the last sync, whoever disabled the credential.
func (r *Repository) adviceDisabledEvidence(ctx context.Context, authIndex string) (bool, bool, error) {
	var detailsJSON string
	var lastSeenAt int64
	var status string
	err := r.db.SQL.QueryRowContext(ctx, `
		SELECT details_json, last_seen_at, status
		FROM discovered_resources
		WHERE cpa_auth_index = ?
		ORDER BY last_seen_at DESC, id ASC
		LIMIT 1`, authIndex).
		Scan(&detailsJSON, &lastSeenAt, &status)
	if errors.Is(err, sql.ErrNoRows) {
		// The gateway never reported this credential, so nobody has read its
		// disabled flag. Treating that as "enabled" would attribute a disabled
		// card's silence to a cause that was never checked.
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("read advice disable evidence for %q: %w", authIndex, err)
	}
	if lastSeenAt <= 0 || status == "missing" {
		// A record the gateway stopped listing says nothing about the present.
		return false, false, nil
	}
	var details domain.ResourceDetails
	if err := json.Unmarshal([]byte(detailsJSON), &details); err != nil {
		// A record that cannot be read is not a record that says "enabled".
		return false, false, nil
	}
	return true, details.Disabled, nil
}

func (r *Repository) advicePriorityEvidence(ctx context.Context, authIndex string) (bool, int64, error) {
	var priority int64
	err := r.db.SQL.QueryRowContext(ctx,
		`SELECT priority FROM quota_lending_priority_baseline WHERE auth_index = ?`, authIndex).Scan(&priority)
	if errors.Is(err, sql.ErrNoRows) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, fmt.Errorf("read advice priority evidence for %q: %w", authIndex, err)
	}
	return true, priority, nil
}

func credentialKeys(evidence map[string]AdviceCardEvidence) []string {
	keys := make([]string, 0, len(evidence))
	for key := range evidence {
		keys = append(keys, key)
	}
	// The cooldown read renders placeholders in this order; sorting keeps one
	// input compiling to one statement.
	sort.Strings(keys)
	return keys
}

func uniqueAdviceCredentials(credentials []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(credentials))
	for _, credential := range credentials {
		trimmed := strings.TrimSpace(credential)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		result = append(result, trimmed)
	}
	return result
}
