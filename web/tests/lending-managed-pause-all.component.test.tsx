import type { ReactNode } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { LendingManagedPauseAll } from '../src/pages/quota/managed/LendingManagedPauseAll';
import type { LendingOverview, LendingPool } from '../src/types/quota';

vi.mock('../src/api/lendingManaged', () => ({
  pauseAllLendingManaged: vi.fn(),
}));

import { pauseAllLendingManaged } from '../src/api/lendingManaged';

const NOW = Date.parse('2026-11-27T10:00:00Z');
const pauseAllMock = vi.mocked(pauseAllLendingManaged);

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
    ...overrides,
  };
}

function lending(pools: LendingPool[], overrides: Partial<LendingOverview> = {}): LendingOverview {
  return { generated_at_ms: NOW, pools, unpooled_count: 0, unpooled: [], ...overrides };
}

function wrap(children: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter><I18nProvider><AntdApp>{children}</AntdApp></I18nProvider></MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  pauseAllMock.mockReset();
  pauseAllMock.mockResolvedValue({ providers: [] });
});

describe('the page header pause-all control', () => {
  it('is absent while nothing is managed', () => {
    wrap(<LendingManagedPauseAll lending={lending([pool(), pool({ managed_state: 'not_managed' })])} />);
    expect(screen.queryByRole('button', { name: '全部暂停' })).toBeNull();
  });

  it('is absent when the overview is missing', () => {
    wrap(<LendingManagedPauseAll lending={null} />);
    expect(screen.queryByRole('button', { name: '全部暂停' })).toBeNull();
  });

  it('appears once any provider is managed, even with the master switch off', async () => {
    pauseAllMock.mockResolvedValue({ providers: [] });
    wrap(<LendingManagedPauseAll lending={lending([
      pool({ managed_state: 'running' }),
      pool({ id: 'claude:max', provider: 'claude', managed_state: 'paused' }),
    ], { write_enabled: false })} />);
    const button = screen.getByRole('button', { name: '全部暂停' });
    fireEvent.click(button);
    await waitFor(() => expect(pauseAllMock).toHaveBeenCalledTimes(1));
  });
});
