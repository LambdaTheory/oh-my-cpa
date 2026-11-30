package lending

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

type countingGate struct {
	acquires int
	busy     bool
}

func (g *countingGate) Acquire(context.Context) error {
	g.acquires++
	if g.busy {
		return ErrWriteBusy
	}
	return nil
}

func (g *countingGate) Release() {}

func singleCardApply(authIndex string, current *int, target int) ApplyRequest {
	return ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{{
			AuthIndex:       authIndex,
			Name:            authIndex + ".json",
			CurrentPriority: current,
			TargetPriority:  target,
		}},
	}
}

// R-3: a batch whose only card is unknown keeps its revert bar. The preview
// decides per live value: the old number is already restored, the target is
// restored, and anything else is left alone.
func TestUnknownOnlyBatchRevertPreviewComparesTheLiveValue(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files:              []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failPatchAt:        1,
		patchFailure:       context.DeadlineExceeded,
		failAuthAfterPatch: true,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardUnknown || result.Counts.Applied != 0 {
		t.Fatalf("result = %+v, want one unknown card and nothing applied", result)
	}
	if result.Revert == nil || !result.Revert.Available || result.Revert.BatchID != result.BatchID {
		t.Fatalf("revert = %+v, want the bar for an unknown card", result.Revert)
	}

	cases := []struct {
		name     string
		priority int
		want     string
	}{
		{"still the old value", 0, RevertAlreadyRestored},
		{"the new value", 10, RevertRestore},
		{"a third value", 7, RevertSkippedChanged},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			gateway.failAuthAfterPatch = false
			gateway.files[0].Priority = testCase.priority
			preview, err := engine.PreviewRevert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
			if err != nil {
				t.Fatalf("preview: %v", err)
			}
			if len(preview.Cards) != 1 || preview.Cards[0].Status != testCase.want {
				t.Fatalf("preview = %+v, want %q", preview.Cards, testCase.want)
			}
		})
	}
}

// A timeout may have reached CPA. The readback proves the new value landed, so
// the card is applied and the snapshot is written, which keeps the revert open.
func TestApplyTimeoutThatReachedCPAIsAppliedAndRevertible(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files:          []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failPatchAt:    1,
		patchFailure:   context.DeadlineExceeded,
		applyOnFailure: true,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Result != BatchSuccess || result.Counts.Applied != 1 || result.Cards[0].Status != CardApplied {
		t.Fatalf("result = %+v, want one applied card", result)
	}
	snapshots := store.snapshots[result.BatchID]
	if len(snapshots) != 1 || snapshots[0].WriteState != SnapshotWritten {
		t.Fatalf("snapshots = %+v, want one written", snapshots)
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Result != "success" {
		t.Fatalf("adjustments = %+v, want one success", store.adjustments)
	}

	reverted, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if reverted.Result != BatchSuccess || reverted.Counts.Applied != 1 || gateway.files[0].Priority != 0 {
		t.Fatalf("revert = %+v priority = %d, want the old value restored", reverted, gateway.files[0].Priority)
	}
}

// Neither the PATCH answer nor the readback is available, so the card is
// uncertain. It still counts as a failure, the next card is not attempted, and
// the revert compares the live value instead of claiming nothing was written.
func TestApplyTimeoutWithUnavailableReadbackIsUnknown(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 20},
		},
		failPatchAt:        1,
		patchFailure:       context.DeadlineExceeded,
		applyOnFailure:     true,
		failAuthAfterPatch: true,
	}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 20, 30),
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(20), TargetPriority: 30},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardUnknown || !strings.Contains(result.Cards[0].Message, "请到卡详情核对") {
		t.Fatalf("first card = %+v, want unknown with the review message", result.Cards[0])
	}
	if strings.Contains(result.Cards[0].Message, "没有写进去") {
		t.Fatalf("message %q must not claim the write did not happen", result.Cards[0].Message)
	}
	if result.Cards[1].Status != CardNotAttempted {
		t.Fatalf("second card = %+v, want not_attempted", result.Cards[1])
	}
	if result.Result != BatchNothingWritten || result.ReasonCode != ReasonUnknown {
		t.Fatalf("batch = %s/%s, want nothing_written/unknown", result.Result, result.ReasonCode)
	}
	if snapshots := store.snapshots[result.BatchID]; len(snapshots) != 2 || snapshots[0].WriteState != SnapshotUncertain {
		t.Fatalf("snapshots = %+v, want the first card uncertain", snapshots)
	}
	// R-3: the unknown card may already hold the new value, so the batch keeps the
	// revert entry point even though applied_count is 0.
	if result.Revert == nil || !result.Revert.Available || result.Revert.BatchID != result.BatchID {
		t.Fatalf("revert = %+v, want the bar for an unknown card", result.Revert)
	}

	gateway.failAuthAfterPatch = false
	reverted, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if reverted.Counts.Applied != 1 || gateway.files[0].Priority != 0 {
		t.Fatalf("revert = %+v priority = %d, want the uncertain card restored", reverted, gateway.files[0].Priority)
	}
}

