import type { ReactNode } from 'react';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { LendingManagedJoinButton } from '../src/pages/quota/managed/LendingManagedJoinButton';
import { LendingManagedJoinDialog } from '../src/pages/quota/managed/LendingManagedJoinDialog';
import type { LendingApplyResponse, LendingManagedJoinResponse } from '../src/api/lendingManaged';
import type { LendingCard, LendingOverview, LendingPool } from '../src/types/quota';

const { applyMock } = vi.hoisted(() => ({ applyMock: vi.fn() }));

vi.mock('../src/api/lendingWrite', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../src/api/lendingWrite')>();
  return {
    ...actual,
    useLendingApplyMutation: () => ({ mutateAsync: applyMock, isPending: false }),
  };
});

vi.mock('../src/api/lendingManaged', () => ({
  joinLendingManaged: vi.fn(),
}));

import { joinLendingManaged } from '../src/api/lendingManaged';

const NOW = Date.parse('2026-11-27T10:00:00Z');
const joinMock = vi.mocked(joinLendingManaged);

function card(overrides: Partial<LendingCard> = {}): LendingCard {
  return {
    auth_index: 'a1',
    name: 'codex-a.json',
    display_name: 'A',
    role: 'suggested',
    priority: 0,
    priority_known: true,
    priority_is_default: true,
    is_comparable: true,
    can_edit_priority: true,
    suggested_priority: 10,
    needs_change: true,
    reason_codes: [],
    ...overrides,
  };
}

function pool(overrides: Partial<LendingPool> = {}): LendingPool {
  return {
    id: 'codex:pro',
    provider: 'codex',
    plan_type: 'pro',
    state: 'advised',
    is_reference: false,
    is_balanced: false,
    needs_change_count: 1,
    hold_count: 0,
    reason_codes: [],
    cards: [card()],
    outside_cards: [],
    managed_eligible: true,
    ...overrides,
  };
}

function lending(pools: LendingPool[], overrides: Partial<LendingOverview> = {}): LendingOverview {
  return {
    generated_at_ms: NOW,
    pools,
    unpooled_count: 0,
    unpooled: [],
    write_enabled: true,
    ...overrides,
  };
}

function apply(overrides: Partial<LendingApplyResponse> = {}): LendingApplyResponse {
  return {
    batch_id: 'batch-1',
    pool_id: 'codex:pro',
    provider: 'codex',
    source: 'manual',
    result: 'partial',
    counts: { requested: 2, applied: 1, failed: 0, skipped: 1, not_attempted: 0 },
    cards: [
      {
        auth_index: 'a1',
        name: 'codex-a.json',
        status: 'applied',
        old_priority: 0,
        target_priority: 10,
        new_priority: 10,
        error_code: '',
        message: '',
      },
      {
        auth_index: 'a2',
        name: 'codex-b.json',
        status: 'skipped_changed',
        old_priority: 20,
        target_priority: 10,
        new_priority: 20,
        error_code: '',
        message: '',
      },
    ],
    ...overrides,
  };
}

function wrap(children: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <I18nProvider><AntdApp>{children}</AntdApp></I18nProvider>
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
  joinMock.mockReset();
  applyMock.mockReset();
});

