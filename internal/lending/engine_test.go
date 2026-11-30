package lending

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

const testPoolID = "codex:pro"

type recordedPatch struct {
	name   string
	fields map[string]any
}

type fakeGateway struct {
	mu          sync.Mutex
	files       []management.AuthFile
	patches     []recordedPatch
	failPatchAt int
	keepStale   bool
	// patchFailure is what a forced patch failure returns. Nil means an explicit
	// 422 refusal; a deadline models the ambiguous timeout CPA may still apply.
	patchFailure error
	// applyOnFailure changes the fake CPA before returning the error, which is
	// how a timeout that already reached CPA is reproduced.
	applyOnFailure bool
	// failAuthAfterPatch makes every readback fail, leaving the write uncertain.
	failAuthAfterPatch bool
	// failAuthReads makes only the next N readbacks fail, so a test can model one
	// unavailable readback followed by a good one.
	failAuthReads int
	// afterPatch runs after the Nth successful patch, so a test can cancel the
	// caller's context in the middle of a batch.
	afterPatch func(int)
	// onPatch runs as the Nth patch starts, while the fake gateway's lock is
	// held, so a test can cancel the caller's context with that PATCH in flight.
	// The callback must not call back into the gateway.
	onPatch func(int)
	// patchDelay makes each write slow, so a test can spend the batch budget.
	patchDelay time.Duration
	// omitAfterPatch hides one credential from every readback once a patch has
	// landed, reproducing a roster that no longer lists the card.
	omitAfterPatch string
	// stalePatchAt answers success for one PATCH without applying it, so the
	// readback proves CPA kept the old value for that card only.
	stalePatchAt int
}

func (g *fakeGateway) AuthFiles(context.Context) (management.AuthFilesResponse, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.patches) > 0 {
		if g.failAuthReads > 0 {
			g.failAuthReads--
			return management.AuthFilesResponse{}, errors.New("credential list unavailable")
		}
		if g.failAuthAfterPatch {
			return management.AuthFilesResponse{}, errors.New("credential list unavailable")
		}
	}
	files := make([]management.AuthFile, 0, len(g.files))
	for _, file := range g.files {
		if g.omitAfterPatch != "" && len(g.patches) > 0 && file.AuthIndex == g.omitAfterPatch {
			continue
		}
		files = append(files, file)
	}
	return management.AuthFilesResponse{Files: files}, nil
}

func (g *fakeGateway) SetPriority(ctx context.Context, name string, priority int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.patches = append(g.patches, recordedPatch{name: name, fields: map[string]any{"priority": priority}})
	if g.onPatch != nil {
		g.onPatch(len(g.patches))
	}
	apply := func() {
		for index := range g.files {
			if g.files[index].Name == name {
				g.files[index].Priority = priority
			}
		}
	}
	if g.patchDelay > 0 {
		timer := time.NewTimer(g.patchDelay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			if g.applyOnFailure {
				apply()
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if g.applyOnFailure {
			apply()
		}
		return ctxErr
	}
	if g.failPatchAt > 0 && len(g.patches) == g.failPatchAt {
		if g.applyOnFailure {
			apply()
		}
		if g.patchFailure != nil {
			return g.patchFailure
		}
		return &management.HTTPError{StatusCode: http.StatusUnprocessableEntity}
	}
	if g.keepStale || (g.stalePatchAt > 0 && len(g.patches) == g.stalePatchAt) {
		return nil
	}
	apply()
	if g.afterPatch != nil {
		g.afterPatch(len(g.patches))
	}
	return nil
}

func (g *fakeGateway) patchNames() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	names := make([]string, 0, len(g.patches))
	for _, patch := range g.patches {
		names = append(names, patch.name)
	}
	return names
}

type fakeStore struct {
	mu                  sync.Mutex
	batches             map[string]Batch
	snapshots           map[string][]Snapshot
	adjustments         []Adjustment
	baselines           map[string]Baseline
	nextAdjustmentID    int64
	failCreateBatch     bool
	failBeginAdjustment bool
	failMarkSnapshot    bool
	// failSnapshotState fails only the writes that move a snapshot to one given
	// state, so a test can lose the uncertain marker while keeping the final one.
	// The real store fails per statement; scoping it here reproduces a transient
	// failure without making every snapshot write fail.
	failSnapshotState   string
	// failSnapshotFor fails only the snapshot writes of one card, so a test can
	// lose one card's marker while the rest of the batch records normally.
	failSnapshotFor     string
	markAttempts        int
	// checkContexts makes every bookkeeping method reject a cancelled context.
	// It is opt-in so tests of the pre-write gate keep their own cancellation
	// behaviour, while the detach test proves no outcome record uses the request
	// context that just went away.
	checkContexts bool
}

// checkContext is the strict mode behind checkContexts.
func (s *fakeStore) checkContext(ctx context.Context) error {
	if !s.checkContexts {
		return nil
	}
	return ctx.Err()
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		batches:   map[string]Batch{},
		snapshots: map[string][]Snapshot{},
		baselines: map[string]Baseline{},
	}
}