// An explicit 4xx is a definite refusal: the snapshot stays pending and the
// revert reports that this batch never wrote the card.
func TestApplyExplicitRejectionIsDefinitelyNotWritten(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files:       []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failPatchAt: 1,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardRefused || result.Result != BatchNothingWritten || result.ReasonCode != ReasonRefused {
		t.Fatalf("result = %+v, want refused/nothing_written", result)
	}
	if result.Revert != nil {
		t.Fatalf("a definite refusal has nothing to undo: %+v", result.Revert)
	}
	if snapshots := store.snapshots[result.BatchID]; len(snapshots) != 1 || snapshots[0].WriteState != SnapshotPending {
		t.Fatalf("snapshots = %+v, want pending", snapshots)
	}
	preview, err := engine.PreviewRevert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.Cards[0].Status != RevertSkippedNotWritten {
		t.Fatalf("preview card = %+v, want skipped_not_written", preview.Cards[0])
	}
}

// A PATCH that answers success but cannot be read back is uncertain, not a
// mismatch and not a claim that the write failed.
func TestApplySuccessfulPatchWithUnavailableReadbackIsUnknown(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files:              []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failAuthAfterPatch: true,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardUnknown || result.ReasonCode != ReasonUnknown {
		t.Fatalf("result = %+v, want unknown", result)
	}
	if snapshots := store.snapshots[result.BatchID]; snapshots[0].WriteState != SnapshotUncertain {
		t.Fatalf("snapshot = %+v, want uncertain", snapshots[0])
	}
}

// A client disconnect must not leave the already-written card unrecorded. The
// outcome write uses a detached context, and the batch is finished rather than
// left running.
func TestApplyClientCancelKeepsWrittenCardRevertible(t *testing.T) {
	store := newFakeStore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 20},
		},
		applyOnFailure: true,
		afterPatch: func(count int) {
			if count == 1 {
				cancel()
			}
		},
	}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 20, 30),
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(ctx, testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(20), TargetPriority: 30},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardApplied || result.Result == BatchRunning {
		t.Fatalf("result = %+v, want the written card applied and the batch finished", result)
	}
	stored := store.batches[result.BatchID]
	if stored.Result == BatchRunning || stored.CompletedAtMS == nil {
		t.Fatalf("stored batch = %+v, want a completed result", stored)
	}
	if snapshots := store.snapshots[result.BatchID]; snapshots[0].WriteState != SnapshotWritten {
		t.Fatalf("snapshot = %+v, want written", snapshots[0])
	}
	reverted, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if reverted.Counts.Applied != 1 || gateway.files[0].Priority != 0 {
		t.Fatalf("revert = %+v priority = %d, want codex-a restored", reverted, gateway.files[0].Priority)
	}
}

// When the snapshot state cannot be stored the batch is marked needs_review,
// the warning is a stable code rather than the database error, and the revert
// still restores a card whose live value is the batch's new number.
func TestApplySnapshotRecordFailureNeedsReviewAndStaysRevertible(t *testing.T) {
	store := newFakeStore()
	store.failMarkSnapshot = true
	gateway := &fakeGateway{
		files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Result != BatchNeedsReview || result.Cards[0].Status != CardApplied {
		t.Fatalf("result = %+v, want needs_review with the card applied", result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0] != WarningSnapshotNotRecorded {
		t.Fatalf("warnings = %v, want one stable snapshot_not_recorded code", result.Warnings)
	}
	for _, warning := range result.Warnings {
		if strings.Contains(warning, "database") {
			t.Fatalf("warning %q carries the raw error text", warning)
		}
	}

	store.failMarkSnapshot = false
	reverted, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if reverted.Counts.Applied != 1 || gateway.files[0].Priority != 0 {
		t.Fatalf("revert = %+v priority = %d, want the card restored", reverted, gateway.files[0].Priority)
	}
}

// A batch left running by a restarted process is closed as interrupted, its
// attempt rows become failures, and its unresolved snapshots become uncertain
// so a revert compares the live value.
func TestRecoverInterruptedClosesRunningBatch(t *testing.T) {
	store := newFakeStore()
	nowMS := testClock()().UnixMilli()
	store.batches["batch-run"] = Batch{
		ID: "batch-run", PoolID: testPoolID, Provider: "codex", PlanType: "pro",
		Source: SourceManual, Action: ActionWrite, Reason: "按推荐配置", Result: BatchRunning,
		RequestedCount: 2, CreatedAtMS: nowMS - 60_000, RevertExpiresAtMS: nowMS + 3_600_000,
	}
	store.snapshots["batch-run"] = []Snapshot{
		{BatchID: "batch-run", AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10, WriteState: SnapshotPending},
		{BatchID: "batch-run", AuthIndex: "codex-b", Name: "codex-b.json", OldPriority: intPtr(5), NewPriority: 20, WriteState: SnapshotPending},
	}
	store.adjustments = []Adjustment{{
		ID: 1, BatchID: "batch-run", OccurredAtMS: nowMS - 60_000, Source: SourceManual,
		Action: ActionWrite, PoolID: testPoolID, Provider: "codex", AuthIndex: "codex-a",
		Name: "codex-a.json", NewPriority: 10, Result: "attempt",
	}}
	gateway := &fakeGateway{files: []management.AuthFile{
		{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10},
		{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 5},
	}}
	engine := New(store, nil, testClock(), testOptions())

	recovered, err := engine.RecoverInterrupted(context.Background())
	if err != nil || recovered != 1 {
		t.Fatalf("recovered = %d err = %v, want one interrupted batch", recovered, err)
	}
	stored := store.batches["batch-run"]
	if stored.Result != BatchInterrupted || stored.CompletedAtMS == nil {
		t.Fatalf("batch = %+v, want interrupted and completed", stored)
	}
	for _, snapshot := range store.snapshots["batch-run"] {
		if snapshot.WriteState != SnapshotUncertain {
			t.Fatalf("snapshot = %+v, want uncertain", snapshot)
		}
	}
	if store.adjustments[0].Result != "failure" || store.adjustments[0].ErrorCode != ErrorInterrupted {
		t.Fatalf("adjustment = %+v, want failure/interrupted", store.adjustments[0])
	}

	reverted, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), "batch-run")
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if reverted.Counts.Applied != 1 || gateway.files[0].Priority != 0 {
		t.Fatalf("revert = %+v, want only codex-a restored", reverted)
	}
	if gateway.files[1].Priority != 5 {
		t.Fatalf("codex-b priority = %d, an untouched card must not move", gateway.files[1].Priority)
	}
}

