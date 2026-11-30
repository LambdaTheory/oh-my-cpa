package lending

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

const (
	maxBatchCards   = 100
	maxSafePriority = 9007199254740991
)

// Engine owns the batch guard and the shared write window. One instance is used
// by the console routes and by the managed loop, so a console batch and a
// background pass cannot run at the same time.
type Engine struct {
	store   Store
	gate    Gate
	now     func() time.Time
	options Options

	mu          sync.Mutex
	activePools map[string]string
}

type noopGate struct{}

func (noopGate) Acquire(context.Context) error { return nil }
func (noopGate) Release()                      {}

func New(store Store, gate Gate, now func() time.Time, options Options) *Engine {
	if now == nil {
		now = time.Now
	}
	if gate == nil {
		gate = noopGate{}
	}
	return &Engine{
		store:       store,
		gate:        gate,
		now:         now,
		options:     options.withDefaults(),
		activePools: make(map[string]string),
	}
}

// Options returns the effective options, including defaults filled in. A
// background loop reads its tick from here so tests can shrink it.
func (e *Engine) Options() Options { return e.options }

// ensureEnabled refuses a write while the feature master switch is off. It runs
// before the pool guard and the write lock: a closed switch writes nothing and
// never waits on a lock. A nil resolver is a closed switch rather than an open
// one, so a deployment that forgets to wire the setting still ships off.
func (e *Engine) ensureEnabled(ctx context.Context) error {
	if e.options.Enabled == nil {
		return ErrLendingDisabled
	}
	enabled, _ := e.options.Enabled(ctx)
	if !enabled {
		return ErrLendingDisabled
	}
	return nil
}

// CheckWriteAllowed exposes the master-switch check so an HTTP handler can
// refuse before it decodes a request body. It is the same check Apply and
// Revert run first.
func (e *Engine) CheckWriteAllowed(ctx context.Context) error {
	if e == nil {
		return errors.New("lending engine is not initialized")
	}
	return e.ensureEnabled(ctx)
}

// Apply writes one pool's recommendation. The target for every card is
// recomputed from the advice inside the write window; the request's target is
// only compared with it.
func (e *Engine) Apply(ctx context.Context, session Session, request ApplyRequest) (ApplyResult, error) {
	if e == nil || e.store == nil {
		return ApplyResult{}, errors.New("lending engine is not initialized")
	}
	// The master switch is the first check: a closed switch answers 409 even
	// for a malformed request, a busy pool or a missing batch, and never reads
	// or writes anything on the way.
	if err := e.ensureEnabled(ctx); err != nil {
		return ApplyResult{}, err
	}
	if err := validateApplyRequest(&request); err != nil {
		return ApplyResult{}, err
	}
	if session.Gateway == nil || session.Advice == nil {
		return ApplyResult{}, fmt.Errorf("%w: gateway and advice are required", ErrInvalidRequest)
	}
	source := request.Source
	if source == "" {
		source = SourceManual
	}
	reason := strings.TrimSpace(request.Reason)
	if reason == "" {
		reason = "按推荐配置"
	}

	batchID := uuid.NewString()
	if err := e.beginPool(request.PoolID, batchID); err != nil {
		return ApplyResult{}, err
	}
	defer e.endPool(request.PoolID)

	if err := e.gate.Acquire(ctx); err != nil {
		return ApplyResult{}, err
	}
	defer e.gate.Release()

	nowMS := e.now().UnixMilli()
	advice, adviceErr := session.Advice(ctx)
	if adviceErr != nil {
		return e.finishNothing(ctx, batchID, request, source, reason, ReasonAdviceUnavailable, nowMS, nil)
	}
	pool := findAdvicePool(advice, request.PoolID)
	if pool == nil {
		// The pool is gone from the recomputed advice: every card is reported as
		// advice-changed rather than as unattempted, because the confirmation
		// sheet itself is what no longer applies.
		gone := make([]ApplyCardResult, 0, len(request.Cards))
		for _, card := range request.Cards {
			gone = append(gone, planCard(card, nil, nil).result)
		}
		return e.finishNothing(ctx, batchID, request, source, reason, ReasonAdviceUnavailable, nowMS, gone)
	}

	roster, rosterErr := session.Gateway.AuthFiles(ctx)
	if rosterErr != nil {
		return e.finishNothing(ctx, batchID, request, source, reason, ReasonGatewayUnavailable, nowMS, nil)
	}

	plans := make([]cardPlan, 0, len(request.Cards))
	for index, card := range request.Cards {
		plan := planCard(card, pool, roster.Files)
		plan.index = index
		plans = append(plans, plan)
	}
	counts := Counts{Requested: len(request.Cards)}
	eligible := make([]cardPlan, 0, len(plans))
	for _, plan := range plans {
		if plan.eligible {
			eligible = append(eligible, plan)
			continue
		}
		if plan.result.Status == CardAlreadyApplied {
			counts.Applied++
			continue
		}
		counts.Skipped++
	}
	settledWarnings := e.recordSettlements(ctx, session, batchID, request.PoolID, source, plans)
	cards := applyCardResults(plans)
	if len(eligible) == 0 {
		result, err := e.finishNothing(ctx, batchID, request, source, reason, nothingReason(plans), nowMS, cards)
		result.Warnings = append(result.Warnings, settledWarnings...)
		return result, err
	}

	// The cheapest card is written first: stopping anywhere leaves the pool at
	// worst with two cards at the same priority, never with the expensive card
	// ahead of the one that should be saved.
	sort.SliceStable(eligible, func(first, second int) bool {
		if eligible[first].target != eligible[second].target {
			return eligible[first].target < eligible[second].target
		}
		return eligible[first].result.AuthIndex < eligible[second].result.AuthIndex
	})
	provider, planType := splitPoolID(request.PoolID)
	batch := Batch{
		ID:                batchID,
		PoolID:            request.PoolID,
		Provider:          provider,
		PlanType:          planType,
		Source:            source,
		Action:            ActionWrite,
		Reason:            reason,
		Result:            BatchRunning,
		RequestedCount:    len(request.Cards),
		CreatedAtMS:       nowMS,
		RevertExpiresAtMS: nowMS + e.options.RevertRetention.Milliseconds(),
	}
	snapshots := make([]Snapshot, 0, len(eligible))
	for _, plan := range eligible {
		snapshots = append(snapshots, Snapshot{
			BatchID:     batchID,
			AuthIndex:   plan.result.AuthIndex,
			Name:        plan.result.Name,
			DisplayName: plan.result.DisplayName,
			OldPriority: plan.oldPriority,
			NewPriority: plan.target,
			WriteState:  SnapshotPending,
		})
	}
	if err := e.store.CreateBatch(ctx, batch, snapshots); err != nil {
		return ApplyResult{}, fmt.Errorf("%w: %v", ErrRecordUnavailable, err)
	}

	result := e.writeCards(ctx, session, batch, eligible, cards, &counts, ActionWrite)
	result.Warnings = append(result.Warnings, settledWarnings...)
	result.RevertOfBatchID = ""
	// A batch that changed a card has something to undo. counts.Applied also
	// counts already_applied for the response, but those cards were not written by
	// this batch, so offering a revert for them would show a bar that restores
	// nothing. An unknown card may have been written too (its snapshot stays
	// uncertain), so a batch with no applied card still offers the bar; the
	// preview compares the live value and leaves an unwritten card alone.
	if appliedCards(result.Cards) > 0 || hasUncertainCard(result.Cards) {
		result.Revert = &RevertInfo{Available: true, BatchID: batchID, ExpiresAtMS: batch.RevertExpiresAtMS}
	}
	return result, nil
}

