import type { PropsWithChildren } from 'react';
import { render, screen } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { LendingManagedStatusBar } from '../src/pages/quota/managed/LendingManagedStatusBar';
import type { LendingManagedStatus } from '../src/api/lendingManaged';
import type { LendingPool } from '../src/types/quota';

vi.mock('../src/api/lendingManaged', () => ({
  fetchLendingManaged: vi.fn(),
  pauseLendingManaged: vi.fn(),
  resumeLendingManaged: vi.fn(),
  exitLendingManaged: vi.fn(),
  fetchLendingAdjustments: vi.fn(),
}));

vi.mock('../src/utils/TimeZoneProvider', () => ({
  TimeZoneProvider: ({ children }: PropsWithChildren) => <>{children}</>,
  useTimeZone: () => 'UTC',
  useTimeZoneSetting: () => ['UTC', () => {}],
}));

import { fetchLendingManaged } from '../src/api/lendingManaged';

const NOW = Date.parse('2026-11-27T10:00:00Z');
const managedMock = vi.mocked(fetchLendingManaged);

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
    reason_values: {},
    since_ms: NOW,
    last_adjustment: {
      occurred_at_ms: NOW - 3_600_000,
      batch_id: 'batch-1',
      source: 'auto',
      reason: 'The recommended order changed',
      cards: [
        { name: 'codex-a.json', old_priority: 0, new_priority: 10 },
        { name: 'codex-b.json', old_priority: 10, new_priority: 20 },
      ],
    },
    next_earliest_ms: NOW + 1_800_000,
    daily_limit_reached: false,
    ...overrides,
  };
}

function renderBar(value: LendingPool, writeEnabled = true) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <I18nProvider>
          <AntdApp><LendingManagedStatusBar pool={value} writeEnabled={writeEnabled} /></AntdApp>
        </I18nProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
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
  managedMock.mockReset();
  managedMock.mockResolvedValue({ providers: [status()] });
});

