package managed

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Set(value time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = value
}

func (c *testClock) Advance(duration time.Duration) { c.Set(c.Now().Add(duration)) }

type fakeWriter struct {
	mu      sync.Mutex
	store   *fakeStore
	calls   []WriteRequest
	respond func(WriteRequest, int) (WriteResult, error)
	// display names the card the way the real engine does, which reads the name from
	// its own projection rather than from the request.
	display func(string) string
	// recoverErr lets a test fail the startup reconciliation.
	recoverErr   error
	recovered    int
	recoverCalls int
}

// RecoverInterrupted reports how many batches the fake closed at startup.
func (w *fakeWriter) RecoverInterrupted(context.Context) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.recoverCalls++
	return w.recovered, w.recoverErr
}

func (w *fakeWriter) ApplyPool(ctx context.Context, request WriteRequest) (WriteResult, error) {
	w.mu.Lock()
	w.calls = append(w.calls, request)
	index := len(w.calls)
	respond := w.respond
	store := w.store
	display := w.display
	w.mu.Unlock()
	var result WriteResult
	var err error
	if respond != nil {
		result, err = respond(request, index)
	} else {
		result = successfulWrite(request, index)
	}
	if display != nil {
		for i := range result.Cards {
			result.Cards[i].DisplayName = display(result.Cards[i].AuthIndex)
		}
	}
	// The real engine records the baseline of every card it wrote or found already
	// in place; the fake does the same so the loop reads it back through LastSet.
	if err == nil && store != nil {
		for _, card := range result.Cards {
			switch card.Status {
			case CardApplied, CardAlreadyApplied:
			default:
				continue
			}
			value := card.TargetPriority
			if card.NewPriority != nil {
				value = *card.NewPriority
			}
			_ = store.UpsertPriorityBaseline(ctx, Baseline{
				AuthIndex: card.AuthIndex,
				Name:      card.Name,
				Priority:  value,
				Source:    request.Source,
				BatchID:   result.BatchID,
			})
		}
	}
	return result, err
}

func (w *fakeWriter) LastSet(_ context.Context, authIndex string) (int, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.store == nil {
		return 0, false, nil
	}
	baseline, ok := w.store.baselines[authIndex]
	return baseline.Priority, ok, nil
}

func (w *fakeWriter) callCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.calls)
}

func (w *fakeWriter) lastCall() WriteRequest {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.calls) == 0 {
		return WriteRequest{}
	}
	return w.calls[len(w.calls)-1]
}

func successfulWrite(request WriteRequest, index int) WriteResult {
	cards := make([]WriteCardResult, 0, len(request.Cards))
	for _, card := range request.Cards {
		value := card.TargetPriority
		var old *int
		if card.CurrentPriority != nil {
			current := *card.CurrentPriority
			old = &current
		}
		cards = append(cards, WriteCardResult{
			AuthIndex:      card.AuthIndex,
			Name:           card.Name,
			Status:         CardApplied,
			OldPriority:    old,
			TargetPriority: card.TargetPriority,
			NewPriority:    &value,
		})
	}
	return WriteResult{BatchID: fmt.Sprintf("batch-%d", index), Result: WriteSuccess, Cards: cards}
}

type fakeNotifier struct {
	mu     sync.Mutex
	events []lending.NotifyEvent
	// errs delivers one error per queued entry before the next event is stored,
	// so a test can show that a failing notification does not stop the loop.
	errs []error
}

func (n *fakeNotifier) Notify(_ context.Context, event lending.NotifyEvent) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, event)
	if len(n.errs) == 0 {
		return nil
	}
	err := n.errs[0]
	n.errs = n.errs[1:]
	return err
}

func (n *fakeNotifier) snapshot() []lending.NotifyEvent {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]lending.NotifyEvent{}, n.events...)
}

type auditEvent struct {
	action   string
	result   string
	targetID string
	details  map[string]any
}

type testEnv struct {
	service   *Service
	store     *fakeStore
	writer    *fakeWriter
	notifier  *fakeNotifier
	clock     *testClock
	advice    quota.LendingResult
	adviceErr error
	enabled   func(bool) bool
	source    func(bool) string
	options   *Options
	auditMu   sync.Mutex
	audits    []auditEvent
	// loops fires whenever the loop reads advice, so a test can wait for a pass
	// to happen instead of sleeping for one.
	loops chan struct{}
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	store := newFakeStore()
	env := &testEnv{
		store:    store,
		writer:   &fakeWriter{store: store},
		notifier: &fakeNotifier{},
		clock:    &testClock{now: time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)},
		enabled:  func(webEnabled bool) bool { return webEnabled },
		source:   func(bool) string { return "web" },
		loops:    make(chan struct{}, 32),
	}
	env.store.settings.WebEnabled = true
	env.service = env.build()
	return env
}

