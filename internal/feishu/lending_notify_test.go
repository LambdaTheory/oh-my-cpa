package feishu

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

func intPtr(value int) *int { return &value }

func cardTexts(env *testEnv) []string {
	env.sender.mu.Lock()
	defer env.sender.mu.Unlock()
	out := make([]string, 0, len(env.sender.cards))
	for _, card := range env.sender.cards {
		out = append(out, lendingCardTextFromCard(card))
	}
	return out
}

func lendingCardTextFromCard(card map[string]any) string {
	body, ok := card["body"].(map[string]any)
	if !ok {
		return ""
	}
	elements, ok := body["elements"].([]map[string]any)
	if !ok {
		return ""
	}
	var text strings.Builder
	for _, element := range elements {
		if content, ok := element["content"].(string); ok {
			text.WriteString(content)
			text.WriteByte('\n')
		}
	}
	return text.String()
}

func findCardText(t *testing.T, env *testEnv, want string) string {
	t.Helper()
	for _, text := range cardTexts(env) {
		if strings.Contains(text, want) {
			return text
		}
	}
	t.Fatalf("no card contains %q; cards=%+v", want, cardTexts(env))
	return ""
}

func assertCardContains(t *testing.T, card map[string]any, wants ...string) string {
	t.Helper()
	text := lendingCardTextFromCard(card)
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("card text %q does not contain %q", text, want)
		}
	}
	return text
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLendingAdjustmentMergesEveryCardIntoOneMessage(t *testing.T) {
	env := newTestEnv(t, Report{}, false)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	*env.clock = now
	next := now.Add(90 * time.Minute).UnixMilli()
	err := env.service.Notify(context.Background(), lending.NotifyEvent{
		ID: "adjust-1", Kind: lending.NotifyAdjusted, Provider: "codex", PoolLabels: []string{"codex · Plus"},
		OccurredAtMS: now.UnixMilli(), Source: lending.SourceAuto, ReasonCode: "all_changed",
		Cards: []lending.NotifyCard{
			{Name: "卡 A", OldPriority: intPtr(3), NewPriority: intPtr(5)},
			{Name: "卡 B", OldPriority: intPtr(5), NewPriority: intPtr(3)},
		},
		NextEarliestMS: &next,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !waitSignal(t, env.sender.signal) {
		t.Fatal("expected one adjustment message")
	}
	if sends, _ := env.sender.counts(); sends != 1 {
		t.Fatalf("one adjustment must be one message, got %d sends", sends)
	}
	assertCardContains(t, env.sender.lastCard(),
		"Codex 已调节 2 张卡", "池：codex · Plus", "卡 A 3 → 5", "卡 B 5 → 3", "原因：先后翻了", "下次最早 11:30")
}

func TestLendingPauseAlertsOncePerEpisodeAndAgainAfterItEnds(t *testing.T) {
	env := newTestEnv(t, Report{}, false)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	*env.clock = now
	pause := lending.NotifyEvent{ID: "pause-1", Kind: lending.NotifyPaused, Provider: "claude",
		OccurredAtMS: now.UnixMilli(), Source: lending.SourceAuto, ReasonCode: "operator_paused"}
	if err := env.service.Notify(context.Background(), pause); err != nil {
		t.Fatal(err)
	}
	if !waitSignal(t, env.sender.signal) {
		t.Fatal("expected a pause message")
	}
	assertCardContains(t, env.sender.lastCard(), "Claude 已暂停", "原因：点了暂停", "继续托管")

	// The same stable id is the primary dedupe.
	if err := env.service.Notify(context.Background(), pause); err != nil {
		t.Fatal(err)
	}
	if waitSignal(t, env.sender.signal) {
		t.Fatal("the same pause id must not send twice")
	}
	// A fresh id with the same state is the emitter-bug fallback.
	again := pause
	again.ID = "pause-1-retry"
	if err := env.service.Notify(context.Background(), again); err != nil {
		t.Fatal(err)
	}
	if waitSignal(t, env.sender.signal) {
		t.Fatal("a repeated same-provider same-reason pause must not send twice")
	}
	// After the episode has ended (here: beyond the guard window), a new pause is new.
	later := now.Add(11 * time.Minute)
	*env.clock = later
	pause.ID = "pause-2"
	pause.OccurredAtMS = later.UnixMilli()
	if err := env.service.Notify(context.Background(), pause); err != nil {
		t.Fatal(err)
	}
	if !waitSignal(t, env.sender.signal) {
		t.Fatal("a new pause episode must send again")
	}
	if sends, _ := env.sender.counts(); sends != 2 {
		t.Fatalf("sends = %d, want 2", sends)
	}
}

func TestLendingManualChangePauseNamesTheCardAndItsNumbers(t *testing.T) {
	env := newTestEnv(t, Report{}, false)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	*env.clock = now
	if err := env.service.Notify(context.Background(), lending.NotifyEvent{
		ID: "pause-manual", Kind: lending.NotifyPaused, Provider: "codex", OccurredAtMS: now.UnixMilli(),
		Source: lending.SourceAuto, ReasonCode: "manual_priority_change",
		Cards: []lending.NotifyCard{{Name: "卡 A", OldPriority: intPtr(10), NewPriority: intPtr(4)}},
	}); err != nil {
		t.Fatal(err)
	}
	if !waitSignal(t, env.sender.signal) {
		t.Fatal("expected a pause message")
	}
	assertCardContains(t, env.sender.lastCard(), "Codex 已暂停", "「卡 A」现在是 4，不是 OMC 上次设的 10", "继续托管")
}

func TestLendingFailureExplainsTheCardTheRetryAndWhereToGo(t *testing.T) {
	env := newTestEnv(t, Report{}, false)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	*env.clock = now
	if err := env.service.Notify(context.Background(), lending.NotifyEvent{
		ID: "fail-1", Kind: lending.NotifyFailed, Provider: "codex", OccurredAtMS: now.UnixMilli(),
		Source: lending.SourceAuto, ReasonCode: "write_failed", ErrorCode: "readback_mismatch", Retried: 1,
		Cards: []lending.NotifyCard{{Name: "卡 A", OldPriority: intPtr(10), NewPriority: intPtr(4)}},
	}); err != nil {
		t.Fatal(err)
	}
	if !waitSignal(t, env.sender.signal) {
		t.Fatal("a failure must be announced")
	}
	assertCardContains(t, env.sender.lastCard(), "Codex 出错",
		"「卡 A」没写进去，读回来还是旧数字；已自动再试 1 次", "去控制台处理")
}

// An unreadable result must not be described as a failed write: the write may
// have landed, so the operator is sent to check the current number instead.
func TestLendingFailureCopySeparatesUncertainFromDefinite(t *testing.T) {
	cases := []struct {
		name       string
		errorCode  string
		want       string
		notWant    string
		noCardName bool
	}{
		{"readback mismatch", "readback_mismatch", "「卡 A」没写进去，读回来还是旧数字；已自动再试 1 次", "没读到现在的数字", false},
		{"refused", "refused", "「卡 A」没写进去，网关拒绝了写入；已自动再试 1 次", "没读到现在的数字", false},
		{"record failed", "record_failed", "「卡 A」记录写不进；已自动再试 1 次", "没写进去", false},
		{"unknown", "unknown", "「卡 A」没读到现在的数字，请到卡详情核对；已自动再试 1 次", "没写进去", false},
		{"uncertain", "uncertain", "「卡 A」没读到现在的数字，请到卡详情核对；已自动再试 1 次", "没写进去", false},
		{"interrupted", "interrupted", "「卡 A」没读到现在的数字，请到卡详情核对；已自动再试 1 次", "没写进去", false},
		{"batch timeout", "batch_timeout", "「卡 A」没读到现在的数字，请到卡详情核对；已自动再试 1 次", "没写进去", false},
		{"needs review", "needs_review", "这批的记录没存全，请到卡详情核对现在的数字；已自动再试 1 次", "没写进去", true},
		{"snapshot not recorded", "snapshot_not_recorded", "这批的记录没存全，请到卡详情核对现在的数字；已自动再试 1 次", "没写进去", true},
		// A code the receiver has not been taught must stay neutral: only the
		// contract's listed failures may claim the write did not land.
		{"unrecognized code", "brand_new_code", "「卡 A」没成，请到卡详情核对；已自动再试 1 次", "没写进去", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, Report{}, false)
			now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
			*env.clock = now
			if err := env.service.Notify(context.Background(), lending.NotifyEvent{
				ID: "fail-" + tc.name, Kind: lending.NotifyFailed, Provider: "codex", OccurredAtMS: now.UnixMilli(),
				Source: lending.SourceAuto, ReasonCode: "write_failed", ErrorCode: tc.errorCode, Retried: 1,
				Cards: []lending.NotifyCard{{Name: "卡 A", OldPriority: intPtr(10), NewPriority: intPtr(4)}},
			}); err != nil {
				t.Fatal(err)
			}
			if !waitSignal(t, env.sender.signal) {
				t.Fatal("a failure must be announced")
			}
			text := assertCardContains(t, env.sender.lastCard(), "Codex 出错", tc.want, "去控制台处理")
			if strings.Contains(text, tc.notWant) {
				t.Fatalf("card text %q must not contain %q", text, tc.notWant)
			}
			if tc.noCardName && strings.Contains(text, "「卡 A」") {
				t.Fatalf("a batch-wide sentence must not name one card: %q", text)
			}
		})
	}
}

