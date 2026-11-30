import type { ReactNode } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { LendingManagedPauseAll } from '../src/pages/quota/managed/LendingManagedPauseAll';
import type { LendingManagedStatus } from '../src/api/lendingManaged';

vi.mock('../src/api/lendingManaged', () => ({
  fetchLendingManaged: vi.fn(),
  pauseAllLendingManaged: vi.fn(),
}));

import { fetchLendingManaged, pauseAllLendingManaged } from '../src/api/lendingManaged';

const NOW = Date.parse('2026-11-27T10:00:00Z');
const fetchMock = vi.mocked(fetchLendingManaged);
const pauseAllMock = vi.mocked(pauseAllLendingManaged);

function status(overrides: Partial<LendingManagedStatus> = {}): LendingManagedStatus {
  return {
    provider: 'codex',
    state: 'running',
    reason_code: '',
    reason: '',
    reason_values: {},
    since_ms: NOW,
    last_adjustment: null,
    next_earliest_ms: null,
    daily_limit_reached: false,
    ...overrides,
  };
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
  fetchMock.mockReset();
  pauseAllMock.mockReset();
  fetchMock.mockResolvedValue({ providers: [] });
  pauseAllMock.mockResolvedValue({ providers: [] });
});

describe('the page header pause-all control', () => {
  it('is absent while nothing is managed, and reads the managed endpoint on its own', async () => {
    wrap(<LendingManagedPauseAll />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole('button', { name: '全部暂停' })).toBeNull();
  });

  it('stays absent when the managed read failed, rather than inventing a stop', async () => {
    fetchMock.mockRejectedValue(new Error('offline'));
    wrap(<LendingManagedPauseAll />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(screen.queryByRole('button', { name: '全部暂停' })).toBeNull();
  });

  it('appears once any provider is managed, even with the master switch off', async () => {
    fetchMock.mockResolvedValue({ providers: [status(), status({ provider: 'claude', state: 'paused' })] });
    wrap(<LendingManagedPauseAll />);
    const button = await screen.findByRole('button', { name: '全部暂停' });
    fireEvent.click(button);
    await waitFor(() => expect(pauseAllMock).toHaveBeenCalledTimes(1));
  });
});