type cardPlan struct {
	index       int
	result      ApplyCardResult
	eligible    bool
	oldPriority *int
	target      int
}

func planCard(card ApplyCard, pool *quota.LendingPool, files []management.AuthFile) cardPlan {
	result := ApplyCardResult{
		AuthIndex:      card.AuthIndex,
		Name:           card.Name,
		Status:         CardSkippedAdviceChanged,
		OldPriority:    nil,
		TargetPriority: card.TargetPriority,
	}
	if pool == nil {
		result.Message = "建议已变，这次没写"
		return cardPlan{result: result}
	}
	adviceCard := findAdviceCard(pool, card.AuthIndex)
	if adviceCard == nil || adviceCard.Name != card.Name {
		result.Message = "建议已变，这次没写"
		return cardPlan{result: result}
	}
	result.DisplayName = adviceCard.DisplayName
	if adviceCard.PriorityKnown {
		result.OldPriority = nullablePriority(*adviceCard.Priority)
	}
	live, ok := findLiveFile(files, card.AuthIndex, card.Name)
	if !ok {
		result.Status = CardSkippedChanged
		result.ErrorCode = ErrorIdentityChanged
		result.Message = "这张卡已经换了，这次没写"
		return cardPlan{result: result}
	}
	result.OldPriority = nullablePriority(live.Priority)
	// A retry can find the number already in place: the earlier attempt landed
	// even though its result was uncertain. That is "already effective", not a
	// concurrent edit, and the card is not written again. This check precedes
	// "needs change" because a successful write makes the fresh advice say the
	// card no longer needs one.
	if live.Priority == card.TargetPriority {
		result.Status = CardAlreadyApplied
		result.NewPriority = intPointer(live.Priority)
		result.Message = "现在已经是这个数，不用再写"
		return cardPlan{result: result}
	}
	if !adviceCard.CanEditPriority || !adviceCard.PriorityKnown || adviceCard.NeedsChange == nil ||
		!*adviceCard.NeedsChange || adviceCard.SuggestedPriority == nil {
		result.Status = CardSkippedNotEligible
		result.Message = "这张卡现在不用改"
		return cardPlan{result: result}
	}
	if *adviceCard.SuggestedPriority != card.TargetPriority {
		result.Status = CardSkippedAdviceChanged
		result.Message = "建议已变，这次没写"
		return cardPlan{result: result}
	}
	// The value written is the one just recomputed on the server; the request's
	// number was only the confirmation-sheet key checked above.
	target := *adviceCard.SuggestedPriority
	if live.Priority != priorityOrZero(card.CurrentPriority) {
		result.Status = CardSkippedChanged
		result.Message = "刚刚有人改过，这次没写"
		return cardPlan{result: result}
	}
	result.Status = ""
	return cardPlan{result: result, eligible: true, oldPriority: nullablePriority(live.Priority), target: target}
}

func applyCardResults(plans []cardPlan) []ApplyCardResult {
	results := make([]ApplyCardResult, len(plans))
	for index, plan := range plans {
		results[index] = plan.result
	}
	return results
}

func findAdvicePool(advice quota.LendingResult, poolID string) *quota.LendingPool {
	for index := range advice.Pools {
		if advice.Pools[index].ID == poolID {
			return &advice.Pools[index]
		}
	}
	return nil
}

func findAdviceCard(pool *quota.LendingPool, authIndex string) *quota.LendingCard {
	for index := range pool.Cards {
		if pool.Cards[index].AuthIndex == authIndex {
			return &pool.Cards[index]
		}
	}
	return nil
}

func findLiveFile(files []management.AuthFile, authIndex, name string) (management.AuthFile, bool) {
	for _, file := range files {
		if strings.TrimSpace(file.AuthIndex) == authIndex && strings.TrimSpace(file.Name) == name {
			return file, true
		}
	}
	return management.AuthFile{}, false
}

func priorityOrZero(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func nullablePriority(value int) *int {
	if value == 0 {
		return nil
	}
	copied := value
	return &copied
}

func splitPoolID(poolID string) (string, string) {
	parts := strings.SplitN(poolID, ":", 2)
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], parts[1]
}