// The retry rule: a single-card retry whose live value already equals the batch
// target reports already_applied, writes nothing, and is not skipped as a
// concurrent edit.
func TestApplyRetryFindsTheNumberAlreadyInPlace(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10}},
	}
	advice := adviceWith(testPoolID, quota.LendingCard{
		AuthIndex: "codex-a", Name: "codex-a.json", DisplayName: "codex-a@example.test",
		Priority: intPtr(10), PriorityKnown: true, CanEditPriority: true,
		SuggestedPriority: intPtr(10), NeedsChange: boolPtr(false),
	})
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardAlreadyApplied || result.Result != BatchSuccess || result.Counts.Applied != 1 {
		t.Fatalf("result = %+v, want already_applied and success", result)
	}
	if len(gateway.patches) != 0 {
		t.Fatalf("patches = %v, an already effective card must not be written", gateway.patchNames())
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Result != "success" ||
		!strings.Contains(store.adjustments[0].Reason, "重试时读到已是 10") {
		t.Fatalf("adjustments = %+v, want one success carrying the retry reason", store.adjustments)
	}
	if result.Revert != nil {
		t.Fatalf("revert = %+v, a batch that wrote nothing must not offer one", result.Revert)
	}
}

func TestApplyEligibilityGatesSkipTheCard(t *testing.T) {
	cases := map[string]quota.LendingCard{
		"cannot edit": {
			AuthIndex: "codex-a", Name: "codex-a.json", Priority: intPtr(0), PriorityKnown: true,
			CanEditPriority: false, SuggestedPriority: intPtr(10), NeedsChange: boolPtr(true),
		},
		"priority unknown": {
			AuthIndex: "codex-a", Name: "codex-a.json", Priority: nil, PriorityKnown: false,
			CanEditPriority: true, SuggestedPriority: intPtr(10), NeedsChange: boolPtr(true),
		},
		"needs no change": {
			AuthIndex: "codex-a", Name: "codex-a.json", Priority: intPtr(0), PriorityKnown: true,
			CanEditPriority: true, SuggestedPriority: intPtr(10), NeedsChange: boolPtr(false),
		},
	}
	for name, card := range cases {
		t.Run(name, func(t *testing.T) {
			store := newFakeStore()
			gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}}}
			engine := New(store, nil, testClock(), testOptions())
			result, err := engine.Apply(context.Background(), testSession(gateway, adviceWith(testPoolID, card)), singleCardApply("codex-a", intPtr(0), 10))
			if err != nil {
				t.Fatalf("apply: %v", err)
			}
			if result.Cards[0].Status != CardSkippedNotEligible {
				t.Fatalf("card = %+v, want skipped_not_eligible", result.Cards[0])
			}
			if len(gateway.patches) != 0 {
				t.Fatal("an ineligible card must not be written")
			}
		})
	}
}