// recordAudit keeps the operator audit trail the control actions write.
func (e *testEnv) recordAudit(_ context.Context, action, result, targetID string, details map[string]any) {
	e.auditMu.Lock()
	defer e.auditMu.Unlock()
	e.audits = append(e.audits, auditEvent{action: action, result: result, targetID: targetID, details: details})
}

func (e *testEnv) auditEvents(action string) []auditEvent {
	e.auditMu.Lock()
	defer e.auditMu.Unlock()
	out := make([]auditEvent, 0, len(e.audits))
	for _, event := range e.audits {
		if event.action == action {
			out = append(out, event)
		}
	}
	return out
}

func (e *testEnv) build() *Service {
	options := Options{
		PoolInterval:   time.Hour,
		CardDailyLimit: 3,
		WriteRetry:     1,
		LoopInterval:   10 * time.Millisecond,
	}
	if e.options != nil {
		options = *e.options
	}
	return New(Deps{
		Store:    e.store,
		Writer:   e.writer,
		Notifier: e.notifier,
		Audit:    e.recordAudit,
		Advice: func(context.Context) (quota.LendingResult, error) {
			select {
			case e.loops <- struct{}{}:
			default:
			}
			return e.advice, e.adviceErr
		},
		Now:           e.clock.Now,
		Location:      func() *time.Location { return time.UTC },
		Enabled:       func(webEnabled bool) bool { return e.enabled(webEnabled) },
		EnabledSource: func(webEnabled bool) string { return e.source(webEnabled) },
		LoopAllowed:   true,
		Options:       options,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func (e *testEnv) seedProvider(state string) {
	e.store.providers["codex"] = ProviderState{
		Provider:    "codex",
		State:       state,
		SinceMS:     e.clock.Now().UnixMilli(),
		UpdatedAtMS: e.clock.Now().UnixMilli(),
	}
}

func needsChangeCard(authIndex, name string, current, target int, observedAtMS int64) quota.LendingCard {
	yes := true
	priority := current
	suggested := target
	observed := observedAtMS
	return quota.LendingCard{
		AuthIndex:         authIndex,
		Name:              name,
		DisplayName:       name,
		Role:              quota.LendingRoleSuggested,
		PriorityKnown:     true,
		Priority:          &priority,
		SuggestedPriority: &suggested,
		NeedsChange:       &yes,
		CanEditPriority:   true,
		ObservedAtMS:      &observed,
		ReasonCodes:       []string{},
	}
}

func balancedCard(authIndex, name string, priority int) quota.LendingCard {
	no := false
	value := priority
	return quota.LendingCard{
		AuthIndex:       authIndex,
		Name:            name,
		DisplayName:     name,
		Role:            quota.LendingRoleSuggested,
		PriorityKnown:   true,
		Priority:        &value,
		NeedsChange:     &no,
		CanEditPriority: true,
		ReasonCodes:     []string{},
	}
}

func holdCard(authIndex, name string, reasons ...string) quota.LendingCard {
	priority := 0
	return quota.LendingCard{
		AuthIndex:     authIndex,
		Name:          name,
		DisplayName:   name,
		Role:          quota.LendingRoleHold,
		PriorityKnown: true,
		Priority:      &priority,
		ReasonCodes:   reasons,
	}
}

func adviceWith(pools ...quota.LendingPool) quota.LendingResult {
	return quota.LendingResult{GeneratedAtMS: 1, Pools: pools}
}

// codexPlusPool is the provider's second plan, for the rules that are per pool
// inside one provider.
func codexPlusPool(cards ...quota.LendingCard) quota.LendingPool {
	cards = append(cards, balancedCard("__plus_anchor__", "__plus_anchor__.json", 100))
	return quota.LendingPool{ID: "codex:plus", Provider: "codex", PlanType: "plus", State: quota.LendingStateAdvised, Cards: cards}
}

// displayedCard is needsChangeCard with a page name that differs from the file name.
func displayedCard(authIndex, name, displayName string, current, target int, observedAtMS int64) quota.LendingCard {
	card := needsChangeCard(authIndex, name, current, target, observedAtMS)
	card.DisplayName = displayName
	return card
}

// codexPool always carries an anchor card at the highest current priority. A real
// pool needs at least two comparable cards, and the projection never suggests a
// value above the group's current maximum, so a one-card fixture cannot produce
// advice the guard rails would accept.
func codexPool(cards ...quota.LendingCard) quota.LendingPool {
	cards = append(cards, balancedCard("__anchor__", "__anchor__.json", 100))
	return quota.LendingPool{ID: "codex:pro", Provider: "codex", PlanType: "pro", State: quota.LendingStateAdvised, Cards: cards}
}