func (s *fakeStore) CreateBatch(ctx context.Context, batch Batch, snapshots []Snapshot) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	if s.failCreateBatch {
		return errors.New("database is unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches[batch.ID] = batch
	s.snapshots[batch.ID] = append([]Snapshot(nil), snapshots...)
	return nil
}

func (s *fakeStore) CompleteBatch(ctx context.Context, id string, summary BatchSummary, completedAtMS int64) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	batch, ok := s.batches[id]
	if !ok {
		return ErrBatchNotFound
	}
	batch.Result = summary.Result
	batch.ReasonCode = summary.ReasonCode
	batch.AppliedCount = summary.Applied
	batch.FailedCount = summary.Failed
	batch.SkippedCount = summary.Skipped
	batch.NotAttemptedCount = summary.NotAttempted
	batch.CompletedAtMS = &completedAtMS
	s.batches[id] = batch
	return nil
}

func (s *fakeStore) Batch(ctx context.Context, id string) (Batch, error) {
	if err := s.checkContext(ctx); err != nil {
		return Batch{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	batch, ok := s.batches[id]
	if !ok {
		return Batch{}, ErrBatchNotFound
	}
	return batch, nil
}

func (s *fakeStore) Snapshots(ctx context.Context, batchID string) ([]Snapshot, error) {
	if err := s.checkContext(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Snapshot(nil), s.snapshots[batchID]...), nil
}

func (s *fakeStore) SetSnapshotWriteState(ctx context.Context, batchID, authIndex, state string) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markAttempts++
	if s.failMarkSnapshot || (s.failSnapshotState != "" && s.failSnapshotState == state) ||
		(s.failSnapshotFor != "" && s.failSnapshotFor == authIndex) {
		return errors.New("database is locked")
	}
	for index := range s.snapshots[batchID] {
		if s.snapshots[batchID][index].AuthIndex == authIndex {
			s.snapshots[batchID][index].WriteState = state
		}
	}
	return nil
}

func (s *fakeStore) RunningBatches(ctx context.Context) ([]Batch, error) {
	if err := s.checkContext(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	batches := []Batch{}
	for _, batch := range s.batches {
		if batch.Result == BatchRunning {
			batches = append(batches, batch)
		}
	}
	return batches, nil
}

func (s *fakeStore) InterruptAdjustments(ctx context.Context, batchID string, completedAtMS int64, errorCode string) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.adjustments {
		if s.adjustments[index].BatchID == batchID && s.adjustments[index].Result == "attempt" {
			s.adjustments[index].Result = "failure"
			s.adjustments[index].ErrorCode = errorCode
			s.adjustments[index].CompletedAtMS = &completedAtMS
		}
	}
	return nil
}

func (s *fakeStore) BeginAdjustment(ctx context.Context, adjustment Adjustment, _ AuditMeta) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if s.failBeginAdjustment {
		return 0, errors.New("database is unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextAdjustmentID++
	adjustment.ID = s.nextAdjustmentID
	adjustment.Result = "attempt"
	s.adjustments = append(s.adjustments, adjustment)
	return adjustment.ID, nil
}

func (s *fakeStore) RecordSettledAdjustment(ctx context.Context, adjustment Adjustment, _ AuditMeta) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextAdjustmentID++
	adjustment.ID = s.nextAdjustmentID
	adjustment.Result = "success"
	completed := adjustment.OccurredAtMS
	adjustment.CompletedAtMS = &completed
	s.adjustments = append(s.adjustments, adjustment)
	return nil
}
func (s *fakeStore) CompleteAdjustment(ctx context.Context, id int64, result, errorCode string, _ AuditMeta, completedAtMS int64) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.adjustments {
		if s.adjustments[index].ID == id {
			s.adjustments[index].Result = result
			s.adjustments[index].ErrorCode = errorCode
			s.adjustments[index].CompletedAtMS = &completedAtMS
		}
	}
	return nil
}

