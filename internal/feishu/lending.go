package feishu

import (
	"context"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// Outbox notification kinds for managed lending. A batch is the quiet-hours
// merge of one provider's adjustments.
const (
	KindLendingAdjusted = "lending_adjusted"
	KindLendingPaused   = "lending_paused"
	KindLendingFailed   = "lending_failed"
	KindLendingBatch    = "lending_batch"
)

// lendingSameStateWindow is the fallback guard for an emitter that repeats a
// pause or failure with a fresh id. The emitter only sends on transitions, so a
// short window catches a loop-tick repeat without swallowing a genuine re-pause
// later in the day.
const lendingSameStateWindow = 10 * time.Minute

// defaultLendingSendBudget bounds one background send so a slow Feishu API
// cannot hold the task forever. A timeout is an ordinary send failure and stays
// in the outbox for the next evaluation.
const defaultLendingSendBudget = 10 * time.Second

// Notify implements lending.Notifier. It only enqueues: the caller must not wait
// for Feishu, and a rejected send is left in the outbox for the ordinary retry.
func (s *Service) Notify(ctx context.Context, event lending.NotifyEvent) error {
	if !validLendingKind(event.Kind) {
		return fmt.Errorf("unknown lending notification kind %q", event.Kind)
	}
	if event.OccurredAtMS == 0 {
		event.OccurredAtMS = s.now().UnixMilli()
	}
	if event.Kind == lending.NotifyAdjusted && s.currentNotifyLevel(ctx) == lending.NotifyLevelPauseFailure {
		return nil
	}
	resolved := s.resolvedNow()
	if !resolved.Ready() {
		s.logger.WarnContext(ctx, "feishu lending notification skipped", "reason", s.inactiveReason(resolved), "kind", event.Kind)
		return nil
	}
	notification := Notification{
		ID:         lendingNotificationID(event),
		Kind:       lendingNotificationKind(event.Kind),
		Lending:    []lending.NotifyEvent{event},
		State:      NotifyPending,
		OccurredAt: time.UnixMilli(event.OccurredAtMS),
		CreatedAt:  s.now(),
	}
	quiet := s.lendingQuiet(resolved)
	if quiet {
		notification.State = NotifyQueued
	}
	s.lockStateTransition()
	state, err := s.store.Load(ctx)
	if err == nil {
		if alreadySent(state, notification.ID) || suppressedBySameState(state, event, s.now()) {
			s.unlockStateTransition()
			return nil
		}
		state.queueNotification(notification)
		state.UpdatedAt = s.now()
		err = s.store.Save(ctx, state)
	}
	s.unlockStateTransition()
	if err != nil {
		return fmt.Errorf("queue lending notification: %w", err)
	}
	if quiet {
		return nil
	}
	notificationID := notification.ID
	if !s.taskGroup().Go(func(taskCtx context.Context) {
		sendCtx, cancel := context.WithTimeout(taskCtx, defaultLendingSendBudget)
		defer cancel()
		if err := s.deliverOutboxNotification(sendCtx, resolved, notificationID); err != nil {
			s.logger.WarnContext(taskCtx, "feishu lending notification delivery failed", "kind", event.Kind, "error", err)
		}
	}) {
		// The service is stopping; the row stays pending for the next tick.
		return nil
	}
	return nil
}

// SetNotifyLevel wires the settings function after construction, when the
// lending service and the bot are built by different modules. A nil function
// restores the documented default level.
func (s *Service) SetNotifyLevel(source func(context.Context) (lending.NotifyLevel, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.levelSource = source
}

func (s *Service) currentNotifyLevel(ctx context.Context) lending.NotifyLevel {
	s.mu.RLock()
	source := s.levelSource
	s.mu.RUnlock()
	if source == nil {
		return lending.NotifyLevelAll
	}
	level, err := source(ctx)
	if err != nil {
		s.logger.WarnContext(ctx, "feishu lending notification level unavailable", "error", err)
		return lending.NotifyLevelAll
	}
	if level == lending.NotifyLevelPauseFailure {
		return level
	}
	return lending.NotifyLevelAll
}

// lendingQuiet uses the console's effective time zone, so the 23:00-08:00 window
// matches what the operator sees on the page rather than the bot's own display
// setting.
func (s *Service) lendingQuiet(resolved Resolved) bool {
	if s.lendingLocation != nil {
		if location := s.lendingLocation(); location != nil {
			resolved.Location = location
		}
	}
	return withinQuiet(resolved, s.now())
}

func validLendingKind(kind lending.NotifyKind) bool {
	switch kind {
	case lending.NotifyAdjusted, lending.NotifyPaused, lending.NotifyFailed:
		return true
	}
	return false
}

func lendingNotificationKind(kind lending.NotifyKind) string {
	switch kind {
	case lending.NotifyAdjusted:
		return KindLendingAdjusted
	case lending.NotifyPaused:
		return KindLendingPaused
	default:
		return KindLendingFailed
	}
}

// lendingNotificationID makes an event stable across retries. The emitter's own
// ID is the identity; without one, provider and instant identify a pause or
// failure, and an adjustment also hashes its card moves.
func lendingNotificationID(event lending.NotifyEvent) string {
	id := strings.TrimSpace(event.ID)
	if id == "" {
		id = fmt.Sprintf("%s:%d", event.Provider, event.OccurredAtMS)
		if event.Kind == lending.NotifyAdjusted {
			id += ":" + lendingCardsDigest(event.Cards)
		}
	}
	return "lending:" + string(event.Kind) + ":" + id
}

func lendingCardsDigest(cards []lending.NotifyCard) string {
	rows := make([]string, 0, len(cards))
	for _, card := range cards {
		rows = append(rows, fmt.Sprintf("%s=%s>%s", card.Name, priorityText(card.OldPriority), priorityText(card.NewPriority)))
	}
	sort.Strings(rows)
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(strings.Join(rows, "|")))
	return fmt.Sprintf("%x", hash.Sum64())
}

func alreadySent(state *State, id string) bool {
	if state == nil {
		return false
	}
	for _, notification := range state.Outbox {
		if notification.ID == id && notification.State == NotifySent {
			return true
		}
	}
	return false
}

// suppressedBySameState is the belt for an emitter that repeats a state with a
// fresh id. A merged batch is excluded because its own constituents already own
// their identities.
func suppressedBySameState(state *State, event lending.NotifyEvent, now time.Time) bool {
	if event.Kind != lending.NotifyPaused && event.Kind != lending.NotifyFailed {
		return false
	}
	at := time.UnixMilli(event.OccurredAtMS)
	if at.After(now) {
		return false
	}
	for _, notification := range state.Outbox {
		if notification.Kind == KindLendingBatch {
			continue
		}
		for _, prior := range notification.Lending {
			if prior.Provider != event.Provider || prior.Kind != event.Kind || prior.ReasonCode != event.ReasonCode {
				continue
			}
			seen := time.UnixMilli(prior.OccurredAtMS)
			if !seen.After(now) && now.Sub(seen) < lendingSameStateWindow {
				return true
			}
		}
	}
	return false
}

// promoteQueuedLending promotes the quiet-hours lending rows. Only adjustments
// merge, one card per provider in time order; a pause or failure keeps its own
// message so an interruption is not buried in a list.
func promoteQueuedLending(outbox []Notification, now time.Time) []Notification {
	if !hasQueuedLending(outbox) {
		return outbox
	}
	kept := make([]Notification, 0, len(outbox))
	groups := map[string][]Notification{}
	order := make([]string, 0)
	for _, notification := range outbox {
		if notification.State != NotifyQueued || len(notification.Lending) == 0 {
			kept = append(kept, notification)
			continue
		}
		if notification.Lending[0].Kind != lending.NotifyAdjusted {
			only := notification
			only.State = NotifyPending
			kept = append(kept, only)
			continue
		}
		provider := notification.Lending[0].Provider
		if _, exists := groups[provider]; !exists {
			order = append(order, provider)
		}
		groups[provider] = append(groups[provider], notification)
	}
	for _, provider := range order {
		rows := groups[provider]
		if len(rows) == 1 {
			only := rows[0]
			only.State = NotifyPending
			kept = append(kept, only)
			continue
		}
		kept = append(kept, mergeLendingRows(rows, now))
	}
	return kept
}

func hasQueuedLending(outbox []Notification) bool {
	for _, notification := range outbox {
		if notification.State == NotifyQueued && len(notification.Lending) > 0 {
			return true
		}
	}
	return false
}

// mergeLendingRows folds one provider's queued adjustments into a single card.
// The id derives from the constituent ids and the earliest instant, so replaying
// the same persisted queue after a restart cannot produce a second batch.
func mergeLendingRows(rows []Notification, now time.Time) Notification {
	ids := make([]string, 0, len(rows))
	events := make([]lending.NotifyEvent, 0, len(rows))
	occurred := rows[0].OccurredAt
	for _, row := range rows {
		ids = append(ids, row.ID)
		events = append(events, row.Lending...)
		if !row.OccurredAt.IsZero() && (occurred.IsZero() || row.OccurredAt.Before(occurred)) {
			occurred = row.OccurredAt
		}
	}
	sort.Strings(ids)
	sort.SliceStable(events, func(i, j int) bool { return events[i].OccurredAtMS < events[j].OccurredAtMS })
	return Notification{
		ID:         episodeID(KindLendingBatch, ids, occurred),
		Kind:       KindLendingBatch,
		Lending:    events,
		State:      NotifyPending,
		OccurredAt: occurred,
		CreatedAt:  now,
	}
}