func TestApplyRejectsDuplicateAuthIndexAndTooManyCards(t *testing.T) {
	store := newFakeStore()
	engine := New(store, nil, testClock(), testOptions())
	session := testSession(&fakeGateway{}, quotaEmptyAdvice())

	duplicate := ApplyRequest{PoolID: testPoolID, Cards: []ApplyCard{
		{AuthIndex: "codex-a", Name: "codex-a.json", TargetPriority: 1},
		{AuthIndex: "codex-a", Name: "codex-a.json", TargetPriority: 2},
	}}
	if _, err := engine.Apply(context.Background(), session, duplicate); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("duplicate err = %v, want invalid request", err)
	}

	many := ApplyRequest{PoolID: testPoolID}
	for index := 0; index <= maxBatchCards; index++ {
		name := "codex-" + string(rune('a'+index%26)) + string(rune('0'+index/26))
		many.Cards = append(many.Cards, ApplyCard{AuthIndex: name, Name: name + ".json", TargetPriority: 1})
	}
	if _, err := engine.Apply(context.Background(), session, many); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("oversize err = %v, want invalid request", err)
	}
}

func TestApplyNilEnabledIsDisabled(t *testing.T) {
	store := newFakeStore()
	engine := New(store, nil, testClock(), Options{})
	_, err := engine.Apply(context.Background(), testSession(&fakeGateway{}, quotaEmptyAdvice()), singleCardApply("codex-a", intPtr(0), 10))
	if !errors.Is(err, ErrLendingDisabled) {
		t.Fatalf("err = %v, want ErrLendingDisabled when Enabled is nil", err)
	}
	if len(store.batches) != 0 {
		t.Fatal("a closed switch must not create a batch")
	}
}

// The switch check must come before the write lock: a closed switch answers
// disabled without waiting on or taking the gate.
func TestApplyChecksEnabledBeforeTheWriteLock(t *testing.T) {
	store := newFakeStore()
	gate := &countingGate{busy: true}
	engine := New(store, gate, testClock(), Options{Enabled: func(context.Context) (bool, string) { return false, "master_switch_off" }})
	_, err := engine.Apply(context.Background(), testSession(&fakeGateway{}, quotaEmptyAdvice()), singleCardApply("codex-a", intPtr(0), 10))
	if !errors.Is(err, ErrLendingDisabled) {
		t.Fatalf("err = %v, want ErrLendingDisabled", err)
	}
	if gate.acquires != 0 {
		t.Fatalf("gate acquired %d times, a closed switch must not touch it", gate.acquires)
	}
}

// A closed switch wins over the managed state too, so the answer is always
// lending_disabled rather than a managed-active error.
func TestRevertChecksEnabledBeforeManagedState(t *testing.T) {
	store := newFakeStore()
	seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()+3_600_000,
		Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10})
	engine := New(store, nil, testClock(), Options{Enabled: func(context.Context) (bool, string) { return false, "master_switch_off" }})
	session := testSession(&fakeGateway{}, quotaEmptyAdvice())
	session.ManagedState = func(context.Context, string) (ManagedState, error) { return ManagedRunning, nil }

	_, err := engine.Revert(context.Background(), session, "batch-1")
	if !errors.Is(err, ErrLendingDisabled) {
		t.Fatalf("err = %v, want ErrLendingDisabled before the managed-state check", err)
	}
}

func TestRevertRefusesWhileManagedIdleOrRunning(t *testing.T) {
	for _, state := range []ManagedState{ManagedRunning, ManagedIdle} {
		t.Run(string(state), func(t *testing.T) {
			store := newFakeStore()
			seedWrittenBatch(store, "batch-1", testClock()().UnixMilli()+3_600_000,
				Snapshot{AuthIndex: "codex-a", Name: "codex-a.json", OldPriority: intPtr(0), NewPriority: 10})
			engine := New(store, nil, testClock(), testOptions())
			session := testSession(&fakeGateway{}, quotaEmptyAdvice())
			session.ManagedState = func(context.Context, string) (ManagedState, error) { return state, nil }
			_, err := engine.Revert(context.Background(), session, "batch-1")
			var active *ManagedActiveError
			if !errors.As(err, &active) || active.State != state {
				t.Fatalf("err = %v, want ManagedActiveError in state %s", err, state)
			}
		})
	}
}