func (s *fakeStore) LatestRevertableBatch(ctx context.Context, poolID string, nowMS int64) (*Batch, error) {
	if err := s.checkContext(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var latest *Batch
	for _, batch := range s.batches {
		if batch.PoolID != poolID || batch.Action != ActionWrite || batch.RevertExpiresAtMS <= nowMS {
			continue
		}
		written := false
		for _, snapshot := range s.snapshots[batch.ID] {
			if snapshot.WriteState == SnapshotWritten || snapshot.WriteState == SnapshotUncertain ||
				(batch.Result == BatchNeedsReview && snapshot.WriteState == SnapshotPending) {
				written = true
			}
		}
		if !written {
			continue
		}
		copied := batch
		if latest == nil || copied.CreatedAtMS > latest.CreatedAtMS {
			latest = &copied
		}
	}
	return latest, nil
}

func (s *fakeStore) Adjustments(ctx context.Context, query AdjustmentQuery) (AdjustmentPage, error) {
	if err := s.checkContext(ctx); err != nil {
		return AdjustmentPage{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items := append([]Adjustment(nil), s.adjustments...)
	sort.SliceStable(items, func(first, second int) bool { return items[first].ID > items[second].ID })
	if query.Limit > 0 && len(items) > query.Limit {
		items = items[:query.Limit]
	}

	return AdjustmentPage{Items: items}, nil
}

func (s *fakeStore) UpsertBaseline(ctx context.Context, baseline Baseline) error {
	if err := s.checkContext(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.baselines[baseline.AuthIndex] = baseline
	return nil
}

func (s *fakeStore) Baseline(ctx context.Context, authIndex string) (Baseline, bool, error) {
	if err := s.checkContext(ctx); err != nil {
		return Baseline{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	baseline, ok := s.baselines[authIndex]
	return baseline, ok, nil
}

func (s *fakeStore) LastAdjustmentAt(ctx context.Context, poolID string) (*int64, error) {
	if err := s.checkContext(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var latest *int64
	for _, adjustment := range s.adjustments {
		if adjustment.PoolID == poolID && adjustment.Result == "success" {
			value := adjustment.OccurredAtMS
			if latest == nil || value > *latest {
				latest = &value
			}
		}
	}
	return latest, nil
}

func (s *fakeStore) AdjustmentCounts(ctx context.Context, authIndexes []string, sinceMS int64) (map[string]int, error) {
	if err := s.checkContext(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[string]int{}
	for _, adjustment := range s.adjustments {
		if adjustment.OccurredAtMS >= sinceMS && adjustment.Action == ActionWrite &&
			adjustment.Source == SourceAuto && adjustment.Result == "success" {
			counts[adjustment.AuthIndex]++
		}
	}
	result := map[string]int{}
	for _, authIndex := range authIndexes {
		result[authIndex] = counts[authIndex]
	}
	return result, nil
}

func testOptions() Options {
	return Options{Enabled: func(context.Context) (bool, string) { return true, "" }}
}
func testClock() func() time.Time {
	return func() time.Time { return time.UnixMilli(1_795_224_000_000) }
}

func intPtr(value int) *int    { return &value }
func boolPtr(value bool) *bool { return &value }

func adviceWith(poolID string, cards ...quota.LendingCard) quota.LendingResult {
	return quota.LendingResult{
		GeneratedAtMS: 1_795_224_000_000,
		Pools: []quota.LendingPool{{
			ID:       poolID,
			Provider: "codex",
			PlanType: "pro",
			State:    quota.LendingStateAdvised,
			Cards:    cards,
		}},
	}
}

func advisedCard(authIndex, name string, priority, suggested int) quota.LendingCard {
	return quota.LendingCard{
		AuthIndex:         authIndex,
		Name:              name,
		DisplayName:       authIndex + "@example.test",
		Priority:          intPtr(priority),
		PriorityKnown:     true,
		CanEditPriority:   true,
		SuggestedPriority: intPtr(suggested),
		NeedsChange:       boolPtr(priority != suggested),
	}
}

func quotaEmptyAdvice() quota.LendingResult { return quota.LendingResult{} }

func testSession(gateway Gateway, advice quota.LendingResult) Session {
	return Session{
		Gateway: gateway,
		Advice: func(context.Context) (quota.LendingResult, error) {
			return advice, nil
		},
	}
}
func TestApplyWritesAscendingByTargetAndRecords(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{
		{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
		{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 10},
	}}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 10, 25),
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(10), TargetPriority: 25},
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Result != BatchSuccess || result.Counts.Applied != 2 {
		t.Fatalf("result = %s counts = %+v, want success with two writes", result.Result, result.Counts)
	}
	if got := gateway.patchNames(); len(got) != 2 || got[0] != "codex-a.json" || got[1] != "codex-b.json" {
		t.Fatalf("patch order = %v, want cheapest target first", got)
	}
	for _, patch := range gateway.patches {
		if len(patch.fields) != 1 {
			t.Fatalf("PATCH body carries %v, want only priority", patch.fields)
		}
		if _, ok := patch.fields["priority"]; !ok {
			t.Fatalf("PATCH body carries %v, want priority", patch.fields)
		}
	}
	// The response keeps the request order, not the write order.
	if result.Cards[0].AuthIndex != "codex-b" || result.Cards[0].Status != CardApplied {
		t.Fatalf("first response card = %+v, want codex-b applied in request order", result.Cards[0])
	}
	if result.Cards[1].AuthIndex != "codex-a" || result.Cards[1].Status != CardApplied {
		t.Fatalf("second response card = %+v, want codex-a applied", result.Cards[1])
	}
	snapshots := store.snapshots[result.BatchID]
	if len(snapshots) != 2 {
		t.Fatalf("snapshots = %d, want 2", len(snapshots))
	}
	for _, snapshot := range snapshots {
		if snapshot.WriteState != SnapshotWritten {
			t.Fatalf("snapshot %s state = %q, want written", snapshot.AuthIndex, snapshot.WriteState)
		}
	}
	if baseline := store.baselines["codex-a"]; baseline.Priority != 10 {
		t.Fatalf("baseline codex-a = %d, want 10", baseline.Priority)
	}
	if len(store.adjustments) != 2 || store.adjustments[0].Result != "success" || store.adjustments[1].Result != "success" {
		t.Fatalf("adjustments = %+v, want two successes", store.adjustments)
	}
	if result.Revert == nil || !result.Revert.Available {
		t.Fatal("a batch with writes must offer a revert")
	}
}

func TestApplyStopsAfterRefusedCard(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{
		{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
		{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 10},
		{AuthIndex: "codex-c", Name: "codex-c.json", Priority: 20},
	}, failPatchAt: 2}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 10, 20),
		advisedCard("codex-c", "codex-c.json", 20, 30),
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-c", Name: "codex-c.json", CurrentPriority: intPtr(20), TargetPriority: 30},
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(10), TargetPriority: 20},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Result != BatchPartial || result.Counts.Applied != 1 || result.Counts.Failed != 1 || result.Counts.NotAttempted != 1 {
		t.Fatalf("result = %s counts = %+v, want partial 1/1/1", result.Result, result.Counts)
	}
	statuses := map[string]string{}
	for _, card := range result.Cards {
		statuses[card.AuthIndex] = card.Status
	}
	if statuses["codex-a"] != CardApplied || statuses["codex-b"] != CardRefused || statuses["codex-c"] != CardNotAttempted {
		t.Fatalf("statuses = %v, want a applied, b refused, c not attempted", statuses)
	}
	if got := gateway.patchNames(); len(got) != 2 {
		t.Fatalf("patches = %v, want two attempts and then a stop", got)
	}
	if len(store.baselines) != 1 {
		t.Fatalf("baselines = %v, later cards must not update the baseline", store.baselines)
	}
}

func TestApplyReadbackMismatchStops(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{
		files: []management.AuthFile{
			{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0},
			{AuthIndex: "codex-b", Name: "codex-b.json", Priority: 10},
		},
		keepStale: true,
	}
	advice := adviceWith(testPoolID,
		advisedCard("codex-a", "codex-a.json", 0, 10),
		advisedCard("codex-b", "codex-b.json", 10, 20),
	)
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards: []ApplyCard{
			{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10},
			{AuthIndex: "codex-b", Name: "codex-b.json", CurrentPriority: intPtr(10), TargetPriority: 20},
		},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardReadbackMismatch || result.Cards[0].ErrorCode != ErrorReadbackMismatch {
		t.Fatalf("first card = %+v, want readback mismatch", result.Cards[0])
	}
	if result.Cards[1].Status != CardNotAttempted {
		t.Fatalf("second card = %+v, want not attempted", result.Cards[1])
	}
	if result.Result != BatchNothingWritten || result.ReasonCode != ReasonReadbackMismatch {
		t.Fatalf("result = %s/%s, want nothing_written/readback_mismatch", result.Result, result.ReasonCode)
	}
	if len(store.adjustments) != 1 || store.adjustments[0].Result != "failure" || store.adjustments[0].ErrorCode != ErrorReadbackMismatch {
		t.Fatalf("adjustments = %+v, want one readback failure", store.adjustments)
	}
}

func TestApplySkipsChangedCurrentPriority(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}}}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards:  []ApplyCard{{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(7), TargetPriority: 10}},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardSkippedChanged || result.Result != BatchNothingWritten || result.ReasonCode != ReasonAllChanged {
		t.Fatalf("result = %+v / %s/%s, want skipped_changed and all_changed", result.Cards[0], result.Result, result.ReasonCode)
	}
	if len(gateway.patches) != 0 {
		t.Fatalf("patches = %v, a skipped card must not be written", gateway.patchNames())
	}
	if len(store.adjustments) != 0 {
		t.Fatalf("adjustments = %+v, a skipped card does not enter the adjustment log", store.adjustments)
	}
}

func TestApplySkipsAdviceThatMoved(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}}}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards:  []ApplyCard{{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 99}},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardSkippedAdviceChanged || result.ReasonCode != ReasonAdviceChanged {
		t.Fatalf("result = %+v / %s, want skipped_advice_changed and advice_changed", result.Cards[0], result.ReasonCode)
	}
	if len(gateway.patches) != 0 {
		t.Fatalf("patches = %v, the client's number must never be written", gateway.patchNames())
	}
}