func validateApplyRequest(request *ApplyRequest) error {
	request.PoolID = strings.TrimSpace(request.PoolID)
	if request.PoolID == "" {
		return fmt.Errorf("%w: pool_id is required", ErrInvalidRequest)
	}
	if len(request.Cards) == 0 || len(request.Cards) > maxBatchCards {
		return fmt.Errorf("%w: cards must contain 1 to %d entries", ErrInvalidRequest, maxBatchCards)
	}
	if request.Source != "" && request.Source != SourceManual && request.Source != SourceAuto {
		return fmt.Errorf("%w: unknown source", ErrInvalidRequest)
	}
	seen := make(map[string]struct{}, len(request.Cards))
	for index := range request.Cards {
		card := &request.Cards[index]
		card.AuthIndex = strings.TrimSpace(card.AuthIndex)
		card.Name = strings.TrimSpace(card.Name)
		if card.AuthIndex == "" || card.Name == "" {
			return fmt.Errorf("%w: auth_index and name are required", ErrInvalidRequest)
		}
		if _, exists := seen[card.AuthIndex]; exists {
			return fmt.Errorf("%w: duplicate auth_index %q", ErrInvalidRequest, card.AuthIndex)
		}
		seen[card.AuthIndex] = struct{}{}
		if !safePriority(card.TargetPriority) {
			return fmt.Errorf("%w: target_priority is out of range", ErrInvalidRequest)
		}
		if card.CurrentPriority != nil && !safePriority(*card.CurrentPriority) {
			return fmt.Errorf("%w: current_priority is out of range", ErrInvalidRequest)
		}
	}
	return nil
}

func safePriority(value int) bool {
	return value >= -maxSafePriority && value <= maxSafePriority
}

func nothingReason(plans []cardPlan) string {
	changed := 0
	adviceChanged := 0
	for _, plan := range plans {
		switch plan.result.Status {
		case CardSkippedChanged:
			changed++
		case CardSkippedAdviceChanged:
			adviceChanged++
		}
	}
	switch {
	case changed > 0:
		return ReasonAllChanged
	case adviceChanged > 0:
		return ReasonAdviceChanged
	default:
		return ReasonNoneEligible
	}
}

func (e *Engine) beginPool(poolID, batchID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if active, ok := e.activePools[poolID]; ok {
		return &PoolBusyError{PoolID: poolID, ActiveBatchID: active}
	}
	e.activePools[poolID] = batchID
	return nil
}

func (e *Engine) endPool(poolID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.activePools, poolID)
}
func (e *Engine) finishNothing(ctx context.Context, batchID string, request ApplyRequest, source Source, reason, reasonCode string, nowMS int64, cards []ApplyCardResult) (ApplyResult, error) {
	if cards == nil {
		cards = make([]ApplyCardResult, 0, len(request.Cards))
		for _, card := range request.Cards {
			cards = append(cards, ApplyCardResult{
				AuthIndex:      card.AuthIndex,
				Name:           card.Name,
				Status:         CardNotAttempted,
				TargetPriority: card.TargetPriority,
				Message:        "这次没有写",
			})
		}
	}
	counts := countResults(cards)
	provider, planType := splitPoolID(request.PoolID)
	batch := Batch{
		ID:             batchID,
		PoolID:         request.PoolID,
		Provider:       provider,
		PlanType:       planType,
		Source:         source,
		Action:         ActionWrite,
		Reason:         reason,
		Result:         BatchRunning,
		RequestedCount: len(request.Cards),
		CreatedAtMS:    nowMS,
	}
	if err := e.store.CreateBatch(ctx, batch, nil); err != nil {
		return ApplyResult{}, fmt.Errorf("%w: %v", ErrRecordUnavailable, err)
	}
	// A card the retry found already at its target counts as effective, so a
	// batch with no writes left can still be success rather than nothing written.
	summary := BatchSummary{
		Applied:      counts.Applied,
		Failed:       counts.Failed,
		Skipped:      counts.Skipped,
		NotAttempted: counts.NotAttempted,
	}
	switch {
	case counts.Applied == 0:
		summary.Result = BatchNothingWritten
		summary.ReasonCode = reasonCode
	case counts.Failed > 0 || counts.NotAttempted > 0:
		summary.Result = BatchPartial
	default:
		summary.Result = BatchSuccess
	}
	recCtx, cancel := e.recordContext(ctx)
	err := e.store.CompleteBatch(recCtx, batch.ID, summary, nowMS)
	cancel()
	if err != nil {
		return ApplyResult{}, fmt.Errorf("%w: %v", ErrRecordUnavailable, err)
	}
	return ApplyResult{
		BatchID:    batch.ID,
		PoolID:     batch.PoolID,
		Provider:   batch.Provider,
		Source:     batch.Source,
		Result:     summary.Result,
		ReasonCode: summary.ReasonCode,
		Counts:     counts,
		Cards:      cards,
	}, nil
}