describe('the join-managed control', () => {
  it('is absent while the master switch is off', () => {
    const value = pool();
    wrap(<LendingManagedJoinButton pool={value} providerPools={[value]} lending={lending([value], { write_enabled: false })} />);
    expect(screen.queryByRole('button', { name: '加入托管' })).toBeNull();
  });

  it('is absent on a payload that does not carry the switch at all', () => {
    // T-4 / AC-39: the switch is optional on the wire because a gateway that predates the feature
    // sends nothing. "Not stated" is not "on", so the control is absent rather than enabled.
    const value = pool();
    const withoutSwitch = { ...lending([value]) };
    delete (withoutSwitch as { write_enabled?: boolean }).write_enabled;
    wrap(<LendingManagedJoinButton pool={value} providerPools={[value]} lending={withoutSwitch} />);
    expect(screen.queryByRole('button', { name: '加入托管' })).toBeNull();
  });

  it('is absent once the provider is managed', () => {
    const value = pool({ managed_state: 'running' });
    wrap(<LendingManagedJoinButton pool={value} providerPools={[value]} lending={lending([value])} />);
    expect(screen.queryByRole('button', { name: '加入托管' })).toBeNull();
  });

  it('is disabled with the reason when the backend says no long window', () => {
    const value = pool({ managed_eligible: false, managed_eligibility_reason: 'no_long_window' });
    wrap(<LendingManagedJoinButton pool={value} providerPools={[value]} lending={lending([value])} />);
    const button = screen.getByRole('button', { name: '加入托管' }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    expect(screen.getByText('所有卡都缺长额度窗口，刷新读数也不会变好')).toBeTruthy();
  });

  it('stays available when the backend says the provider is eligible', () => {
    const value = pool({
      managed_eligible: true,
      cards: [
        card(),
        card({ auth_index: 'a2', name: 'codex-b.json', display_name: 'B', role: 'hold', needs_change: false, suggested_priority: undefined, reason_codes: ['no_long_window'] }),
      ],
    });
    wrap(<LendingManagedJoinButton pool={value} providerPools={[value]} lending={lending([value])} />);
    expect((screen.getByRole('button', { name: '加入托管' }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.queryByText('所有卡都缺长额度窗口，刷新读数也不会变好')).toBeNull();
  });

  it('is absent when the backend says the provider has no pool', () => {
    const value = pool({ managed_eligible: false, managed_eligibility_reason: 'no_pool' });
    wrap(<LendingManagedJoinButton pool={value} providerPools={[value]} lending={lending([value])} />);
    expect(screen.queryByRole('button', { name: '加入托管' })).toBeNull();
  });

  it('opens the confirmation with the three columns and the configure-first rows', () => {
    const value = pool();
    wrap(<LendingManagedJoinButton pool={value} providerPools={[value]} lending={lending([value])} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    expect(screen.getByText('把 codex 的凭证交给 OMC 托管？')).toBeTruthy();
    expect(screen.getByText('包括 codex 下所有的池。')).toBeTruthy();
    expect(screen.getByText('OMC 会做')).toBeTruthy();
    expect(screen.getByText('OMC 不会做')).toBeTruthy();
    expect(screen.getByText('随时能做')).toBeTruthy();
    // F-11: undoing is refused while the loop runs, so the line must say "after pausing".
    expect(screen.getByText('暂停，或退出托管；暂停之后撤回最近一次调节；看它调过什么。')).toBeTruthy();
    expect(screen.getByText('加入时先配好现在要改的')).toBeTruthy();
    expect(screen.getByText('A 现在 0 → 设成 10')).toBeTruthy();
    expect(screen.getByRole('button', { name: /取\s*消/ })).toBeTruthy();
  });

  it('says only the order will be watched when there is nothing to configure', () => {
    const value = pool({
      cards: [card({ needs_change: false, suggested_priority: undefined, role: 'hold', reason_codes: ['fresh_reading'] })],
    });
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={() => {}} />);
    expect(screen.getByText('加入后只在先后变了才调')).toBeTruthy();
  });

  it('closes and reports success when the configure-first write completed', async () => {
    const onClose = vi.fn();
    const value = pool();
    joinMock.mockResolvedValue({ managed: { provider: 'codex', state: 'running' }, applies: [] } as unknown as LendingManagedJoinResponse);
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={onClose} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
  });

  it('sends one join request when the confirm button is double-clicked', async () => {
    // F-16: a second request would be refused as already-managed and could raise an error toast, so
    // the confirm control stops accepting clicks the moment the first one is in flight.
    let resolveJoin: (value: LendingManagedJoinResponse) => void = () => {};
    joinMock.mockReturnValue(new Promise((resolve) => { resolveJoin = resolve; }));
    const value = pool();
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={() => {}} />);
    const confirm = screen.getByRole('button', { name: '加入托管' });
    // Two presses in the same frame, before the first request's pending state reaches a render: this
    // is the window the guard covers, and the second join would be refused as already-managed.
    fireEvent.click(confirm);
    fireEvent.click(confirm);
    await waitFor(() => expect(joinMock).toHaveBeenCalled());
    expect(joinMock).toHaveBeenCalledTimes(1);
    resolveJoin({ managed: { provider: 'codex', state: 'running' }, applies: [] } as unknown as LendingManagedJoinResponse);
  });

  it('keeps managed mode off and states the per-card outcome when the write left skipped cards', async () => {
    const onClose = vi.fn();
    const value = pool();
    joinMock.mockResolvedValue({
      managed: { provider: 'codex', state: 'not_managed' },
      applies: [apply()],
    } as unknown as LendingManagedJoinResponse);
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={onClose} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    expect(await screen.findByText('托管没有开启，请重新看清单后再点加入托管')).toBeTruthy();
    // A pre-write skip is not a failure: the batch still reads as written (PRD v1.0.2, Q-6).
    expect(screen.getByText('写好了')).toBeTruthy();
    expect(screen.queryByText('写了 1 张，第 2 张没写进去')).toBeNull();
    expect(screen.getByText('刚刚有人改过，这次没写')).toBeTruthy();
    expect(screen.getByText('已生效')).toBeTruthy();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('shows one result block per attempted pool', async () => {
    const onClose = vi.fn();
    const first = pool();
    const second = pool({ id: 'codex:plus', plan_type: 'plus', plan_label: 'codex · Plus' });
    joinMock.mockResolvedValue({
      managed: { provider: 'codex', state: 'not_managed' },
      applies: [apply(), apply({ pool_id: 'codex:plus', result: 'nothing_written' })],
    } as unknown as LendingManagedJoinResponse);
    wrap(<LendingManagedJoinDialog open provider="codex" pools={[first, second]} onClose={onClose} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    expect(await screen.findByText('托管没有开启，请重新看清单后再点加入托管')).toBeTruthy();
    await waitFor(() => expect(document.querySelectorAll('[data-lending-managed-join-result-pool]').length).toBe(2));
    expect(screen.getByText('codex · Plus')).toBeTruthy();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('shows a fifth, uncertain class when the configure-first outcome could not be read', async () => {
    const value = pool();
    joinMock.mockResolvedValue({
      managed: { provider: 'codex', state: 'not_managed' },
      applies: [apply({
        result: 'nothing_written',
        counts: { requested: 1, applied: 0, failed: 0, skipped: 0, not_attempted: 1 },
        cards: [{
          auth_index: 'a1',
          name: 'codex-a.json',
          status: 'unknown',
          old_priority: 0,
          target_priority: 10,
          new_priority: null,
          error_code: 'unknown',
          message: '',
        }],
      })],
    } as unknown as LendingManagedJoinResponse);
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={() => {}} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    expect(await screen.findByText('第 1 张结果不确定')).toBeTruthy();
    expect(screen.getByText(/结果不确定\s*没读到现在的数字，请到卡详情核对/)).toBeTruthy();
    expect(screen.queryByText('没写成功，没有改动任何卡')).toBeNull();
  });
});

describe('the join result page', () => {
  // AC-38 says the result reads in the same five classes as AC-33, so it must also offer that
  // page's next steps. A retry is a plain apply (PRD 6.3): it must never turn managed mode on.
  it('offers the apply actions and retries through the apply interface', async () => {
    const onClose = vi.fn();
    const value = pool();
    joinMock.mockResolvedValue({
      managed: { provider: 'codex', state: 'not_managed' },
      applies: [apply({
        result: 'partial',
        counts: { requested: 2, applied: 1, failed: 1, skipped: 0, not_attempted: 0 },
        cards: [
          {
            auth_index: 'a1',
            name: 'codex-a.json',
            status: 'applied',
            old_priority: 0,
            target_priority: 10,
            new_priority: 10,
            error_code: '',
            message: '',
          },
          {
            auth_index: 'a2',
            name: 'codex-b.json',
            status: 'refused',
            old_priority: 20,
            target_priority: 10,
            new_priority: 20,
            error_code: 'refused',
            message: '',
          },
        ],
        revert: { available: true, batch_id: 'batch-1', expires_at_ms: NOW + 7 * 86_400_000 },
      })],
    } as unknown as LendingManagedJoinResponse);
    applyMock.mockResolvedValue(apply({
      batch_id: 'batch-2',
      result: 'success',
      counts: { requested: 1, applied: 1, failed: 0, skipped: 0, not_attempted: 0 },
      cards: [{
        auth_index: 'a2',
        name: 'codex-b.json',
        status: 'applied',
        old_priority: 20,
        target_priority: 10,
        new_priority: 10,
        error_code: '',
        message: '',
      }],
      revert: undefined,
    }));
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={onClose} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    expect(await screen.findByText('托管没有开启，请重新看清单后再点加入托管')).toBeTruthy();
    expect(screen.getByRole('button', { name: '先放着' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '撤回已写的' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '重新看清单' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '重试失败的那张' }));
    await waitFor(() => expect(applyMock).toHaveBeenCalledTimes(1));
    expect(applyMock.mock.calls[0][0]).toEqual({
      pool_id: 'codex:pro',
      cards: [{ auth_index: 'a2', name: 'codex-b.json', current_priority: 20, target_priority: 10 }],
    });
    // The retry must not join again: only the retried pool's block changes, and managed stays off.
    expect(joinMock).toHaveBeenCalledTimes(1);
    expect(await screen.findByText('写好了')).toBeTruthy();
    expect(screen.getByText('托管没有开启，请重新看清单后再点加入托管')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '重试失败的那张' })).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('sends 0 rather than null when retrying a card whose priority was never set', async () => {
    // R-4: a card with no priority shows 0 on the sheet, so the retry carries 0; the write endpoint
    // refuses a null pre-check value and nothing would be retried at all.
    const value = pool();
    joinMock.mockResolvedValue({
      managed: { provider: 'codex', state: 'not_managed' },
      applies: [apply({
        result: 'partial',
        counts: { requested: 1, applied: 0, failed: 1, skipped: 0, not_attempted: 0 },
        cards: [{
          auth_index: 'a1',
          name: 'codex-a.json',
          status: 'refused',
          old_priority: null,
          target_priority: 10,
          new_priority: null,
          error_code: 'refused',
          message: '',
        }],
        revert: null,
      })],
    } as unknown as LendingManagedJoinResponse);
    applyMock.mockResolvedValue(apply({
      batch_id: 'batch-2',
      result: 'success',
      counts: { requested: 1, applied: 1, failed: 0, skipped: 0, not_attempted: 0 },
      cards: [{
        auth_index: 'a1',
        name: 'codex-a.json',
        status: 'applied',
        old_priority: 0,
        target_priority: 10,
        new_priority: 10,
        error_code: '',
        message: '',
      }],
      revert: null,
    }));
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={() => {}} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    expect(await screen.findByText('托管没有开启，请重新看清单后再点加入托管')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '重试失败的那张' }));
    await waitFor(() => expect(applyMock).toHaveBeenCalledTimes(1));
    const body = applyMock.mock.calls[0][0] as { cards: Array<{ current_priority: unknown }> };
    expect(body.cards[0].current_priority).toBe(0);
    expect(JSON.stringify(body)).not.toContain('null');
    // The join body carries the displayed number too, never a null the handler would refuse.
    const joinBody = joinMock.mock.calls[0][1] as { cards: Array<{ current_priority: unknown }> };
    expect(JSON.stringify(joinBody)).not.toContain('null');
  });

  it('offers all three next steps when no card was confirmed and the response carries a revert', async () => {
    // R-3: a K=0 uncertain join still returns a revert handle when the server may have written the
    // card. Without the undo button the operator would have no way to put it back.
    const value = pool();
    joinMock.mockResolvedValue({
      managed: { provider: 'codex', state: 'not_managed' },
      applies: [apply({
        result: 'nothing_written',
        counts: { requested: 1, applied: 0, failed: 1, skipped: 0, not_attempted: 0 },
        cards: [{
          auth_index: 'a1',
          name: 'codex-a.json',
          status: 'unknown',
          old_priority: 0,
          target_priority: 10,
          new_priority: null,
          error_code: 'unknown',
          message: '',
        }],
        revert: { available: true, batch_id: 'batch-9', expires_at_ms: NOW + 7 * 86_400_000 },
      })],
    } as unknown as LendingManagedJoinResponse);
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={() => {}} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    expect(await screen.findByText('托管没有开启，请重新看清单后再点加入托管')).toBeTruthy();
    const footer = document.querySelector('.ant-modal-footer') as HTMLElement;
    expect(within(footer).getByRole('button', { name: '撤回已写的' })).toBeTruthy();
    expect(within(footer).getByRole('button', { name: '重试这张' })).toBeTruthy();
    expect(within(footer).getByRole('button', { name: '先放着' })).toBeTruthy();
  });
});

describe('the join request body', () => {
  // The real handler decodes with DisallowUnknownFields, so a body carrying any key the contract does
  // not name is a 400 and the join never starts (contract 5.3). These assertions pin the exact shape
  // the console sends, so a field the backend rejects cannot pass the suite again.
  it('carries only cards, each naming its pool and the numbers the sheet showed', async () => {
    joinMock.mockResolvedValue({ managed: { provider: 'codex', state: 'running' }, applies: [] } as unknown as LendingManagedJoinResponse);
    const value = pool();
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={() => {}} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    await waitFor(() => expect(joinMock).toHaveBeenCalledTimes(1));
    const [, body] = joinMock.mock.calls[0];
    expect(body).toEqual({
      cards: [
        { pool_id: 'codex:pro', auth_index: 'a1', name: 'codex-a.json', current_priority: 0, target_priority: 10 },
      ],
    });
    // A field the backend does not know is the whole failure mode this test guards: assert absence
    // explicitly so re-adding any request-level switch turns this red even if the type lets it compile.
    expect(Object.keys(body).sort()).toEqual(['cards']);
    expect(Object.keys(body.cards[0]).sort()).toEqual(
      ['auth_index', 'current_priority', 'name', 'pool_id', 'target_priority'],
    );
  });

  it('carries 0, not null, for a card whose known priority is missing from the payload', async () => {
    // R-4: `priority_known` true with no number is the only shape that could still produce a null
    // pre-check value; the handler refuses it, so the body must carry the displayed 0.
    joinMock.mockResolvedValue({ managed: { provider: 'codex', state: 'running' }, applies: [] } as unknown as LendingManagedJoinResponse);
    const value = pool({ cards: [card({ priority: undefined, priority_known: true })] });
    wrap(<LendingManagedJoinDialog open provider={value.provider} pools={[value]} onClose={() => {}} />);
    fireEvent.click(screen.getByRole('button', { name: '加入托管' }));
    await waitFor(() => expect(joinMock).toHaveBeenCalledTimes(1));
    const [, body] = joinMock.mock.calls[0];
    expect(body.cards[0].current_priority).toBe(0);
    expect(JSON.stringify(body)).not.toContain('null');
  });
});