// A readback that answers but no longer lists the card leaves the result
// unknown: the roster is the only evidence, and an absent card is not proof
// that the PATCH was refused.
func TestApplyReadbackThatDropsTheCardIsUnknown(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files:          []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		omitAfterPatch: "codex-a",
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardUnknown || result.Cards[0].ErrorCode != ErrorWriteUnknown {
		t.Fatalf("card = %+v, want unknown", result.Cards[0])
	}
	if snapshots := store.snapshots[result.BatchID]; len(snapshots) != 1 || snapshots[0].WriteState != SnapshotUncertain {
		t.Fatalf("snapshots = %+v, want one uncertain", snapshots)
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Result != AdjustmentUncertain {
		t.Fatalf("adjustments = %+v, want one uncertain outcome", store.adjustments)
	}
}

// The batch budget is a stop reason of its own: the card in flight is unknown,
// every later card is not_attempted, and the batch says batch_timeout.
func TestApplyBatchTimeoutStopsWithUnknown(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 20},
		},
		patchDelay: 60 * time.Millisecond,
	}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 20, 30),
	)
	options := testOptions()
	options.BatchTimeout = 25 * time.Millisecond
	engine := New(store, nil, testClock(), options)

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(20), TargetPriority: 30},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardUnknown {
		t.Fatalf("first card = %+v, want unknown", result.Cards[0])
	}
	if result.Cards[1].Status != CardNotAttempted {
		t.Fatalf("second card = %+v, want not_attempted", result.Cards[1])
	}
	if result.Result != BatchNothingWritten || result.ReasonCode != ReasonBatchTimeout {
		t.Fatalf("batch = %s/%s, want nothing_written/batch_timeout", result.Result, result.ReasonCode)
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Result != AdjustmentUncertain {
		t.Fatalf("adjustments = %+v, want one uncertain outcome", store.adjustments)
	}
}

// A slow gateway that still answers inside the budget is a normal success; the
// deadline must not turn latency into an unknown result.
func TestApplySlowGatewayWithinTheBudgetSucceeds(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files:      []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		patchDelay: 10 * time.Millisecond,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	options := testOptions()
	options.BatchTimeout = time.Second
	engine := New(store, nil, testClock(), options)

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Result != BatchSuccess || result.Cards[0].Status != CardApplied {
		t.Fatalf("result = %+v, want one applied card", result)
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Result != "success" {
		t.Fatalf("adjustments = %+v, want one success", store.adjustments)
	}
}

// A card whose retry found the value already in place was not written by this
// batch, so an already_applied card next to a refused one must not advertise a
// revert: the preview would have nothing to restore.
func TestApplyDoesNotOfferRevertForAnAlreadyInPlaceCard(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 30},
		},
		failPatchAt: 1,
	}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 10, 10),
		advisedCard("codex-b", "codex-b.json", 30, 20),
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(10), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(30), TargetPriority: 20},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardAlreadyApplied {
		t.Fatalf("first card = %+v, want already_applied", result.Cards[0])
	}
	if result.Cards[1].Status != CardRefused {
		t.Fatalf("second card = %+v, want refused", result.Cards[1])
	}
	if result.Result != BatchPartial || result.ReasonCode != ReasonRefused {
		t.Fatalf("batch = %s/%s, want partial/refused", result.Result, result.ReasonCode)
	}
	if result.Counts.Applied != 1 {
		t.Fatalf("applied count = %d, want the already_applied card counted as effective", result.Counts.Applied)
	}
	if result.Revert != nil {
		t.Fatalf("revert = %+v, want none: this batch wrote no card", result.Revert)
	}
}

// The client can disappear while the last PATCH is in flight. Every outcome the
// batch already knows must still be stored: the batch row leaves running, both
// snapshots become written, both adjustment rows become success, and the revert
// stays open. A bookkeeping call that used the cancelled request context would
// leave the batch running and the snapshots pending.
func TestApplyClientCancelWhileTheLastPatchIsInFlightStillRecordsTheBatch(t *testing.T) {
	store := newFakeStore()
	store.checkContexts = true
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 20},
		},
		patchDelay:     20 * time.Millisecond,
		applyOnFailure: true,
	}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 20, 30),
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gateway.onPatch = func(count int) {
		if count == 2 {
			cancel()
		}
	}
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(ctx, testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(20), TargetPriority: 30},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Result != BatchSuccess || result.Counts.Applied != 2 {
		t.Fatalf("result = %s counts = %+v, want both cards applied", result.Result, result.Counts)
	}
	batch := store.batches[result.BatchID]
	if batch.Result != BatchSuccess || batch.AppliedCount != 2 || batch.CompletedAtMS == nil {
		t.Fatalf("stored batch = %+v, want a completed success with two applied", batch)
	}
	for _, snapshot := range store.snapshots[result.BatchID] {
		if snapshot.WriteState != SnapshotWritten {
			t.Fatalf("snapshots = %+v, want both written and revertible", store.snapshots[result.BatchID])
		}
	}
	if len(store.adjustments) != 2 {
		t.Fatalf("adjustments = %+v, want one row per card", store.adjustments)
	}
	for _, adjustment := range store.adjustments {
		if adjustment.Result != "success" {
			t.Fatalf("adjustments = %+v, want every attempt settled as success", store.adjustments)
		}
	}
	preview, err := engine.PreviewRevert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.RestorableCount != 2 {
		t.Fatalf("preview = %+v, want both cards restorable", preview)
	}
}