func (e *Engine) writeCards(ctx context.Context, session Session, batch Batch, ordered []cardPlan, cards []ApplyCardResult, counts *Counts, action string) ApplyResult {
	result := ApplyResult{
		BatchID:  batch.ID,
		PoolID:   batch.PoolID,
		Provider: batch.Provider,
		Source:   batch.Source,
		Cards:    cards,
	}
	// The batch budget covers the writing phase only. Bookkeeping below uses
	// recordContext, which is detached from this deadline, so a batch that ran out
	// of time still records exactly what it did.
	writeCtx, cancelWrite := context.WithTimeout(ctx, e.options.BatchTimeout)
	defer cancelWrite()
	stopped := false
	failureReason := ""
	// snapshotUnrecorded holds the outcome of each card's last snapshot write.
	// Only a card whose final status is applied or unknown makes the batch
	// needs_review when that write failed: refused and readback_mismatch prove
	// CPA did not keep the new value, so a lost snapshot there must not turn a
	// nothing_written batch into a review item.
	snapshotUnrecorded := make([]bool, len(cards))
	recordSnapshot := func(plan cardPlan, state string) {
		snapshotUnrecorded[plan.index] = !e.setSnapshotState(ctx, batch.ID, plan.result.AuthIndex, state, &result)
	}
	for _, plan := range ordered {
		if stopped {
			cards[plan.index].Status = CardNotAttempted
			counts.NotAttempted++
			continue
		}
		if errors.Is(writeCtx.Err(), context.DeadlineExceeded) {
			// The budget is spent before this card was touched: nothing was sent for
			// it, so it is not attempted rather than unknown.
			cards[plan.index].Status = CardNotAttempted
			counts.NotAttempted++
			stopped = true
			failureReason = ReasonBatchTimeout
			continue
		}
		nowMS := e.now().UnixMilli()
		adjustment := Adjustment{
			BatchID:      batch.ID,
			OccurredAtMS: nowMS,
			Source:       batch.Source,
			Action:       action,
			PoolID:       batch.PoolID,
			Provider:     batch.Provider,
			AuthIndex:    plan.result.AuthIndex,
			Name:         plan.result.Name,
			DisplayName:  plan.result.DisplayName,
			OldPriority:  plan.oldPriority,
			NewPriority:  plan.target,
			Reason:       batch.Reason,
		}
		// The attempt row is the pre-write gate: if it cannot be recorded the
		// card is not written. It deliberately uses the request context, because
		// a request cancelled before the write has nothing to record.
		adjustmentID, err := e.store.BeginAdjustment(ctx, adjustment, session.Audit)
		if err != nil {
			cards[plan.index].Status = CardRecordFailed
			cards[plan.index].ErrorCode = ErrorRecordUnavailable
			cards[plan.index].Message = "记录写不进，这张没有写"
			counts.Failed++
			stopped = true
			failureReason = ReasonRecordUnavailable
			continue
		}

		patchErr := session.Gateway.SetPriority(writeCtx, plan.result.Name, plan.target)
		if patchErr != nil {
			if errors.Is(writeCtx.Err(), context.DeadlineExceeded) {
				// The request was in flight when the budget ran out, so CPA may already
				// hold the new value. A readback would spend budget the batch no longer
				// has, so the card stays unknown and its snapshot stays revertible.
				recordSnapshot(plan, SnapshotUncertain)
				e.completeAdjustment(ctx, adjustmentID, AdjustmentUncertain, ErrorWriteUnknown, session, &result)
				cards[plan.index].Status = CardUnknown
				cards[plan.index].ErrorCode = ErrorWriteUnknown
				cards[plan.index].Message = "没读到现在的数字，请到卡详情核对"
				counts.Failed++
				stopped = true
				failureReason = ReasonBatchTimeout
				continue
			}
			if definitePatchRefusal(patchErr) {
				e.completeAdjustment(ctx, adjustmentID, "failure", ErrorCPARejected, session, &result)
				cards[plan.index].Status = CardRefused
				cards[plan.index].ErrorCode = ErrorCPARejected
				cards[plan.index].Message = "CPA 没有接受这次修改"
				counts.Failed++
				stopped = true
				failureReason = ReasonRefused
				continue
			}
			// A timeout, a 5xx, a connection lost mid-request or a cancelled
			// request may have left CPA with the new value, and a late write can
			// still land after this readback. Only the target value proves the
			// write took effect; anything else - the old value, a third value or
			// no answer - stays unknown rather than claiming CPA refused it.
			recordSnapshot(plan, SnapshotUncertain)
			live, known := e.readLivePriority(ctx, session, plan)
			switch {
			case known && live == plan.target:
				recordSnapshot(plan, SnapshotWritten)
				e.recordApplied(ctx, session, batch, plan, adjustmentID, &result)
				cards[plan.index].Status = CardApplied
				cards[plan.index].NewPriority = intPointer(plan.target)
				counts.Applied++
				continue
			default:
				if known {
					cards[plan.index].NewPriority = nullablePriority(live)
				}
				e.completeAdjustment(ctx, adjustmentID, AdjustmentUncertain, ErrorWriteUnknown, session, &result)
				cards[plan.index].Status = CardUnknown
				cards[plan.index].ErrorCode = ErrorWriteUnknown
				cards[plan.index].Message = "没读到现在的数字，请到卡详情核对"
				counts.Failed++
				stopped = true
				failureReason = ReasonUnknown
				continue
			}
		}

		if errors.Is(writeCtx.Err(), context.DeadlineExceeded) {
			// The PATCH returned in time but the budget is now gone. The write may have
			// landed, so it is unknown rather than applied, and no further CPA call is
			// made on this batch's behalf.
			recordSnapshot(plan, SnapshotUncertain)
			e.completeAdjustment(ctx, adjustmentID, AdjustmentUncertain, ErrorWriteUnknown, session, &result)
			cards[plan.index].Status = CardUnknown
			cards[plan.index].ErrorCode = ErrorWriteUnknown
			cards[plan.index].Message = "没读到现在的数字，请到卡详情核对"
			counts.Failed++
			stopped = true
			failureReason = ReasonBatchTimeout
			continue
		}

		live, known := e.readLivePriority(ctx, session, plan)
		if !known {
			// PATCH answered success but the readback was unavailable. That is
			// still an uncertain result, so the snapshot stays revertible and
			// one more readback gets a chance to settle it.
			recordSnapshot(plan, SnapshotUncertain)
			live, known = e.readLivePriority(ctx, session, plan)
			if !known {
				e.completeAdjustment(ctx, adjustmentID, AdjustmentUncertain, ErrorWriteUnknown, session, &result)
				cards[plan.index].Status = CardUnknown
				cards[plan.index].ErrorCode = ErrorWriteUnknown
				cards[plan.index].Message = "没读到现在的数字，请到卡详情核对"
				counts.Failed++
				stopped = true
				failureReason = ReasonUnknown
				continue
			}
		}
		if live != plan.target {
			// A readback that succeeds with anything else proves the write did
			// not take effect as asked; the card is not marked written.
			recordSnapshot(plan, SnapshotPending)
			e.completeAdjustment(ctx, adjustmentID, "failure", ErrorReadbackMismatch, session, &result)
			cards[plan.index].Status = CardReadbackMismatch
			cards[plan.index].ErrorCode = ErrorReadbackMismatch
			cards[plan.index].NewPriority = nullablePriority(live)
			cards[plan.index].Message = "写进去了，但读回来还是旧数字"
			counts.Failed++
			stopped = true
			failureReason = ReasonReadbackMismatch
			continue
		}

		recordSnapshot(plan, SnapshotWritten)
		e.recordApplied(ctx, session, batch, plan, adjustmentID, &result)
		cards[plan.index].Status = CardApplied
		cards[plan.index].NewPriority = intPointer(plan.target)
		counts.Applied++
	}

	needsReview := false
	for index := range cards {
		if !snapshotUnrecorded[index] {
			continue
		}
		switch cards[index].Status {
		case CardApplied, CardUnknown:
			needsReview = true
		}
	}

	summary := BatchSummary{
		Applied:      counts.Applied,
		Failed:       counts.Failed,
		Skipped:      counts.Skipped,
		NotAttempted: counts.NotAttempted,
	}
	switch {
	// needs_review comes first: a card that may have been written but whose
	// snapshot could not be stored has to keep the revert entry point, even when
	// no card reached applied. Calling that batch nothing_written would claim CPA
	// is unchanged when it may already hold the new number.
	case needsReview:
		summary.Result = BatchNeedsReview
		summary.ReasonCode = ReasonSnapshotNotRecorded
	case counts.Applied == 0:
		summary.Result = BatchNothingWritten
		summary.ReasonCode = failureReason
		if summary.ReasonCode == "" {
			summary.ReasonCode = ReasonNoneEligible
		}
	case counts.Failed > 0 || counts.NotAttempted > 0:
		// A card the pre-write check skipped is not a failure: the page shows it
		// with its own reason, so a batch whose work set all succeeded is still
		// success next to those skipped rows.
		summary.Result = BatchPartial
		if failureReason != "" {
			summary.ReasonCode = failureReason
		}
	default:
		summary.Result = BatchSuccess
	}
	e.completeBatch(ctx, batch.ID, summary, &result)
	result.Result = summary.Result
	result.ReasonCode = summary.ReasonCode
	result.Counts = *counts
	return result
}

