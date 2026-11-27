package lending

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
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
// never waits on a lock.
func (e *Engine) ensureEnabled(ctx context.Context) error {
	if e.options.Enabled == nil {
		return nil
	}
	enabled, _ := e.options.Enabled(ctx)
	if !enabled {
		return ErrLendingDisabled
	}
	return nil
}

// Apply writes one pool's recommendation. The target for every card is
// recomputed from the advice inside the write window; the request's target is
// only compared with it.
func (e *Engine) Apply(ctx context.Context, session Session, request ApplyRequest) (ApplyResult, error) {
	if e == nil || e.store == nil {
		return ApplyResult{}, errors.New("lending engine is not initialized")
	}
	if err := validateApplyRequest(&request); err != nil {
		return ApplyResult{}, err
	}
	if session.Gateway == nil || session.Advice == nil {
		return ApplyResult{}, fmt.Errorf("%w: gateway and advice are required", ErrInvalidRequest)
	}
	if err := e.ensureEnabled(ctx); err != nil {
		return ApplyResult{}, err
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
		counts.Skipped++
	}
	cards := applyCardResults(plans)
	if len(eligible) == 0 {
		return e.finishNothing(ctx, batchID, request, source, reason, nothingReason(plans), nowMS, cards)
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
		})
	}
	if err := e.store.CreateBatch(ctx, batch, snapshots); err != nil {
		return ApplyResult{}, fmt.Errorf("%w: %v", ErrRecordUnavailable, err)
	}

	result := e.writeCards(ctx, session, batch, eligible, cards, &counts, ActionWrite)
	result.RevertOfBatchID = ""
	if counts.Applied > 0 {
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
	live, ok := findLiveFile(files, card.AuthIndex, card.Name)
	if !ok {
		result.Status = CardSkippedChanged
		result.ErrorCode = ErrorIdentityChanged
		result.Message = "这张卡已经换了，这次没写"
		return cardPlan{result: result}
	}
	result.OldPriority = nullablePriority(live.Priority)
	if live.Priority != priorityOrZero(card.CurrentPriority) {
		result.Status = CardSkippedChanged
		result.Message = "刚刚有人改过，这次没写"
		return cardPlan{result: result}
	}
	result.Status = ""
	return cardPlan{result: result, eligible: true, oldPriority: nullablePriority(live.Priority), target: card.TargetPriority}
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
	summary := BatchSummary{
		Result:       BatchNothingWritten,
		ReasonCode:   reasonCode,
		Applied:      counts.Applied,
		Failed:       counts.Failed,
		Skipped:      counts.Skipped,
		NotAttempted: counts.NotAttempted,
	}
	if err := e.store.CompleteBatch(ctx, batch.ID, summary, nowMS); err != nil {
		return ApplyResult{}, fmt.Errorf("%w: %v", ErrRecordUnavailable, err)
	}
	return ApplyResult{
		BatchID:    batch.ID,
		PoolID:     batch.PoolID,
		Provider:   batch.Provider,
		Source:     batch.Source,
		Result:     BatchNothingWritten,
		ReasonCode: reasonCode,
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
	stopped := false
	failureReason := ""
	for _, plan := range ordered {
		if stopped {
			cards[plan.index].Status = CardNotAttempted
			counts.NotAttempted++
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
		if _, patchErr := session.Gateway.PatchAuthFileFields(ctx, plan.result.Name, map[string]any{"priority": plan.target}); patchErr != nil {
			_ = e.store.CompleteAdjustment(ctx, adjustmentID, "failure", ErrorCPARejected, session.Audit, e.now().UnixMilli())
			cards[plan.index].Status = CardRefused
			cards[plan.index].ErrorCode = ErrorCPARejected
			cards[plan.index].Message = "CPA 没有接受这次修改"
			counts.Failed++
			stopped = true
			failureReason = ReasonRefused
			continue
		}
		roster, readErr := session.Gateway.AuthFiles(ctx)
		live, found := findLiveFile(roster.Files, plan.result.AuthIndex, plan.result.Name)
		if readErr != nil || !found || live.Priority != plan.target {
			_ = e.store.CompleteAdjustment(ctx, adjustmentID, "failure", ErrorReadbackMismatch, session.Audit, e.now().UnixMilli())
			cards[plan.index].Status = CardReadbackMismatch
			cards[plan.index].ErrorCode = ErrorReadbackMismatch
			if found {
				cards[plan.index].NewPriority = nullablePriority(live.Priority)
			}
			cards[plan.index].Message = "写进去了，但读回来还是旧数字"
			counts.Failed++
			stopped = true
			failureReason = ReasonReadbackMismatch
			continue
		}
		cards[plan.index].Status = CardApplied
		cards[plan.index].NewPriority = intPointer(plan.target)
		counts.Applied++
		if err := e.store.MarkSnapshotWritten(ctx, batch.ID, plan.result.AuthIndex); err != nil {
			result.Warnings = append(result.Warnings, "snapshot not marked written: "+err.Error())
		}
		if err := e.store.UpsertBaseline(ctx, Baseline{
			AuthIndex:   plan.result.AuthIndex,
			Name:        plan.result.Name,
			Provider:    batch.Provider,
			Priority:    plan.target,
			Source:      batch.Source,
			BatchID:     batch.ID,
			UpdatedAtMS: e.now().UnixMilli(),
		}); err != nil {
			result.Warnings = append(result.Warnings, "baseline not updated: "+err.Error())
		}
		if err := e.store.CompleteAdjustment(ctx, adjustmentID, "success", "", session.Audit, e.now().UnixMilli()); err != nil {
			result.Warnings = append(result.Warnings, "outcome record not completed: "+err.Error())
		}
	}

	summary := BatchSummary{
		Applied:      counts.Applied,
		Failed:       counts.Failed,
		Skipped:      counts.Skipped,
		NotAttempted: counts.NotAttempted,
	}
	switch {
	case counts.Applied == 0:
		summary.Result = BatchNothingWritten
		summary.ReasonCode = failureReason
		if summary.ReasonCode == "" {
			summary.ReasonCode = ReasonNoneEligible
		}
	case counts.Applied < counts.Requested:
		summary.Result = BatchPartial
	default:
		summary.Result = BatchSuccess
	}
	if err := e.store.CompleteBatch(ctx, batch.ID, summary, e.now().UnixMilli()); err != nil {
		result.Warnings = append(result.Warnings, "batch record not completed: "+err.Error())
	}
	result.Result = summary.Result
	result.ReasonCode = summary.ReasonCode
	result.Counts = *counts
	return result
}

func countResults(cards []ApplyCardResult) Counts {
	counts := Counts{Requested: len(cards)}
	for _, card := range cards {
		switch card.Status {
		case CardApplied:
			counts.Applied++
		case CardSkippedChanged, CardSkippedAdviceChanged, CardSkippedNotEligible:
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
		case !snapshot.Written:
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
	original, err := e.store.Batch(ctx, batchID)
	if err != nil {
		return ApplyResult{}, err
	}
	if original.Action != ActionWrite {
		return ApplyResult{}, ErrRevertNotAllowed
	}
	if err := e.ensureEnabled(ctx); err != nil {
		return ApplyResult{}, err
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
		case !snapshot.Written:
			card.Status = CardSkippedChanged
			card.Message = "这一批没有写这张，不动它"
		case !ok:
			card.Status = CardSkippedChanged
			card.ErrorCode = ErrorIdentityChanged
			card.Message = "这张卡已经换了，不动它"
		case live.Priority == priorityOrZero(snapshot.OldPriority):
			card.Status = CardSkippedChanged
			card.Message = "现在已经是写之前的数字，不动它"
		case live.Priority != snapshot.NewPriority:
			card.Status = CardSkippedChanged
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
	// Requested counts what this revert set out to restore; a card skipped
	// because the operator changed it is not a shortfall, which is why a revert
	// whose restorable cards all succeed reports success next to skipped cards.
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
		if err := e.store.CompleteBatch(ctx, revertBatch.ID, summary, e.now().UnixMilli()); err != nil {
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
	for index := range page.Items {
		if page.Items[index].Result == "attempt" {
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

func (e *Engine) PruneBatches(ctx context.Context, beforeMS int64) (int64, error) {
	return e.store.DeleteBatchesBefore(ctx, beforeMS)
}