// An attempt row is not an outcome: while its batch is still inside the batch
// budget the page must read it as in progress, and only a batch that outlived
// its budget is an interrupted failure.
func TestAdjustmentsProjectsAttemptRowsByBatchBudget(t *testing.T) {
	store := newFakeStore()
	nowMS := testClock()().UnixMilli()
	store.batches["batch-live"] = Batch{
		ID: "batch-live", PoolID: testPoolID, Result: BatchRunning, CreatedAtMS: nowMS - 30_000,
	}
	store.batches["batch-stale"] = Batch{
		ID: "batch-stale", PoolID: testPoolID, Result: BatchRunning, CreatedAtMS: nowMS - 10*time.Minute.Milliseconds(),
	}
	store.adjustments = []Adjustment{
		{ID: 1, BatchID: "batch-live", PoolID: testPoolID, AuthIndex: "codex-a", Result: "attempt"},
		{ID: 2, BatchID: "batch-stale", PoolID: testPoolID, AuthIndex: "codex-b", Result: "attempt"},
	}
	engine := New(store, nil, testClock(), testOptions())

	page, err := engine.Adjustments(context.Background(), AdjustmentQuery{Limit: 10})
	if err != nil {
		t.Fatalf("adjustments: %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %+v, want both rows", page.Items)
	}
	if page.Items[0].Result != "failure" || page.Items[0].ErrorCode != ErrorInterrupted {
		t.Fatalf("stale row = %+v, want failure/interrupted", page.Items[0])
	}
	if page.Items[1].Result != AdjustmentInProgress || page.Items[1].ErrorCode != "" {
		t.Fatalf("live row = %+v, want in_progress without an error code", page.Items[1])
	}
}