describe('the managed status bar', () => {
  it('states the last adjustment, the next earliest instant and the three actions while running', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      last_adjustment: {
        occurred_at_ms: NOW - 3_600_000,
        batch_id: 'batch-1',
        source: 'auto',
        reason: 'The recommended order changed',
        cards: [
          { name: 'codex-a.json', old_priority: null, new_priority: 10 },
          { name: 'codex-b.json', old_priority: 10, new_priority: 20 },
        ],
      },
    })] });
    const value = pool({
      cards: [
        {
          auth_index: 'auth-01', name: 'codex-a.json', display_name: 'credential-01', role: 'suggested',
          priority_known: true, priority_is_default: true, can_edit_priority: true,
          reason_codes: [], is_comparable: true,
        },
        {
          auth_index: 'auth-02', name: 'codex-b.json', display_name: 'credential-02', role: 'suggested',
          priority_known: true, priority_is_default: false, can_edit_priority: true,
          reason_codes: [], is_comparable: true,
        },
      ],
    });
    const { container } = renderBar(value);
    // F-3: the page name comes from the pool card; last_adjustment carries only the file name.
    // F-5: an unset original reads as 0, not the "could not read" dash.
    await screen.findByText('最近一次：11/27 09:00，credential-01 0 → 10、credential-02 10 → 20');
    expect(container.textContent).not.toContain('codex-a.json');
    expect(container.textContent).toContain('下次最早 11/27 10:30 之后');
    expect(screen.getByRole('button', { name: /记\s*录/ })).toBeTruthy();
    expect(screen.getByRole('button', { name: /暂\s*停/ })).toBeTruthy();
    expect(screen.getByRole('button', { name: '退出托管' })).toBeTruthy();
    expect(container.textContent).not.toContain('OMC 不再动任何一张卡');
  });

  it('leaves out the last-adjustment item before the first adjustment but keeps the next instant', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'running',
      reason_code: 'joined',
      last_adjustment: null,
      next_earliest_ms: NOW + 1_800_000,
    })] });
    const { container } = renderBar(pool());
    await screen.findByText(/下次最早/);
    expect(container.textContent).not.toContain('最近一次');
  });

  it('says why a running round is not adjusting, beside the next instant', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'running',
      reason_code: 'pool_interval',
      last_adjustment: null,
      next_earliest_ms: NOW + 1_800_000,
    })] });
    const { container } = renderBar(pool());
    await screen.findByText(/下次最早/);
    expect(container.textContent).toContain(' · 距上次调节不足 1 小时');
  });

  it('says standing by when there is no usable advice', async () => {
    managedMock.mockResolvedValue({ providers: [status({ state: 'idle', reason_code: 'awaiting_next_reading', last_adjustment: null, next_earliest_ms: null })] });
    const { container } = renderBar(pool());
    expect(await screen.findByText('托管中 · 待命')).toBeTruthy();
    expect(container.textContent).toContain('现在没有可用的建议');
    expect(screen.getByRole('button', { name: /暂\s*停/ })).toBeTruthy();
  });

  it('keeps resume unavailable and leave available while the master switch is off', () => {
    renderBar(pool({ managed_state: 'paused', managed_reason_code: 'master_switch_off' }), false);
    expect(screen.getByText('已暂停')).toBeTruthy();
    const resume = screen.getByRole('button', { name: '继续托管' }) as HTMLButtonElement;
    expect(resume.disabled).toBe(true);
    const leave = screen.getByRole('button', { name: '退出托管' }) as HTMLButtonElement;
    expect(leave.disabled).toBe(false);
    expect(screen.getByText('总开关已关')).toBeTruthy();
  });

  it('names a manual change with the card and the two numbers', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'paused',
      reason_code: 'manual_priority_change',
      reason_values: { card_name: 'codex-a.json', current_priority: 10, last_set_priority: 20 },
    })] });
    renderBar(pool({ managed_state: 'paused', managed_reason_code: 'manual_priority_change' }));
    expect(await screen.findByText('codex-a.json 现在是 10，不是 OMC 上次设的 20（有人改过，或 CPA 重启后回到了旧值）')).toBeTruthy();
  });

  it('offers no write action but leave while the master switch is off, and every one of them with it on', async () => {
    // T-2 / PRD AC-45: with the switch off every write is refused, and a revert is a write, so the
    // failed bar keeps the way out and nothing else. Retry stays visible and disabled rather than
    // vanishing, so the reader still sees that it exists and is unavailable right now.
    const failedPool = pool({
      managed_state: 'failed',
      managed_reason_code: 'write_failed',
      revert_available: true,
      revert_batch_id: 'batch-1',
    });
    const failedStatus = {
      state: 'failed' as const,
      reason_code: 'write_failed',
      reason_values: { card_name: 'codex-a.json', error_code: 'readback_mismatch' },
      last_adjustment: null,
      next_earliest_ms: null,
    };
    managedMock.mockResolvedValue({ providers: [status(failedStatus)] });
    const off = renderBar(failedPool, false);
    expect(await screen.findByText('codex-a.json 没写进去，读回来还是旧数字')).toBeTruthy();
    expect((screen.getByRole('button', { name: /重\s*试/ }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByRole('button', { name: '撤回上次调节' })).toBeNull();
    expect((screen.getByRole('button', { name: '退出托管' }) as HTMLButtonElement).disabled).toBe(false);
    off.unmount();

    managedMock.mockResolvedValue({ providers: [status(failedStatus)] });
    renderBar(failedPool, true);
    expect(await screen.findByText('codex-a.json 没写进去，读回来还是旧数字')).toBeTruthy();
    expect((screen.getByRole('button', { name: /重\s*试/ }) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByRole('button', { name: '撤回上次调节' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('says the switch was turned off once it is back on but the provider is still paused', () => {
    managedMock.mockResolvedValue({ providers: [status({ state: 'paused', reason_code: 'master_switch_off' })] });
    renderBar(pool({ managed_state: 'paused', managed_reason_code: 'master_switch_off' }), true);
    expect(screen.getByText('总开关关闭过')).toBeTruthy();
  });

  it('names a half-written batch found at startup', () => {
    managedMock.mockResolvedValue({ providers: [status({ state: 'paused', reason_code: 'restart_unverified' })] });
    renderBar(pool({ managed_state: 'paused', managed_reason_code: 'restart_unverified' }));
    expect(screen.getByText('上次写到一半，请到卡详情核对后再继续')).toBeTruthy();
  });

  it('reaches the daily limit with the card, the count and the configured cap', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'paused',
      reason_code: 'daily_limit',
      reason_values: { card_name: 'codex-b.json', daily_count: 3, daily_limit: 3 },
    })] });
    const { container } = renderBar(pool({ managed_state: 'paused', managed_reason_code: 'daily_limit' }));
    expect(await screen.findByText('codex-b.json 今天已被调节 3 次，到了上限 3，明天再调')).toBeTruthy();
    expect(container.textContent).not.toContain('下次最早');
  });

  it('names the cap this deployment configured, not the default', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'paused',
      reason_code: 'daily_limit',
      reason_values: { card_name: 'codex-b.json', daily_count: 5, daily_limit: 5 },
    })] });
    renderBar(pool({ managed_state: 'paused', managed_reason_code: 'daily_limit' }));
    expect(await screen.findByText('codex-b.json 今天已被调节 5 次，到了上限 5，明天再调')).toBeTruthy();
    expect(screen.queryByText(/到了上限 3/)).toBeNull();
  });

  it('keeps the older daily-limit sentence for a pause stored without the cap', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'paused',
      reason_code: 'daily_limit',
      reason_values: { card_name: 'codex-b.json', daily_count: 3 },
    })] });
    renderBar(pool({ managed_state: 'paused', managed_reason_code: 'daily_limit' }));
    expect(await screen.findByText('codex-b.json 今天已被调节 3 次，到了上限，明天再调')).toBeTruthy();
  });

  it('offers retry and leave after a definite failed write, naming the card', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'failed',
      reason_code: 'write_failed',
      reason_values: { card_name: 'codex-a.json', error_code: 'readback_mismatch' },
      last_adjustment: null,
      next_earliest_ms: null,
    })] });
    renderBar(pool({ managed_state: 'failed', managed_reason_code: 'write_failed' }));
    expect(screen.getByText('已暂停 · 出错')).toBeTruthy();
    expect(await screen.findByText('codex-a.json 没写进去，读回来还是旧数字')).toBeTruthy();
    expect(screen.getByRole('button', { name: /重\s*试/ })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '继续托管' })).toBeNull();
  });

  it('does not say a write failed when its outcome could not be read', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'failed',
      reason_code: 'write_failed',
      reason_values: { card_name: 'codex-a.json', error_code: 'unknown' },
    })] });
    const { container } = renderBar(pool({ managed_state: 'failed', managed_reason_code: 'write_failed' }));
    expect(await screen.findByText('codex-a.json 没读到现在的数字，请到卡详情核对；已自动再试 1 次')).toBeTruthy();
    expect(container.textContent).not.toContain('没写进去');
  });

  it('names a CPA refusal separately from a read-back mismatch', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'failed',
      reason_code: 'write_failed',
      reason_values: { card_name: 'codex-a.json', error_code: 'refused' },
    })] });
    const { container } = renderBar(pool({ managed_state: 'failed', managed_reason_code: 'write_failed' }));
    expect(await screen.findByText('codex-a.json 没写进去，CPA 没有接受')).toBeTruthy();
    expect(container.textContent).not.toContain('读回来还是旧数字');
    expect(container.textContent).not.toContain('已自动再试');
  });

  it('keeps the generic sentence for a code outside the closed set and never shows the backend text', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'failed',
      reason_code: 'write_failed',
      reason: 'the engine rejected the write before CPA saw it',
      reason_values: { card_name: 'codex-a.json', error_code: 'cpa_rejected' },
    })] });
    const { container } = renderBar(pool({ managed_state: 'failed' }));
    // F-14: the sentence for a value outside the closed set names no class at all.
    expect(await screen.findByText('托管出错，请到卡详情核对')).toBeTruthy();
    expect(container.textContent).not.toContain('没写进去');
    expect(container.textContent).not.toContain('the engine rejected the write before CPA saw it');
    expect(container.textContent).not.toContain('结果不确定');
  });

  it('speaks each failure class without a card name, and the uncertain one never says "not written"', async () => {
    const cases: Array<[string, string, string]> = [
      ['unknown', '没读到一张卡的现在数字，请到卡详情核对；已自动再试 1 次', '没写进去'],
      ['refused', '有卡没写进去，CPA 没有接受', '读回来还是旧数字'],
      ['readback_mismatch', '有卡没写进去，读回来还是旧数字', 'CPA 没有接受'],
    ];
    for (const [code, copy, forbidden] of cases) {
      managedMock.mockResolvedValue({ providers: [status({
        state: 'failed',
        reason_code: 'write_failed',
        reason_values: { error_code: code },
      })] });
      const { container, unmount } = renderBar(pool({ managed_state: 'failed' }));
      expect(await screen.findByText(copy)).toBeTruthy();
      expect(container.textContent).not.toContain(forbidden);
      expect(container.textContent).not.toContain('{');
      unmount();
    }
    // Only the uncertain sentence carries the retry note.
    managedMock.mockResolvedValue({ providers: [status({
      state: 'failed', reason_code: 'write_failed', reason_values: { error_code: 'refused' },
    })] });
    const refused = renderBar(pool({ managed_state: 'failed' }));
    expect(await screen.findByText('有卡没写进去，CPA 没有接受')).toBeTruthy();
    expect(refused.container.textContent).not.toContain('已自动再试');
  });

  it('states the internal_error sentence and never the backend English', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'failed',
      reason_code: 'write_failed',
      reason: 'The managed pass stopped unexpectedly',
      reason_values: { error_code: 'internal_error' },
    })] });
    const { container } = renderBar(pool({ managed_state: 'failed' }));
    expect(await screen.findByText('托管停了，没有继续写，请到卡详情核对')).toBeTruthy();
    expect(container.textContent).not.toContain('The managed pass stopped unexpectedly');
  });

  it('does not append the backend reason to a known reason code', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'paused',
      reason_code: 'operator_paused',
      reason: 'Paused by the operator',
    })] });
    const { container } = renderBar(pool({ managed_state: 'paused' }));
    expect(await screen.findByText('点了暂停')).toBeTruthy();
    expect(container.textContent).not.toContain('Paused by the operator');
  });

  it('says a connector outage changed no card, and a record failure likewise', async () => {
    managedMock.mockResolvedValue({ providers: [status({
      state: 'failed',
      reason_code: 'write_failed',
      reason_values: { error_code: 'gateway_unavailable' },
    })] });
    const { container, unmount } = renderBar(pool({ managed_state: 'failed', managed_reason_code: 'write_failed' }));
    expect(await screen.findByText('连不上 CPA，没有改动任何卡')).toBeTruthy();
    expect(container.textContent).not.toContain('codex-a.json');
    unmount();
    managedMock.mockResolvedValue({ providers: [status({
      state: 'failed',
      reason_code: 'write_failed',
      reason_values: { error_code: 'record_unavailable' },
    })] });
    const second = renderBar(pool({ managed_state: 'failed', managed_reason_code: 'write_failed' }));
    expect(await screen.findByText('记录写不进，没有改动任何卡')).toBeTruthy();
    expect(second.container.textContent).not.toContain('没写进去，读回来还是旧数字');
  });

  it('renders nothing for a pool that is not managed', () => {
    const { container } = renderBar(pool({ managed_state: 'not_managed' }));
    expect(container.textContent).toBe('');
    expect(managedMock).not.toHaveBeenCalled();
  });
});
