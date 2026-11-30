import type { ReactNode } from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider, makeT } from '../src/i18n';
import { WriteResultRows } from '../src/pages/quota/apply/LendingWriteResult';
import { LendingManagedJoinDialog } from '../src/pages/quota/managed/LendingManagedJoinDialog';
import { LendingManagedRecords } from '../src/pages/quota/managed/LendingManagedRecords';
import { LendingManagedStatusBar } from '../src/pages/quota/managed/LendingManagedStatusBar';
import type { LendingApplyCardStatus, LendingApplyResponse, LendingManagedStatus } from '../src/api/lendingManaged';
import type { LendingCard, LendingPool } from '../src/types/quota';

vi.mock('../src/api/lendingManaged', () => ({
  fetchLendingManaged: vi.fn(),
  fetchLendingAdjustments: vi.fn(),
  joinLendingManaged: vi.fn(),
}));

vi.mock('../src/utils/TimeZoneProvider', () => ({
  TimeZoneProvider: ({ children }: { children: ReactNode }) => <>{children}</>,
  useTimeZone: () => 'UTC',
  useTimeZoneSetting: () => ['UTC', () => {}],
}));

import { fetchLendingAdjustments, fetchLendingManaged } from '../src/api/lendingManaged';

const NOW = Date.parse('2026-11-27T10:00:00Z');
const statusMock = vi.mocked(fetchLendingManaged);
const recordsMock = vi.mocked(fetchLendingAdjustments);

function wrap(children: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter><I18nProvider><AntdApp>{children}</AntdApp></I18nProvider></MemoryRouter>
    </QueryClientProvider>,
  );
}

function pool(overrides: Partial<LendingPool> = {}): LendingPool {
  return {
    id: 'codex:pro',
    provider: 'codex',
    plan_type: 'pro',
    state: 'advised',
    is_reference: false,
    is_balanced: false,
    needs_change_count: 0,
    hold_count: 0,
    reason_codes: [],
    cards: [],
    outside_cards: [],
    managed_state: 'running',
    ...overrides,
  };
}

function status(overrides: Partial<LendingManagedStatus> = {}): LendingManagedStatus {
  return {
    provider: 'codex',
    state: 'running',
    reason_code: '',
    reason: '',
    since_ms: NOW,
    last_adjustment: null,
    next_earliest_ms: null,
    daily_limit_reached: false,
    ...overrides,
  };
}

beforeEach(() => {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent: () => false,
  }));
  statusMock.mockReset();
  recordsMock.mockReset();
  statusMock.mockResolvedValue({ providers: [status()] });
  recordsMock.mockResolvedValue({ items: [], next_cursor: '' });
});

describe('managed copy with the real catalog', () => {
  it('states a managed provider that has never adjusted without leaving a placeholder', async () => {
    const { container } = wrap(<LendingManagedStatusBar pool={pool()} writeEnabled />);
    await waitFor(() => expect(statusMock).toHaveBeenCalled());
    expect(container.textContent).not.toContain('最近一次');
    expect(container.textContent).not.toContain('{');
  });

  it('shows nothing for a reason code it does not know, not the backend supplement', async () => {
    statusMock.mockResolvedValue({ providers: [status({ state: 'failed', reason_code: 'future_code', reason: '来自后端' })] });
    const { container } = wrap(<LendingManagedStatusBar pool={pool({ managed_state: 'paused' })} writeEnabled />);
    // The retry action only appears once the provider status has been applied, so this wait makes
    // the absence below a statement about the loaded status rather than about the first paint.
    await waitFor(() => expect(container.querySelector('[data-lending-managed-action="retry"]')).not.toBeNull());
    expect(container.querySelector('[data-lending-managed-reason]')).toBeNull();
    expect(container.textContent).not.toContain('来自后端');
    expect(container.textContent).not.toContain('{');
  });

  it('does not print braces in the result page when priorities are unset', () => {
    const apply: LendingApplyResponse = {
      batch_id: 'b1',
      pool_id: 'codex:pro',
      provider: 'codex',
      source: 'manual',
      result: 'nothing_written',
      counts: { requested: 1, applied: 0, failed: 1, skipped: 0, not_attempted: 0 },
      cards: [{
        auth_index: 'a1',
        name: 'codex-a.json',
        status: 'future_status' as LendingApplyCardStatus,
        old_priority: null,
        target_priority: 10,
        new_priority: null,
        error_code: '',
        message: '后端的新说法',
      }],
    };
    const { container } = wrap(<WriteResultRows cards={apply.cards} t={makeT('zh')} flow="apply" />);
    expect(container.textContent).toContain('后端的新说法');
    expect(container.textContent).not.toContain('{');
  });

  it('leaves a configure-first card out of the list when its priority cannot be read', () => {
    const card: LendingCard = {
      auth_index: 'a1',
      name: 'codex-a.json',
      display_name: 'A',
      role: 'suggested',
      priority_known: false,
      priority_is_default: false,
      is_comparable: false,
      can_edit_priority: true,
      suggested_priority: 10,
      needs_change: true,
      reason_codes: [],
    };
    wrap(
      <LendingManagedJoinDialog open provider="codex" pools={[pool({ cards: [card] })]} onClose={() => {}} />,
    );
    // A card whose current number cannot be read is not an item to confirm a write on, so the
    // configure-first list has nothing to name (PRD v1.0.5).
    expect(document.querySelector('[data-lending-managed-join-dialog]')).not.toBeNull();
    expect(document.querySelector('[data-lending-managed-join-card="a1"]')).toBeNull();
    expect(screen.queryByText(/A 现在/)).toBeNull();
    expect(screen.getByText('加入后只在先后变了才调')).toBeTruthy();
    expect(document.body.textContent).not.toContain('{');
  });

  it('names a known card in the configure-first list with its two numbers', () => {
    const card: LendingCard = {
      auth_index: 'a1',
      name: 'codex-a.json',
      display_name: 'A',
      role: 'suggested',
      priority_known: true,
      priority: 0,
      priority_is_default: false,
      is_comparable: false,
      can_edit_priority: true,
      suggested_priority: 10,
      needs_change: true,
      reason_codes: [],
    };
    wrap(
      <LendingManagedJoinDialog open provider="codex" pools={[pool({ cards: [card] })]} onClose={() => {}} />,
    );
    expect(document.querySelector('[data-lending-managed-join-card="a1"]')).not.toBeNull();
    expect(screen.getByText('A 现在 0 → 设成 10')).toBeTruthy();
    expect(document.body.textContent).not.toContain('{');
  });

  it('does not print braces in a record with no reason and no priorities', async () => {
    recordsMock.mockResolvedValue({
      items: [{
        id: 1,
        occurred_at_ms: NOW,
        completed_at_ms: NOW,
        source: 'auto',
        action: 'write',
        pool_id: 'codex:pro',
        provider: 'codex',
        auth_index: 'a1',
        name: '',
        old_priority: null,
        new_priority: null,
        reason: '',
        result: 'success',
        error_code: '',
        batch_id: 'b1',
      }],
      next_cursor: '',
    });
    const { container } = wrap(<LendingManagedRecords provider="codex" />);
    await waitFor(() => expect(container.querySelector('[data-lending-managed-record]')).toBeTruthy());
    expect(container.textContent).not.toContain('{');
  });
});