func TestLendingPauseCopyForRestartAndDailyLimit(t *testing.T) {
	t.Run("restart unverified", func(t *testing.T) {
		env := newTestEnv(t, Report{}, false)
		now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
		*env.clock = now
		if err := env.service.Notify(context.Background(), lending.NotifyEvent{
			ID: "pause-restart", Kind: lending.NotifyPaused, Provider: "codex", OccurredAtMS: now.UnixMilli(),
			Source: lending.SourceAuto, ReasonCode: "restart_unverified",
		}); err != nil {
			t.Fatal(err)
		}
		if !waitSignal(t, env.sender.signal) {
			t.Fatal("expected a pause message")
		}
		assertCardContains(t, env.sender.lastCard(), "Codex 已暂停",
			"上次写到一半，请到卡详情核对后再继续", "继续托管")
	})

	t.Run("daily limit names the card", func(t *testing.T) {
		env := newTestEnv(t, Report{}, false)
		now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
		*env.clock = now
		pause := lending.NotifyEvent{
			ID: "pause-daily", Kind: lending.NotifyPaused, Provider: "codex", OccurredAtMS: now.UnixMilli(),
			Source: lending.SourceAuto, ReasonCode: "daily_limit",
			Cards: []lending.NotifyCard{{Name: "卡 A"}},
		}
		if err := env.service.Notify(context.Background(), pause); err != nil {
			t.Fatal(err)
		}
		if !waitSignal(t, env.sender.signal) {
			t.Fatal("expected a pause message")
		}
		assertCardContains(t, env.sender.lastCard(), "Codex 已暂停", "「卡 A」今天已被调节 3 次，到了上限")

		// The same reason does not announce again while the episode lasts, even
		// with a fresh event id.
		pause.ID = "pause-daily-again"
		if err := env.service.Notify(context.Background(), pause); err != nil {
			t.Fatal(err)
		}
		if waitSignal(t, env.sender.signal) {
			t.Fatal("the same daily-limit reason must not send twice")
		}
	})
}

