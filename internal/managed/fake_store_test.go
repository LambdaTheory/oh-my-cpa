package managed

import (
	"context"
	"sync"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// fakeStore is the in-memory Store the guard-rail tests run against. It is
// deliberately a plain map, so a failing assertion points at the rule rather than
// at SQL.
type fakeStore struct {
	mu         sync.Mutex
	providers  map[string]ProviderState
	pools      map[string]PoolState
	proposals  map[string]Proposal
	settings   Settings
	baselines  map[string]Baseline
	counts     map[string]int
	failOnSave bool
	// settingsErr makes the first settings read fail, which is how a recovery
	// failure is simulated without a broken database.
	settingsErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		providers: map[string]ProviderState{},
		pools:     map[string]PoolState{},
		proposals: map[string]Proposal{},
		settings:  Settings{WebEnabled: false, NotificationLevel: string(lending.NotifyLevelAll)},
		baselines: map[string]Baseline{},
		counts:    map[string]int{},
	}
}

func (f *fakeStore) ListManagedProviders(context.Context) ([]ProviderState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]ProviderState, 0, len(f.providers))
	for _, state := range f.providers {
		out = append(out, state)
	}
	return out, nil
}

func (f *fakeStore) GetManagedProvider(_ context.Context, provider string) (ProviderState, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, ok := f.providers[provider]
	return state, ok, nil
}

func (f *fakeStore) SaveManagedProvider(_ context.Context, state ProviderState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.providers[state.Provider] = state
	return nil
}

func (f *fakeStore) RemoveManagedProvider(_ context.Context, provider string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.providers, provider)
	for poolID, pool := range f.pools {
		if pool.Provider == provider {
			delete(f.pools, poolID)
		}
	}
	for poolID, proposal := range f.proposals {
		if proposal.Provider == provider {
			delete(f.proposals, poolID)
		}
	}
	return nil
}

func (f *fakeStore) GetManagedPool(_ context.Context, poolID string) (PoolState, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, ok := f.pools[poolID]
	return state, ok, nil
}

func (f *fakeStore) SaveManagedPool(_ context.Context, state PoolState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pools[state.PoolID] = state
	return nil
}

// LastLendingAdjustmentAt mirrors the repository's shared write history: the
// pool's most recent successful adjustment, whichever side made it.
func (f *fakeStore) LastLendingAdjustmentAt(_ context.Context, poolID string) (*int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, ok := f.pools[poolID]
	if !ok || state.LastAdjustmentAtMS == nil {
		return nil, nil
	}
	value := *state.LastAdjustmentAtMS
	return &value, nil
}

func (f *fakeStore) GetManagedProposal(_ context.Context, poolID string) (Proposal, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	proposal, ok := f.proposals[poolID]
	return proposal, ok, nil
}

func (f *fakeStore) SaveManagedProposal(_ context.Context, proposal Proposal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.proposals[proposal.PoolID] = proposal
	return nil
}

func (f *fakeStore) DeleteManagedProposal(_ context.Context, poolID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.proposals, poolID)
	return nil
}

func (f *fakeStore) DeleteManagedProposals(_ context.Context, provider string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for poolID, proposal := range f.proposals {
		if proposal.Provider == provider {
			delete(f.proposals, poolID)
		}
	}
	return nil
}

func (f *fakeStore) GetManagedSettings(context.Context) (Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.settingsErr != nil {
		return Settings{}, f.settingsErr
	}
	return f.settings, nil
}

func (f *fakeStore) SaveManagedSettings(_ context.Context, settings Settings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings = settings
	return nil
}

func (f *fakeStore) ListPriorityBaselines(_ context.Context, authIndexes []string) (map[string]Baseline, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]Baseline{}
	for _, index := range authIndexes {
		if baseline, ok := f.baselines[index]; ok {
			out[index] = baseline
		}
	}
	return out, nil
}

func (f *fakeStore) UpsertPriorityBaseline(_ context.Context, baseline Baseline) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.baselines[baseline.AuthIndex] = baseline
	return nil
}

func (f *fakeStore) CardDailyCounts(_ context.Context, authIndexes []string, day string) (map[string]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for _, index := range authIndexes {
		if count, ok := f.counts[index+"|"+day]; ok {
			out[index] = count
		}
	}
	return out, nil
}

func (f *fakeStore) IncrementCardDailyCount(_ context.Context, authIndex, day string, _ int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := authIndex + "|" + day
	f.counts[key]++
	return f.counts[key], nil
}
