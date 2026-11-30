import type { PropsWithChildren } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { LendingManagedRecords } from '../src/pages/quota/managed/LendingManagedRecords';
import type { LendingAdjustmentItem, LendingAdjustmentsPage } from '../src/api/lendingManaged';

vi.mock('../src/api/lendingManaged', () => ({
  fetchLendingAdjustments: vi.fn(),
}));

vi.mock('../src/utils/TimeZoneProvider', () => ({
  TimeZoneProvider: ({ children }: PropsWithChildren) => <>{children}</>,
  useTimeZone: () => 'UTC',
  useTimeZoneSetting: () => ['UTC', () => {}],
}));

import { fetchLendingAdjustments } from '../src/api/lendingManaged';

const fetchMock = vi.mocked(fetchLendingAdjustments);

function item(overrides: Partial<LendingAdjustmentItem> = {}): LendingAdjustmentItem {
  return {
    id: 1,
    occurred_at_ms: Date.parse('2026-11-27T09:00:00Z'),
    completed_at_ms: Date.parse('2026-11-27T09:00:02Z'),
    source: 'auto',
    action: 'write',
    pool_id: 'codex:pro',
    provider: 'codex',
    auth_index: 'a1',
    name: 'codex-a.json',
    old_priority: 0,
    new_priority: 10,
    reason: 'The recommended order changed',
    result: 'success',
    error_code: '',
    batch_id: 'batch-1',
    ...overrides,
  };
}

function page(items: LendingAdjustmentItem[], nextCursor = ''): LendingAdjustmentsPage {
  return { items, next_cursor: nextCursor };
}

function renderRecords() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <I18nProvider><LendingManagedRecords provider="codex" /></I18nProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  fetchMock.mockReset();
});

describe('the managed adjustment records', () => {
  it('reads the newest row first with time, source, card and reason', async () => {
    fetchMock.mockResolvedValue(page([
      item(),
      item({ id: 2, auth_index: 'a2', name: 'codex-b.json', old_priority: null, new_priority: 20, source: 'manual', result: 'failure' }),
    ]));
    const { container } = renderRecords();
    const rows = await waitFor(() => {
      const found = container.querySelectorAll('[data-lending-managed-record]');
      expect(found.length).toBe(2);
      return found;
    });
    expect(rows[0].textContent).toContain('11/27 09:00 · 自动');
    expect(rows[0].textContent).toContain('codex-a.json 0 → 10 · 已生效');
    // O-4: the row's position already says this is the reason, so the prefix is gone.
    expect(rows[0].textContent).toContain('推荐的先后顺序变了');
    expect(rows[0].textContent).not.toContain('原因：');
    expect(rows[1].textContent).toContain('11/27 09:00 · 手动');
    // F-5: an unset original number is 0; the dash is only for a read-back number that is null.
    expect(rows[1].textContent).toContain('codex-b.json 0 → 20 · 没写进去');
  });

  it('asks for the next page only when the operator opens it', async () => {
    fetchMock.mockImplementation(async (_query) => {
      const cursor = _query?.cursor;
      return cursor ? page([item({ id: 3, auth_index: 'a3', name: 'codex-c.json' })]) : page([item()], 'cursor-1');
    });
    const { container } = renderRecords();
    await waitFor(() => expect(container.querySelectorAll('[data-lending-managed-record]').length).toBe(1));
    fireEvent.click(screen.getByRole('button', { name: '看更早的' }));
    await waitFor(() => expect(container.querySelectorAll('[data-lending-managed-record]').length).toBe(2));
    expect(fetchMock).toHaveBeenLastCalledWith({ provider: 'codex', limit: 20, cursor: 'cursor-1' });
    expect(screen.queryByRole('button', { name: '看更早的' })).toBeNull();
  });

  it('lists every write including a revert, and says an uncertain attempt is uncertain', async () => {
    fetchMock.mockResolvedValue(page([
      item({ id: 1, result: 'uncertain', new_priority: null, error_code: 'unknown' }),
      item({ id: 2, action: 'revert', source: 'manual', reason: '撤回' }),
      item({ id: 3, result: 'failure' }),
    ]));
    const { container } = renderRecords();
    await waitFor(() => expect(container.querySelectorAll('[data-lending-managed-record]').length).toBe(3));
    const rows = [...container.querySelectorAll('[data-lending-managed-record]')];
    // AC-37 and case M-68: the undo is a write of its own and keeps its record beside the change.
    expect(rows.map((row) => row.getAttribute('data-lending-managed-record'))).toEqual(['1', '2', '3']);
    expect(rows[0].textContent).toContain('结果不确定');
    expect(rows[0].textContent).not.toContain('没写进去');
    expect(rows[1].textContent).toContain('手动');
    expect(rows[1].textContent).toContain('撤回');
    expect(rows[2].textContent).toContain('没写进去');
  });

  it('maps the backend reason strings exactly and shows nothing for an unknown one', async () => {
    fetchMock.mockResolvedValue(page([
      item({ id: 1, reason: '按推荐配置' }),
      item({ id: 2, reason: '撤回', source: 'manual' }),
      item({ id: 3, reason: 'The recommended order changed' }),
      item({ id: 4, reason: 'Joining managed hosting', source: 'auto' }),
      item({ id: 5, reason: '重试时读到已是 7', result: 'success' }),
      item({ id: 6, reason: 'a sentence the console does not know' }),
    ]));
    const { container } = renderRecords();
    await waitFor(() => expect(container.querySelectorAll('[data-lending-managed-record]').length).toBe(6));
    const text = container.textContent ?? '';
    expect(text).toContain('按推荐配置');
    expect(text).toContain('撤回');
    expect(text).toContain('推荐的先后顺序变了');
    expect(text).toContain('加入托管，先按推荐配好');
    expect(text).toContain('重试时读到已是 7');
    expect(text).not.toContain('原因：');
    expect(text).not.toContain('a sentence the console does not know');
  });

  it('states an empty log instead of an empty box', async () => {
    fetchMock.mockResolvedValue(page([]));
    renderRecords();
    expect(await screen.findByText('还没有记录')).toBeTruthy();
  });

  it('names an in-flight attempt as still writing', async () => {
    // F-10: the read projection reports a card whose batch is still running as `in_progress`; the row
    // needs its own state word instead of running into the reason block with no status.
    fetchMock.mockResolvedValue(page([
      item({ id: 1, result: 'in_progress', old_priority: 10, new_priority: 0, reason: 'The recommended order changed' }),
    ]));
    const { container } = renderRecords();
    await waitFor(() => expect(container.querySelectorAll('[data-lending-managed-record]').length).toBe(1));
    const row = container.querySelector('[data-lending-managed-record]') as HTMLElement;
    expect(row.textContent).toContain('codex-a.json 10 → 0 · 写入中');
  });

  it('offers a retry when the log could not be read', async () => {
    fetchMock.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(page([item()]));
    const { container } = renderRecords();
    expect(await screen.findByRole('button', { name: /重\s*试/ })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /重\s*试/ }));
    await waitFor(() => expect(container.querySelectorAll('[data-lending-managed-record]').length).toBe(1));
  });

  it('links to the operation audit for the rows this list truncates', async () => {
    fetchMock.mockResolvedValue(page([item()]));
    renderRecords();
    const link = await screen.findByRole('link', { name: '在操作审计里看全部' });
    expect(link.getAttribute('href')).toBe('/audit');
  });
});