// recordTimeout bounds the context used to record an outcome. The request that
// started a write may already be gone, but what CPA did still has to be stored.
const recordTimeout = 5 * time.Second

func (e *Engine) logger() *slog.Logger {
	if e.options.Logger != nil {
		return e.options.Logger
	}
	return slog.Default()
}

// recordContext detaches from the caller's cancellation: losing the client must
// not also lose the record that keeps a written card revertible.
func (e *Engine) recordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
}

// readLivePriority reads the credential list once with a context detached from
// the request, so a client that disconnected can still be told what happened.
func (e *Engine) readLivePriority(ctx context.Context, session Session, plan cardPlan) (int, bool) {
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	roster, err := session.Gateway.AuthFiles(readCtx)
	if err != nil {
		e.logger().Error("lending readback failed", "auth_index", plan.result.AuthIndex, "error", err)
		return 0, false
	}
	live, found := findLiveFile(roster.Files, plan.result.AuthIndex, plan.result.Name)
	if !found {
		return 0, false
	}
	return live.Priority, true
}

// setSnapshotState retries once: the snapshot is what makes a written card
// revertible, so a transient failure is worth one more attempt. When both fail
// the batch is flagged for review and the caller keeps the card's value-based
// revert path.
func (e *Engine) setSnapshotState(ctx context.Context, batchID, authIndex, state string, result *ApplyResult) bool {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		recCtx, cancel := e.recordContext(ctx)
		lastErr = e.store.SetSnapshotWriteState(recCtx, batchID, authIndex, state)
		cancel()
		if lastErr == nil {
			return true
		}
	}
	result.Warnings = append(result.Warnings, WarningSnapshotNotRecorded)
	e.logger().Error("lending snapshot state not recorded", "batch_id", batchID,
		"auth_index", authIndex, "state", state, "error", lastErr)
	return false
}

// recordSettlements writes the success a retry was looking for when the live
// value is already the target. No PATCH is sent: the value is already there, and
// the row exists so the record does not read as a skip.
func (e *Engine) recordSettlements(ctx context.Context, session Session, batchID, poolID string, source Source, plans []cardPlan) []string {
	provider, _ := splitPoolID(poolID)
	warnings := []string{}
	for _, plan := range plans {
		if plan.result.Status != CardAlreadyApplied {
			continue
		}
		target := plan.result.TargetPriority
		adjustment := Adjustment{
			BatchID:      batchID,
			OccurredAtMS: e.now().UnixMilli(),
			Source:       source,
			Action:       ActionWrite,
			PoolID:       poolID,
			Provider:     provider,
			AuthIndex:    plan.result.AuthIndex,
			Name:         plan.result.Name,
			DisplayName:  plan.result.DisplayName,
			OldPriority:  plan.result.OldPriority,
			NewPriority:  target,
			Reason:       fmt.Sprintf("重试时读到已是 %d", target),
		}
		recCtx, cancel := e.recordContext(ctx)
		err := e.store.RecordSettledAdjustment(recCtx, adjustment, session.Audit)
		cancel()
		if err != nil {
			warnings = append(warnings, WarningOutcomeNotRecorded)
			e.logger().Error("lending settlement not recorded", "batch_id", batchID,
				"auth_index", plan.result.AuthIndex, "error", err)
		}
		// A retry that read the target already in place still proves the card is at
		// the value OMC wanted. Recording the baseline here keeps the next pass from
		// reporting OMC's own write as an operator edit.
		recCtx, cancel = e.recordContext(ctx)
		err = e.store.UpsertBaseline(recCtx, Baseline{
			AuthIndex:   plan.result.AuthIndex,
			Name:        plan.result.Name,
			Provider:    provider,
			Priority:    target,
			Source:      source,
			BatchID:     batchID,
			UpdatedAtMS: e.now().UnixMilli(),
		})
		cancel()
		if err != nil {
			warnings = append(warnings, WarningBaselineNotUpdated)
			e.logger().Error("lending settlement baseline not updated", "batch_id", batchID,
				"auth_index", plan.result.AuthIndex, "error", err)
		}
	}
	return warnings
}
func (e *Engine) recordApplied(ctx context.Context, session Session, batch Batch, plan cardPlan, adjustmentID int64, result *ApplyResult) {
	recCtx, cancel := e.recordContext(ctx)
	err := e.store.UpsertBaseline(recCtx, Baseline{
		AuthIndex:   plan.result.AuthIndex,
		Name:        plan.result.Name,
		Provider:    batch.Provider,
		Priority:    plan.target,
		Source:      batch.Source,
		BatchID:     batch.ID,
		UpdatedAtMS: e.now().UnixMilli(),
	})
	cancel()
	if err != nil {
		result.Warnings = append(result.Warnings, WarningBaselineNotUpdated)
		e.logger().Error("lending baseline not updated", "batch_id", batch.ID,
			"auth_index", plan.result.AuthIndex, "error", err)
	}
	e.completeAdjustment(ctx, adjustmentID, "success", "", session, result)
}