func TestApplyRefusesWhenDisabled(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}}}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), Options{
		Enabled: func(context.Context) (bool, string) { return false, "master_switch_off" },
	})

	_, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards:  []ApplyCard{{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10}},
	})
	if !errors.Is(err, ErrLendingDisabled) {
		t.Fatalf("err = %v, want ErrLendingDisabled", err)
	}
	if len(store.batches) != 0 || len(gateway.patches) != 0 {
		t.Fatalf("a closed master switch must not create a batch or write")
	}
}

func TestApplyRecordFailureStopsBeforeWrite(t *testing.T) {
	store := newFakeStore()
	store.failBeginAdjustment = true
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}}}
	advice := adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, advice), ApplyRequest{
		PoolID: testPoolID,
		Cards:  []ApplyCard{{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10}},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardRecordFailed || result.ReasonCode != ReasonRecordUnavailable {
		t.Fatalf("result = %+v / %s, want record_failed", result.Cards[0], result.ReasonCode)
	}
	if len(gateway.patches) != 0 {
		t.Fatalf("patches = %v, a card whose record cannot be written must not be written", gateway.patchNames())
	}
}

func TestApplySamePoolBusy(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}}}
	engine := New(store, nil, testClock(), testOptions())
	if err := engine.beginPool(testPoolID, "active-batch"); err != nil {
		t.Fatal(err)
	}
	defer engine.endPool(testPoolID)

	_, err := engine.Apply(context.Background(), testSession(gateway, adviceWith(testPoolID, advisedCard("codex-a", "codex-a.json", 0, 10))), ApplyRequest{
		PoolID: testPoolID,
		Cards:  []ApplyCard{{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10}},
	})
	var busy *PoolBusyError
	if !errors.As(err, &busy) || busy.ActiveBatchID != "active-batch" {
		t.Fatalf("err = %v, want PoolBusyError naming the active batch", err)
	}
	if len(gateway.patches) != 0 {
		t.Fatal("a busy pool must not write")
	}
}

func TestApplyPoolGoneFromAdvice(t *testing.T) {
	store := newFakeStore()
	gateway := &fakeGateway{files: []management.AuthFile{{AuthIndex: "codex-a", Name: "codex-a.json", Priority: 0}}}
	engine := New(store, nil, testClock(), testOptions())

	result, err := engine.Apply(context.Background(), testSession(gateway, quotaEmptyAdvice()), ApplyRequest{
		PoolID: testPoolID,
		Cards:  []ApplyCard{{AuthIndex: "codex-a", Name: "codex-a.json", CurrentPriority: intPtr(0), TargetPriority: 10}},
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Cards[0].Status != CardSkippedAdviceChanged {
		t.Fatalf("card = %+v, want skipped_advice_changed when the pool is gone", result.Cards[0])
	}
	if result.Result != BatchNothingWritten || result.ReasonCode != ReasonAdviceUnavailable {
		t.Fatalf("result = %s/%s, want nothing_written/advice_unavailable", result.Result, result.ReasonCode)
	}
	if len(gateway.patches) != 0 {
		t.Fatal("a gone pool must not write")
	}
}