// A 4xx is a definite refusal whether or not the readback is available. If the
// refusal were treated as uncertain, an unavailable readback would turn a
// certain "not written" into unknown.
func TestApplyHTTP4xxIsRefusedEvenWhenTheReadbackIsUnavailable(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files:              []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failPatchAt:        1,
		patchFailure:       &management.HTTPError{StatusCode: http.StatusUnprocessableEntity},
		failAuthAfterPatch: true,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardRefused || result.Cards[0].ErrorCode != ErrorCPARejected {
		t.Fatalf("card = %+v, want refused/refused, not unknown", result.Cards[0])
	}
	if result.Result != BatchNothingWritten || result.ReasonCode != ReasonRefused {
		t.Fatalf("batch = %s/%s, want nothing_written/refused", result.Result, result.ReasonCode)
	}
	snapshots := store.snapshots[result.BatchID]
	if len(snapshots) != 1 || snapshots[0].WriteState != SnapshotPending {
		t.Fatalf("snapshots = %+v, want pending: the refusal proves nothing was written", snapshots)
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Result != "failure" {
		t.Fatalf("adjustments = %+v, want one failure", store.adjustments)
	}
}

// When the PATCH is uncertain, the snapshot cannot be stored, and the readback
// is unavailable, the batch must still be needs_review rather than
// nothing_written: CPA may hold the new number, and the revert has to compare
// the live value instead of skipping the card as never written.
func TestApplyUncertainWriteWithoutSnapshotIsNeedsReviewAndRevertible(t *testing.T) {
	store := newFakeStore()
	store.failMarkSnapshot = true
	gateway := &fakeGateway{
		files:              []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failPatchAt:        1,
		patchFailure:       context.DeadlineExceeded,
		applyOnFailure:     true,
		failAuthAfterPatch: true,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Result != BatchNeedsReview || result.ReasonCode != ReasonSnapshotNotRecorded {
		t.Fatalf("batch = %s/%s, want needs_review/snapshot_not_recorded", result.Result, result.ReasonCode)
	}
	if snapshots := store.snapshots[result.BatchID]; len(snapshots) != 1 || snapshots[0].WriteState != SnapshotPending {
		t.Fatalf("snapshots = %+v, want the unresolved card left pending", snapshots)
	}
	if result.Revert == nil || !result.Revert.Available || result.Revert.BatchID != result.BatchID {
		t.Fatalf("revert = %+v, want the bar for an unknown card in a needs_review batch", result.Revert)
	}

	gateway.failAuthAfterPatch = false
	store.failMarkSnapshot = false
	latest, err := engine.LatestRevertableBatch(context.Background(), testPoolID)
	if err != nil || latest == nil || latest.ID != result.BatchID {
		t.Fatalf("latest = %+v err = %v, want the needs_review batch offered for revert", latest, err)
	}
	preview, err := engine.PreviewRevert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.RestorableCount != 1 || preview.Cards[0].Status != RevertRestore {
		t.Fatalf("preview = %+v, want the live value compared and restored", preview)
	}
	reverted, err := engine.Revert(context.Background(), testSession(gateway, quotaEmptyAdvice()), result.BatchID)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if reverted.Result != BatchSuccess || gateway.files[0].Priority != 0 {
		t.Fatalf("revert = %+v priority = %d, want the old value restored", reverted, gateway.files[0].Priority)
	}
}

// G12: a 5xx with the old value still readable is not proof CPA refused the
// write - a late request can land - so the card is unknown. When the snapshot
// cannot be stored either, the batch needs review and stays revertible.
func TestApply5xxWithOldValueAndLostSnapshotIsUnknownAndNeedsReview(t *testing.T) {
	store := newFakeStore()
	store.failMarkSnapshot = true
	gateway := &fakeGateway{
		files:        []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failPatchAt:  1,
		patchFailure: &management.HTTPError{StatusCode: http.StatusBadGateway},
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardUnknown || result.Cards[0].ErrorCode != ErrorWriteUnknown {
		t.Fatalf("card = %+v, want unknown: a 5xx may still be applied", result.Cards[0])
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Result != AdjustmentUncertain {
		t.Fatalf("adjustments = %+v, want one uncertain row", store.adjustments)
	}
	if result.Result != BatchNeedsReview || result.ReasonCode != ReasonSnapshotNotRecorded {
		t.Fatalf("batch = %s/%s, want needs_review/snapshot_not_recorded", result.Result, result.ReasonCode)
	}
	latest, err := engine.LatestRevertableBatch(context.Background(), testPoolID)
	if err != nil || latest == nil || latest.ID != result.BatchID {
		t.Fatalf("latest = %+v err = %v, want the unknown card offered for revert", latest, err)
	}
}

// G12: every ambiguous PATCH failure - timeout, 5xx, a connection lost
// mid-request and a cancelled request - leaves the card unknown even when the
// readback still shows the pre-write value. The request may be in flight, so
// the engine must not claim CPA refused it.
func TestApplyAmbiguousPatchErrorsWithOldValueStayUnknown(t *testing.T) {
	cases := []struct {
		name    string
		failure error
	}{
		{"timeout", context.DeadlineExceeded},
		{"5xx", &management.HTTPError{StatusCode: http.StatusBadGateway}},
		{"connection lost", syscall.ECONNRESET},
		{"cancelled", context.Canceled},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			store := newFakeStore()
			gateway := &fakeGateway{
				files:        []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 5}},
				failPatchAt:  1,
				patchFailure: testCase.failure,
			}
			advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 5, 10))
			engine := New(store, nil, testClock(), testOptions())

			result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(5), 10))
			if err != nil {
				t.Fatalf("apply: %v", err)
			}
			card := result.Cards[0]
			if card.Status != CardUnknown || card.ErrorCode != ErrorWriteUnknown {
				t.Fatalf("card = %+v, want unknown/write_unknown", card)
			}
			if card.NewPriority == nil || *card.NewPriority != 5 {
				t.Fatalf("new_priority = %v, want the known live value 5", card.NewPriority)
			}
			if !strings.Contains(card.Message, "请到卡详情核对") || strings.Contains(card.Message, "没有接受") {
				t.Fatalf("message = %q, want the uncertain-copy sentence", card.Message)
			}
			if result.Result != BatchNothingWritten || result.ReasonCode != ReasonUnknown {
				t.Fatalf("batch = %s/%s, want nothing_written/unknown", result.Result, result.ReasonCode)
			}
			if len(store.adjustments) != 1 || store.adjustments[0].Result != AdjustmentUncertain || store.adjustments[0].ErrorCode != ErrorWriteUnknown {
				t.Fatalf("adjustments = %+v, want one uncertain/write_unknown row", store.adjustments)
			}
			if snapshots := store.snapshots[result.BatchID]; len(snapshots) != 1 || snapshots[0].WriteState != SnapshotUncertain {
				t.Fatalf("snapshots = %+v, want the card left uncertain", snapshots)
			}
			latest, err := engine.LatestRevertableBatch(context.Background(), testPoolID)
			if err != nil || latest == nil || latest.ID != result.BatchID {
				t.Fatalf("latest = %+v err = %v, want the uncertain card offered for revert", latest, err)
			}
		})
	}
}

// G12: one card lands and the next fails ambiguously, so the batch is partial
// with an unknown cause. The failed card cannot be called refused.
func TestApplyAmbiguousPatchErrorAfterAWrittenCardIsPartialUnknown(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 5},
		},
		failPatchAt:  2,
		patchFailure: &management.HTTPError{StatusCode: http.StatusBadGateway},
	}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 5, 20),
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(5), TargetPriority: 20},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardApplied {
		t.Fatalf("first card = %+v, want applied", result.Cards[0])
	}
	if result.Cards[1].Status != CardUnknown || result.Cards[1].ErrorCode != ErrorWriteUnknown {
		t.Fatalf("second card = %+v, want unknown/write_unknown", result.Cards[1])
	}
	if result.Result != BatchPartial || result.ReasonCode != ReasonUnknown {
		t.Fatalf("batch = %s/%s, want partial/unknown", result.Result, result.ReasonCode)
	}
	if snapshots := store.snapshots[result.BatchID]; len(snapshots) != 2 || snapshots[1].WriteState != SnapshotUncertain {
		t.Fatalf("snapshots = %+v, want the second card uncertain", snapshots)
	}
}