func TestLendingQuietHoursHoldAndMergeAdjustmentsPerProvider(t *testing.T) {
	env := newTestEnv(t, Report{}, false)
	service := env.service
	adjust := func(id string, at time.Time, provider, name string, from, to int) {
		t.Helper()
		*env.clock = at
		if err := service.Notify(context.Background(), lending.NotifyEvent{
			ID: id, Kind: lending.NotifyAdjusted, Provider: provider, OccurredAtMS: at.UnixMilli(),
			Source: lending.SourceAuto, ReasonCode: "advice_changed",
			Cards: []lending.NotifyCard{{Name: name, OldPriority: intPtr(from), NewPriority: intPtr(to)}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	adjust("codex-a", time.Date(2026, 11, 27, 23, 30, 0, 0, time.UTC), "codex", "卡 A", 3, 5)
	adjust("codex-b", time.Date(2026, 11, 28, 2, 30, 0, 0, time.UTC), "codex", "卡 B", 5, 3)
	pausedAt := time.Date(2026, 11, 28, 3, 0, 0, 0, time.UTC)
	*env.clock = pausedAt
	if err := service.Notify(context.Background(), lending.NotifyEvent{
		ID: "codex-pause", Kind: lending.NotifyPaused, Provider: "codex", OccurredAtMS: pausedAt.UnixMilli(),
		Source: lending.SourceAuto, ReasonCode: "daily_limit",
	}); err != nil {
		t.Fatal(err)
	}
	adjust("claude-a", time.Date(2026, 11, 28, 7, 10, 0, 0, time.UTC), "claude", "卡 C", 2, 4)
	if sends, _ := env.sender.counts(); sends != 0 {
		t.Fatalf("quiet hours must not send, got %d", sends)
	}
	state, _ := env.store.Load(context.Background())
	if queued := countState(state.Outbox, NotifyQueued); queued != 4 {
		t.Fatalf("expected four queued lending events, got %+v", state.Outbox)
	}

	*env.clock = time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	service.tick(context.Background())
	if sends, _ := env.sender.counts(); sends != 3 {
		t.Fatalf("the quiet end must send the merged codex card, the pause and claude, got %d", sends)
	}
	codex := findCardText(t, env, "Codex 夜间 2 条")
	if !strings.Contains(codex, "23:30 已调节：卡 A 3 → 5") || !strings.Contains(codex, "02:30 已调节：卡 B 5 → 3") {
		t.Fatalf("the night adjustments are missing: %q", codex)
	}
	if strings.Index(codex, "23:30") > strings.Index(codex, "02:30") {
		t.Fatalf("merged events must be in time order: %q", codex)
	}
	findCardText(t, env, "Claude 已调节 1 张卡")
	findCardText(t, env, "Codex 已暂停")
	findCardText(t, env, "原因：今天已被调节 3 次，到了上限")
	state, _ = env.store.Load(context.Background())
	if queued := countState(state.Outbox, NotifyQueued); queued != 0 {
		t.Fatalf("queued events should be promoted, got %+v", state.Outbox)
	}
	service.tick(context.Background())
	if sends, _ := env.sender.counts(); sends != 3 {
		t.Fatalf("a settled night must not resend, got %d", sends)
	}
}

func TestLendingQuietBoundaries(t *testing.T) {
	base := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		at       time.Time
		wantSend bool
	}{
		{"before quiet", base.Add(22*time.Hour + 59*time.Minute), true},
		{"quiet starts", base.Add(23 * time.Hour), false},
		{"still quiet after midnight", base.Add(25*time.Hour + 59*time.Minute), false},
		{"quiet ends", base.Add(32 * time.Hour), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, Report{}, false)
			*env.clock = tc.at
			if err := env.service.Notify(context.Background(), lending.NotifyEvent{
				ID: "boundary", Kind: lending.NotifyAdjusted, Provider: "codex", OccurredAtMS: tc.at.UnixMilli(),
				Source: lending.SourceAuto, ReasonCode: "advice_changed",
				Cards: []lending.NotifyCard{{Name: "卡 A", OldPriority: intPtr(3), NewPriority: intPtr(5)}},
			}); err != nil {
				t.Fatal(err)
			}
			if tc.wantSend {
				if !waitSignal(t, env.sender.signal) {
					t.Fatal("expected a send outside the quiet window")
				}
			} else if waitSignal(t, env.sender.signal) {
				t.Fatal("quiet hours must not send")
			}
			state, _ := env.store.Load(context.Background())
			want := 0
			if !tc.wantSend {
				want = 1
			}
			if held := countState(state.Outbox, NotifyQueued); held != want {
				t.Fatalf("queued = %d, want %d (%+v)", held, want, state.Outbox)
			}
		})
	}
}

func TestLendingLevelOnlyFiltersAdjustments(t *testing.T) {
	env := newTestEnv(t, Report{}, false)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	*env.clock = now
	level := lending.NotifyLevelPauseFailure
	env.service.SetNotifyLevel(func(context.Context) (lending.NotifyLevel, error) { return level, nil })

	adjustment := lending.NotifyEvent{
		ID: "adjust-level", Kind: lending.NotifyAdjusted, Provider: "codex", OccurredAtMS: now.UnixMilli(),
		Source: lending.SourceAuto, ReasonCode: "advice_changed",
		Cards: []lending.NotifyCard{{Name: "卡 A", OldPriority: intPtr(3), NewPriority: intPtr(5)}},
	}
	if err := env.service.Notify(context.Background(), adjustment); err != nil {
		t.Fatal(err)
	}
	if waitSignal(t, env.sender.signal) {
		t.Fatal("the pause-or-failure level must not announce an adjustment")
	}
	state, _ := env.store.Load(context.Background())
	if len(state.Outbox) != 0 {
		t.Fatalf("a filtered adjustment must not reach the outbox: %+v", state.Outbox)
	}
	if err := env.service.Notify(context.Background(), lending.NotifyEvent{
		ID: "level-pause", Kind: lending.NotifyPaused, Provider: "codex", OccurredAtMS: now.UnixMilli(),
		Source: lending.SourceAuto, ReasonCode: "operator_paused",
	}); err != nil {
		t.Fatal(err)
	}
	if !waitSignal(t, env.sender.signal) {
		t.Fatal("a pause is sent at both levels")
	}

	level = lending.NotifyLevelAll
	later := now.Add(time.Minute)
	*env.clock = later
	adjustment.ID, adjustment.OccurredAtMS = "adjust-level-2", later.UnixMilli()
	if err := env.service.Notify(context.Background(), adjustment); err != nil {
		t.Fatal(err)
	}
	if !waitSignal(t, env.sender.signal) {
		t.Fatal("a level change must apply to the next message")
	}
	if sends, _ := env.sender.counts(); sends != 2 {
		t.Fatalf("sends = %d, want 2", sends)
	}
}

func TestLendingLevelReadFailureFallsBackToTheDefault(t *testing.T) {
	env := newTestEnv(t, Report{}, false)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	*env.clock = now
	env.service.SetNotifyLevel(func(context.Context) (lending.NotifyLevel, error) {
		return "", errors.New("settings unavailable")
	})
	if err := env.service.Notify(context.Background(), lending.NotifyEvent{
		ID: "adjust-default", Kind: lending.NotifyAdjusted, Provider: "codex", OccurredAtMS: now.UnixMilli(),
		Source: lending.SourceAuto, ReasonCode: "advice_changed",
		Cards: []lending.NotifyCard{{Name: "卡 A", OldPriority: intPtr(3), NewPriority: intPtr(5)}},
	}); err != nil {
		t.Fatal(err)
	}
	if !waitSignal(t, env.sender.signal) {
		t.Fatal("an unreadable level must keep the documented default")
	}
}

func TestLendingSendFailureKeepsTheAdjustmentAndRetries(t *testing.T) {
	env := newTestEnv(t, Report{}, false)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	*env.clock = now
	// The sender is asked twice: the full card and its simplified fallback.
	env.sender.failSends = 2
	if err := env.service.Notify(context.Background(), lending.NotifyEvent{
		ID: "adjust-retry", Kind: lending.NotifyAdjusted, Provider: "codex", OccurredAtMS: now.UnixMilli(),
		Source: lending.SourceAuto, ReasonCode: "advice_changed",
		Cards: []lending.NotifyCard{{Name: "卡 A", OldPriority: intPtr(3), NewPriority: intPtr(5)}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the failed send to be recorded", func() bool {
		state, _ := env.store.Load(context.Background())
		return len(state.Outbox) == 1 && state.Outbox[0].Attempts == 1
	})
	state, _ := env.store.Load(context.Background())
	if state.Outbox[0].State != NotifyPending || state.Outbox[0].LastError == "" {
		t.Fatalf("a failed send must stay pending with its error: %+v", state.Outbox)
	}

	*env.clock = now.Add(2 * time.Minute)
	env.service.tick(context.Background())
	if sends, _ := env.sender.counts(); sends != 1 {
		t.Fatalf("the next evaluation should retry and deliver, got %d", sends)
	}
}