func (e *Engine) completeAdjustment(ctx context.Context, id int64, outcome, errorCode string, session Session, result *ApplyResult) {
	recCtx, cancel := e.recordContext(ctx)
	err := e.store.CompleteAdjustment(recCtx, id, outcome, errorCode, session.Audit, e.now().UnixMilli())
	cancel()
	if err != nil {
		result.Warnings = append(result.Warnings, WarningOutcomeNotRecorded)
		e.logger().Error("lending outcome not recorded", "adjustment_id", id, "error", err)
	}
}

func (e *Engine) completeBatch(ctx context.Context, id string, summary BatchSummary, result *ApplyResult) {
	recCtx, cancel := e.recordContext(ctx)
	err := e.store.CompleteBatch(recCtx, id, summary, e.now().UnixMilli())
	cancel()
	if err != nil {
		result.Warnings = append(result.Warnings, WarningBatchNotCompleted)
		e.logger().Error("lending batch not completed", "batch_id", id, "error", err)
	}
}

// definitePatchRefusal says CPA certainly did not apply the write. A 4xx (but
// not 408) is an explicit refusal, and a dial failure never reached CPA.
// Everything else - 5xx, 408, a connection lost mid-request, a cancelled
// request - may have been processed and must be treated as uncertain.
func definitePatchRefusal(err error) bool {
	var httpErr *management.HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.StatusCode >= 400 && httpErr.StatusCode < 500 {
			return httpErr.StatusCode != http.StatusRequestTimeout
		}
		return false
	}
	var netErr *net.OpError
	if errors.As(err, &netErr) && netErr.Op == "dial" {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

// appliedCards counts the cards this batch itself wrote. counts.Applied also
// includes already_applied so the response can show them as effective, but those
// cards were not written here and must not advertise a revert.
// hasUncertainCard reports whether any card may hold the new value without proof.
// Such a batch keeps the revert entry point even when applied_count is 0.
func hasUncertainCard(cards []ApplyCardResult) bool {
	for _, card := range cards {
		if card.Status == CardUnknown {
			return true
		}
	}
	return false
}

func appliedCards(cards []ApplyCardResult) int {
	applied := 0
	for _, card := range cards {
		if card.Status == CardApplied {
			applied++
		}
	}
	return applied
}

func countResults(cards []ApplyCardResult) Counts {
	counts := Counts{Requested: len(cards)}
	for _, card := range cards {
		switch card.Status {
		case CardApplied, CardAlreadyApplied:
			counts.Applied++
		case CardSkippedChanged, CardSkippedAdviceChanged, CardSkippedNotEligible, CardSkippedNotWritten:
			counts.Skipped++
		case CardNotAttempted:
			counts.NotAttempted++
		default:
			counts.Failed++
		}
	}
	return counts
}

func intPointer(value int) *int {
	copied := value
	return &copied
}

func (e *Engine) ensureManagedRevertAllowed(ctx context.Context, session Session, provider string) error {
	if session.ManagedState == nil {
		return nil
	}
	state, err := session.ManagedState(ctx, provider)
	if err != nil {
		return err
	}
	if state == ManagedRunning || state == ManagedIdle {
		return &ManagedActiveError{Provider: provider, State: state}
	}
	return nil
}

func (e *Engine) PreviewRevert(ctx context.Context, session Session, batchID string) (RevertPreview, error) {
	if e == nil || e.store == nil {
		return RevertPreview{}, errors.New("lending engine is not initialized")
	}
	batch, err := e.store.Batch(ctx, batchID)
	if err != nil {
		return RevertPreview{}, err
	}
	if batch.Action != ActionWrite {
		return RevertPreview{}, ErrRevertNotAllowed
	}
	if err := e.ensureManagedRevertAllowed(ctx, session, batch.Provider); err != nil {
		return RevertPreview{}, err
	}
	snapshots, err := e.store.Snapshots(ctx, batchID)
	if err != nil {
		return RevertPreview{}, err
	}
	if session.Gateway == nil {
		return RevertPreview{}, fmt.Errorf("%w: gateway is required", ErrInvalidRequest)
	}
	nowMS := e.now().UnixMilli()
	preview := RevertPreview{
		BatchID:     batch.ID,
		PoolID:      batch.PoolID,
		Source:      batch.Source,
		Provider:    batch.Provider,
		ExpiresAtMS: batch.RevertExpiresAtMS,
		Expired:     batch.RevertExpiresAtMS <= nowMS,
	}
	roster, err := session.Gateway.AuthFiles(ctx)
	if err != nil {
		return RevertPreview{}, err
	}
	preview.Cards = make([]RevertPreviewCard, 0, len(snapshots))
	for _, snapshot := range snapshots {
		card := RevertPreviewCard{
			AuthIndex:       snapshot.AuthIndex,
			Name:            snapshot.Name,
			DisplayName:     snapshot.DisplayName,
			CurrentPriority: nil,
			RestorePriority: priorityOrZero(snapshot.OldPriority),
		}
		switch {
		case !snapshot.MayHaveWritten(batch):
			card.Status = RevertSkippedNotWritten
			card.Message = "这一批没有写这张"
		case preview.Expired:
			card.Status = RevertSkippedExpired
			card.Message = "已经过了撤回有效期"
		default:
			live, ok := findLiveFile(roster.Files, snapshot.AuthIndex, snapshot.Name)
			if !ok {
				card.Status = RevertSkippedMissing
				card.Message = "这张卡已经换了，不动它"
				break
			}
			card.CurrentPriority = nullablePriority(live.Priority)
			switch {
			case live.Priority == snapshot.NewPriority:
				card.Status = RevertRestore
				preview.RestorableCount++
			case live.Priority == priorityOrZero(snapshot.OldPriority):
				card.Status = RevertAlreadyRestored
				card.Message = "现在已经是写之前的数字，不动它"
			default:
				card.Status = RevertSkippedChanged
				card.Message = fmt.Sprintf("写入之后被改成了 %d，不动它", live.Priority)
			}
		}
		preview.Cards = append(preview.Cards, card)
	}
	return preview, nil
}

func (e *Engine) Revert(ctx context.Context, session Session, batchID string) (ApplyResult, error) {
	if e == nil || e.store == nil {
		return ApplyResult{}, errors.New("lending engine is not initialized")
	}
	// A closed switch wins over a missing batch or an active managed loop: the
	// contract promises one answer, 409 lending_disabled, before any lookup.
	if err := e.ensureEnabled(ctx); err != nil {
		return ApplyResult{}, err
	}
	original, err := e.store.Batch(ctx, batchID)
	if err != nil {
		return ApplyResult{}, err
	}
	if original.Action != ActionWrite {
		return ApplyResult{}, ErrRevertNotAllowed
	}
	if err := e.ensureManagedRevertAllowed(ctx, session, original.Provider); err != nil {
		return ApplyResult{}, err
	}
	nowMS := e.now().UnixMilli()
	if original.RevertExpiresAtMS <= nowMS {
		return ApplyResult{}, ErrRevertExpired
	}
	if session.Gateway == nil {
		return ApplyResult{}, fmt.Errorf("%w: gateway is required", ErrInvalidRequest)
	}
	snapshots, err := e.store.Snapshots(ctx, batchID)
	if err != nil {
		return ApplyResult{}, err
	}

	revertBatchID := uuid.NewString()
	if err := e.beginPool(original.PoolID, revertBatchID); err != nil {
		return ApplyResult{}, err
	}
	defer e.endPool(original.PoolID)
	if err := e.gate.Acquire(ctx); err != nil {
		return ApplyResult{}, err
	}
	defer e.gate.Release()

	roster, err := session.Gateway.AuthFiles(ctx)
	if err != nil {
		return ApplyResult{}, err
	}
	cards := make([]ApplyCardResult, 0, len(snapshots))
	plans := make([]cardPlan, 0, len(snapshots))
	for _, snapshot := range snapshots {
		card := ApplyCardResult{
			AuthIndex:      snapshot.AuthIndex,
			Name:           snapshot.Name,
			DisplayName:    snapshot.DisplayName,
			TargetPriority: priorityOrZero(snapshot.OldPriority),
		}
		live, ok := findLiveFile(roster.Files, snapshot.AuthIndex, snapshot.Name)
		switch {
		case !snapshot.MayHaveWritten(original):
			// The preview calls this card skipped_not_written; the execution uses
			// the same status so one card has one name in both phases.
			card.Status = CardSkippedNotWritten
			card.Message = "这一批没有写这张"
		case !ok:
			card.Status = CardSkippedChanged
			card.ErrorCode = ErrorIdentityChanged
			// The revert row's "old" is the number the card holds now. A missing
			// card has none to show, so the field carries 0 instead of null and
			// the row never renders as an em dash.
			card.OldPriority = intPointer(0)
			card.Message = "这张卡已经换了，不动它"
		case live.Priority == priorityOrZero(snapshot.OldPriority):
			card.Status = CardSkippedChanged
			card.OldPriority = intPointer(live.Priority)
			card.Message = "现在已经是写之前的数字，不动它"
		case live.Priority != snapshot.NewPriority:
			card.Status = CardSkippedChanged
			card.OldPriority = intPointer(live.Priority)
			card.Message = fmt.Sprintf("写入之后被改成了 %d，不动它", live.Priority)
		default:
			card.Status = ""
			card.OldPriority = nullablePriority(live.Priority)
			index := len(cards)
			plans = append(plans, cardPlan{
				index:       index,
				result:      card,
				eligible:    true,
				oldPriority: nullablePriority(live.Priority),
				target:      priorityOrZero(snapshot.OldPriority),
			})
		}
		cards = append(cards, card)
	}

	provider, planType := splitPoolID(original.PoolID)
	// The eligible cards still have an empty status: writeCards fills in applied,
	// failed and not_attempted, so counting them here would count them twice.
	// Requested is this revert's work set: the cards whose live value still
	// equals what this batch wrote. A card skipped because the operator changed
	// it is outside the work set, so a revert whose restorable cards all succeed
	// reports success next to skipped cards.
	counts := Counts{Requested: len(plans)}
	for _, card := range cards {
		if card.Status != "" {
			counts.Skipped++
		}
	}
	revertBatch := Batch{
		ID:              revertBatchID,
		PoolID:          original.PoolID,
		Provider:        provider,
		PlanType:        planType,
		Source:          SourceManual,
		Action:          ActionRevert,
		Reason:          "撤回",
		Result:          BatchRunning,
		RevertOfBatchID: original.ID,
		RequestedCount:  len(snapshots),
		CreatedAtMS:     nowMS,
	}
	if len(plans) == 0 {
		if err := e.store.CreateBatch(ctx, revertBatch, nil); err != nil {
			return ApplyResult{}, fmt.Errorf("%w: %v", ErrRecordUnavailable, err)
		}
		reasonCode := ReasonAllChanged
		summary := BatchSummary{Result: BatchNothingWritten, ReasonCode: reasonCode, Skipped: counts.Skipped}
		recCtx, cancel := e.recordContext(ctx)
		err := e.store.CompleteBatch(recCtx, revertBatch.ID, summary, e.now().UnixMilli())
		cancel()
		if err != nil {
			return ApplyResult{}, fmt.Errorf("%w: %v", ErrRecordUnavailable, err)
		}
		return ApplyResult{
			BatchID:         revertBatch.ID,
			RevertOfBatchID: original.ID,
			PoolID:          revertBatch.PoolID,
			Provider:        revertBatch.Provider,
			Source:          revertBatch.Source,
			Result:          BatchNothingWritten,
			ReasonCode:      reasonCode,
			Counts:          counts,
			Cards:           cards,
		}, nil
	}

	sort.SliceStable(plans, func(first, second int) bool {
		if plans[first].target != plans[second].target {
			return plans[first].target < plans[second].target
		}
		return plans[first].result.AuthIndex < plans[second].result.AuthIndex
	})
	revertSnapshots := make([]Snapshot, 0, len(plans))
	for _, plan := range plans {
		revertSnapshots = append(revertSnapshots, Snapshot{
			BatchID:     revertBatch.ID,
			AuthIndex:   plan.result.AuthIndex,
			Name:        plan.result.Name,
			DisplayName: plan.result.DisplayName,
			OldPriority: plan.oldPriority,
			NewPriority: plan.target,
			WriteState:  SnapshotPending,
		})
	}
	if err := e.store.CreateBatch(ctx, revertBatch, revertSnapshots); err != nil {
		return ApplyResult{}, fmt.Errorf("%w: %v", ErrRecordUnavailable, err)
	}
	result := e.writeCards(ctx, session, revertBatch, plans, cards, &counts, ActionRevert)
	result.RevertOfBatchID = original.ID
	return result, nil
}

func (e *Engine) Adjustments(ctx context.Context, query AdjustmentQuery) (AdjustmentPage, error) {
	if query.Limit <= 0 {
		query.Limit = 50
	}
	if query.Limit > 200 {
		query.Limit = 200
	}
	page, err := e.store.Adjustments(ctx, query)
	if err != nil {
		return AdjustmentPage{}, err
	}
	if len(page.Items) > 0 {
		nowMS := e.now().UnixMilli()
		batches := make(map[string]*Batch, len(page.Items))
		for index := range page.Items {
			if page.Items[index].Result != "attempt" {
				continue
			}
			batch, seen := batches[page.Items[index].BatchID]
			if !seen {
				loaded, err := e.store.Batch(ctx, page.Items[index].BatchID)
				if err == nil {
					batch = &loaded
				}
				batches[page.Items[index].BatchID] = batch
			}
			// A live batch inside its budget is still writing, so its attempt row must
			// not read as a failure while the page polls. Anything else - a batch
			// that outlived its budget or could not be read - is interrupted.
			if batch != nil && batch.Result == BatchRunning &&
				nowMS-batch.CreatedAtMS <= e.options.BatchTimeout.Milliseconds() {
				page.Items[index].Result = AdjustmentInProgress
				page.Items[index].ErrorCode = ""
				continue
			}
			page.Items[index].Result = "failure"
			page.Items[index].ErrorCode = ErrorInterrupted
		}
	}
	return page, nil
}

func (e *Engine) LatestRevertableBatch(ctx context.Context, poolID string) (*Batch, error) {
	return e.store.LatestRevertableBatch(ctx, poolID, e.now().UnixMilli())
}

func (e *Engine) LastSet(ctx context.Context, authIndex string) (Baseline, bool, error) {
	return e.store.Baseline(ctx, authIndex)
}

func (e *Engine) LastAdjustmentAt(ctx context.Context, poolID string) (*int64, error) {
	return e.store.LastAdjustmentAt(ctx, poolID)
}

func (e *Engine) CardAdjustmentCounts(ctx context.Context, authIndexes []string, sinceMS int64) (map[string]int, error) {
	return e.store.AdjustmentCounts(ctx, authIndexes, sinceMS)
}

// RecoverInterrupted closes batches a previous process left running. Their
// snapshots become uncertain, so a revert compares the live value instead of
// claiming the batch never wrote a card. S10 calls this once at startup.
func (e *Engine) RecoverInterrupted(ctx context.Context) (int, error) {
	if e == nil || e.store == nil {
		return 0, errors.New("lending engine is not initialized")
	}
	batches, err := e.store.RunningBatches(ctx)
	if err != nil {
		return 0, err
	}
	nowMS := e.now().UnixMilli()
	recovered := 0
	for _, batch := range batches {
		snapshots, err := e.store.Snapshots(ctx, batch.ID)
		if err != nil {
			return recovered, err
		}
		applied := 0
		for _, snapshot := range snapshots {
			state := snapshot.WriteState
			if state == SnapshotPending {
				state = SnapshotUncertain
				if err := e.store.SetSnapshotWriteState(ctx, batch.ID, snapshot.AuthIndex, state); err != nil {
					return recovered, err
				}
			}
			if state != SnapshotPending {
				applied++
			}
		}
		if err := e.store.InterruptAdjustments(ctx, batch.ID, nowMS, ErrorInterrupted); err != nil {
			return recovered, err
		}
		notAttempted := batch.RequestedCount - applied
		if notAttempted < 0 {
			notAttempted = 0
		}
		summary := BatchSummary{
			Result:       BatchInterrupted,
			ReasonCode:   ReasonInterrupted,
			Applied:      applied,
			NotAttempted: notAttempted,
		}
		if err := e.store.CompleteBatch(ctx, batch.ID, summary, nowMS); err != nil {
			return recovered, err
		}
		recovered++
	}
	return recovered, nil
}