// Scenario D (S15 9.8): the PATCH answers success, the first readback is
// unavailable, the second proves CPA kept the old value, and the snapshot write
// fails. The card is definitely not written; the batch must stay
// nothing_written/readback_mismatch, not needs_review.
func TestApplyReadbackMismatchWithLostSnapshotIsNothingWritten(t *testing.T) {
	store := newFakeStore()
	store.failMarkSnapshot = true
	gateway := &fakeGateway{
		files:         []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		keepStale:     true,
		failAuthReads: 1,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardReadbackMismatch {
		t.Fatalf("card = %+v, want readback_mismatch", result.Cards[0])
	}
	if result.Result != BatchNothingWritten || result.ReasonCode != ReasonReadbackMismatch {
		t.Fatalf("batch = %s/%s, want nothing_written/readback_mismatch", result.Result, result.ReasonCode)
	}
	if result.Revert != nil {
		t.Fatalf("a proven mismatch has nothing to undo: %+v", result.Revert)
	}
	latest, err := engine.LatestRevertableBatch(context.Background(), testPoolID)
	if err != nil || latest != nil {
		t.Fatalf("latest = %+v err = %v, want no revert entry for a batch that wrote nothing", latest, err)
	}
}

// O8: the batch's review flag follows each card's *last* snapshot write. A card
// whose "uncertain" marker could not be stored but whose final "written" marker
// was stored is fully recorded: the batch is success, not a review item. A
// sticky flag would turn a resolved card into a review item.
func TestApplyLastSnapshotWriteDecidesTheReviewFlag(t *testing.T) {
	store := newFakeStore()
	store.failSnapshotState = SnapshotUncertain
	gateway := &fakeGateway{
		files:          []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failPatchAt:    1,
		patchFailure:   &management.HTTPError{StatusCode: http.StatusBadGateway},
		applyOnFailure: true,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardApplied || result.Result != BatchSuccess {
		t.Fatalf("result = %+v, want the card applied and the batch successful", result)
	}
	if result.ReasonCode != "" {
		t.Fatalf("reason = %q, want none: the final snapshot was stored", result.ReasonCode)
	}
	if snapshots := store.snapshots[result.BatchID]; len(snapshots) != 1 || snapshots[0].WriteState != SnapshotWritten {
		t.Fatalf("snapshots = %+v, want the last write (written) to stand", snapshots)
	}
}

// O8: the review flag is tracked per card. A later card whose snapshot stored
// fine must not erase an earlier applied card's lost marker, so the batch still
// asks for review; a single shared flag written by the last card would report a
// plain readback_mismatch and hide an applied card with no snapshot.
func TestApplyReviewFlagIsTrackedPerCard(t *testing.T) {
	store := newFakeStore()
	store.failSnapshotFor = "codex-a"
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 5},
		},
		stalePatchAt: 2,
	}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 5, 20),
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(5), TargetPriority: 20},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardApplied {
		t.Fatalf("first card = %+v, want applied", result.Cards[0])
	}
	if result.Cards[1].Status != CardReadbackMismatch {
		t.Fatalf("second card = %+v, want readback_mismatch", result.Cards[1])
	}
	if result.Result != BatchNeedsReview || result.ReasonCode != ReasonSnapshotNotRecorded {
		t.Fatalf("batch = %s/%s, want needs_review: the applied card's marker was lost", result.Result, result.ReasonCode)
	}
	latest, err := engine.LatestRevertableBatch(context.Background(), testPoolID)
	if err != nil || latest == nil || latest.ID != result.BatchID {
		t.Fatalf("latest = %+v err = %v, want the batch offered for revert", latest, err)
	}
}

// Scenario E (S15 9.8): a 5xx reached CPA and the readback proves the new value
// landed, but the snapshot cannot be stored. The card is applied, so the batch
// is needs_review and the revert stays reachable.
func TestApply5xxThatReachedCPAWithLostSnapshotIsNeedsReview(t *testing.T) {
	store := newFakeStore()
	store.failMarkSnapshot = true
	gateway := &fakeGateway{
		files:          []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}},
		failPatchAt:    1,
		patchFailure:   &management.HTTPError{StatusCode: http.StatusBadGateway},
		applyOnFailure: true,
	}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), singleCardApply("codex-a", intPtr(0), 10))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardApplied {
		t.Fatalf("card = %+v, want applied: the readback proves the write landed", result.Cards[0])
	}
	if result.Result != BatchNeedsReview || result.ReasonCode != ReasonSnapshotNotRecorded {
		t.Fatalf("batch = %s/%s, want needs_review/snapshot_not_recorded", result.Result, result.ReasonCode)
	}
	latest, err := engine.LatestRevertableBatch(context.Background(), testPoolID)
	if err != nil || latest == nil || latest.ID != result.BatchID {
		t.Fatalf("latest = %+v err = %v, want the needs_review batch offered for revert", latest, err)
	}
}
