import React from 'react';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../src/api/client';
import { I18nProvider } from '../src/i18n';
import { LendingAdviceView } from '../src/pages/quota/LendingAdviceView';
import { mergeApplyIntoOverview } from '../src/pages/quota/apply/lendingWriteModel';
import type { LendingCard, LendingOverview, LendingPool } from '../src/types/quota';
import type { LendingWriteResponse } from '../src/api/lendingWrite';

const { applyMock, previewMock, revertMock } = vi.hoisted(() => ({
  applyMock: vi.fn(),
  previewMock: vi.fn(),
  revertMock: vi.fn(),
}));

vi.mock('../src/api/lendingWrite', () => ({
  useLendingApplyMutation: () => ({ mutateAsync: applyMock }),
  useLendingRevertMutation: () => ({ mutateAsync: revertMock }),
  getLendingRevertPreview: (...args: unknown[]) => previewMock(...args),
}));

const NOW = Date.parse('2026-11-23T12:00:00Z');
const DAY = 86_400_000;

function card(overrides: Partial<LendingCard> & Pick<LendingCard, 'auth_index' | 'name'>): LendingCard {
  return {
    // Different from the CPA file name on purpose: rendering the file name where the page shows
    // the friendly name is exactly the defect F-3 pins.
    display_name: overrides.display_name ?? `display ${overrides.name}`,
    role: 'suggested',
    reason_codes: [],
    is_comparable: true,
    remaining_percent: 50,
    reset_at_ms: NOW + 4 * DAY,
    reset_accuracy: 'exact',
    window_id: 'weekly',
    window_kind: 'weekly',
    observed_at_ms: NOW,
    fresh_until_ms: NOW + 7 * DAY,
    priority: 0,
    priority_known: true,
    priority_is_default: true,
    can_edit_priority: true,
    suggested_priority: 0,
    needs_change: false,
    ...overrides,
  };
}

function holdCard(overrides: Partial<LendingCard> & Pick<LendingCard, 'auth_index' | 'name'>): LendingCard {
  return card({
    role: 'hold', priority: undefined, priority_known: false, priority_is_default: false,
    suggested_priority: undefined, needs_change: undefined, tier: undefined, ...overrides,
  });
}

function pool(cards: LendingCard[], overrides: Partial<LendingPool> = {}): LendingPool {
  return {
    id: 'codex:pro', provider: 'codex', plan_type: 'pro', plan_label: 'Pro 200',
    window_kind: 'weekly', state: 'advised', is_reference: false, is_balanced: false,
    needs_change_count: cards.filter((entry) => entry.needs_change === true).length,
    hold_count: cards.filter((entry) => entry.role === 'hold').length,
    reason_codes: [], cards, outside_cards: [], ...overrides,
  };
}

const changeOnePool = (overrides: Partial<LendingPool> = {}) => pool([
  card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1, priority: 0, suggested_priority: 0, needs_change: false }),
  card({
    auth_index: 'secondary', name: 'synthetic-secondary', tier: 2,
    priority: 0, suggested_priority: -10, needs_change: true,
  }),
], overrides);

function overview(pools: LendingPool[], overrides: Partial<LendingOverview> = {}): LendingOverview {
  return { generated_at_ms: NOW, write_enabled: true, pools, unpooled_count: 0, unpooled: [], ...overrides };
}

const success = (overrides: Partial<LendingWriteResponse> = {}): LendingWriteResponse => ({
  batch_id: 'batch-1', pool_id: 'codex:pro', provider: 'codex', source: 'manual', result: 'success',
  counts: { requested: 1, applied: 1, failed: 0, skipped: 0, not_attempted: 0 },
  cards: [
    { auth_index: 'secondary', name: 'synthetic-secondary', status: 'applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
  ],
  revert: { available: true, batch_id: 'batch-1', expires_at_ms: NOW + 7 * DAY },
  ...overrides,
});

const renderView = (props: React.ComponentProps<typeof LendingAdviceView>) => render(
  <MemoryRouter><I18nProvider><LendingAdviceView {...props} /></I18nProvider></MemoryRouter>,
);

function expectNoPlaceholders() {
  expect(document.body.textContent ?? '').not.toContain('{');
}

beforeEach(() => {
  window.localStorage.setItem('omc-lang', 'en');
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false, media: query, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent: () => false,
  }));
  applyMock.mockReset();
  previewMock.mockReset();
  revertMock.mockReset();
});

describe('set from advice', () => {
  it('shows the confirmation sheet and writes nothing before the button', () => {
    applyMock.mockResolvedValue(success());
    const { container } = renderView({
      lending: overview([pool([
        ...changeOnePool().cards,
        holdCard({ auth_index: 'held', name: 'synthetic-held', primary_reason: 'window_exhausted', reason_codes: ['window_exhausted'] }),
      ])]),
      nowMS: NOW,
    });

    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    expect(screen.getByText('Set from advice · codex · Pro 200')).toBeTruthy();
    expect(screen.getByText('Write 1 credential; only the priority changes')).toBeTruthy();
    const row = document.querySelector('[data-lending-apply-row="secondary"]') as HTMLElement;
    expect(row.textContent).toContain('0');
    expect(row.textContent).toContain('-10');
    expect(screen.getByText('1 not written')).toBeTruthy();
    expect(screen.getByText(/The old values are saved before writing/)).toBeTruthy();
    expect(screen.getByText(/A higher number is used first/)).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Write' })).toBeTruthy();
    fireEvent.click(screen.getByText('1 not written'));
    expect(screen.getByText('display synthetic-held').closest('[data-lending-skipped-card]')).toBeTruthy();
    expect(screen.getByText('Exhausted')).toBeTruthy();
    expect(applyMock).not.toHaveBeenCalled();
    expectNoPlaceholders();
  });

  it('cannot be dismissed or sent twice while the batch is running', async () => {
    let resolveApply: (value: LendingWriteResponse) => void = () => {};
    applyMock.mockReturnValue(new Promise((resolve) => { resolveApply = resolve; }));
    const { container } = renderView({ lending: overview([changeOnePool()]), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText(/Writing 1 credential/)).toBeTruthy();
    expect(document.querySelector('.ant-modal-close')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Write' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(applyMock).toHaveBeenCalledTimes(1);
    expectNoPlaceholders();

    resolveApply(success());
    expect(await screen.findByText('Written')).toBeTruthy();
  });

  it('updates the page from the read-back numbers and shows the revert bar', async () => {
    applyMock.mockResolvedValue(success());
    const Harness = ({ initial }: { initial: LendingOverview }) => {
      const [lending, setLending] = React.useState(initial);
      return (
        <LendingAdviceView
          lending={lending}
          nowMS={NOW}
          onApplied={(response) => setLending((old) => mergeApplyIntoOverview(old, response) ?? old)}
        />
      );
    };
    const { container } = render(
      <MemoryRouter><I18nProvider><Harness initial={overview([changeOnePool()])} /></I18nProvider></MemoryRouter>,
    );
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Written')).toBeTruthy();
    expect(screen.getByText('In effect')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Undo this' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Done' }));

    await waitFor(() => expect(screen.queryByText('Written')).toBeNull());
    expect(container.querySelector('[data-lending-apply]')).toBeNull();
    expect(container.querySelector('[data-lending-sentence]')).toBeNull();
    expect(container.querySelector('[data-lending-revert-bar]')?.textContent).toContain('Just set 1 from advice · undo');
    expect(container.querySelector('[data-lending-card="secondary"]')?.textContent).toContain('-10');
    expect(container.querySelector('[data-lending-card="secondary"] [data-lending-go]')).toBeNull();
  });

  it('writes the plain bar, not "0 credentials", for a batch that applied none', async () => {
    // F-7: a revert handle can come back for a batch that wrote nothing. Counting it would print the
    // number the reader takes as the size of the write.
    applyMock.mockResolvedValue({
      ...success(),
      counts: { requested: 1, applied: 0, failed: 0, skipped: 1, not_attempted: 0 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'skipped_changed', old_priority: 25, target_priority: -10, new_priority: 25, error_code: '', message: '' },
      ],
    });
    const Harness = ({ initial }: { initial: LendingOverview }) => {
      const [lending, setLending] = React.useState(initial);
      return (
        <LendingAdviceView
          lending={lending}
          nowMS={NOW}
          onApplied={(response) => setLending((old) => mergeApplyIntoOverview(old, response) ?? old)}
        />
      );
    };
    const { container } = render(
      <MemoryRouter><I18nProvider><Harness initial={overview([changeOnePool()])} /></I18nProvider></MemoryRouter>,
    );
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));
    expect(await screen.findByText('Nothing written this time')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Review the list again' }));
    await waitFor(() => expect(screen.queryByText('Nothing written this time')).toBeNull());
    const bar = container.querySelector('[data-lending-revert-bar]') as HTMLElement | null;
    expect(bar?.textContent).toContain('Just set from advice · undo');
    expect(bar?.textContent).not.toContain('0');
  });

  it('shows the page name in a result row and reads an unset original as 0', async () => {
    applyMock.mockResolvedValue(success({
      counts: { requested: 1, applied: 1, failed: 0, skipped: 0, not_attempted: 0 },
      cards: [{
        auth_index: 'secondary',
        name: 'synthetic-secondary.json',
        display_name: 'Operator Two',
        status: 'applied',
        old_priority: null,
        target_priority: -10,
        new_priority: -10,
        error_code: '',
        message: '',
      }],
    }));
    const { container } = renderView({ lending: overview([changeOnePool()]), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Written')).toBeTruthy();
    const row = document.querySelector('[data-lending-result-card="secondary"]') as HTMLElement;
    expect(row.textContent).toContain('Operator Two');
    expect(row.textContent).not.toContain('synthetic-secondary.json');
    expect(row.textContent).toContain('0');
    expect(row.textContent).toContain('-10');
    expect(row.textContent).not.toContain('—');
  });

  it('reports a half-written batch, names the order and retries only the failed card', async () => {
    applyMock.mockResolvedValueOnce({
      ...success({ result: 'partial' }),
      counts: { requested: 2, applied: 1, failed: 1, skipped: 0, not_attempted: 0 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
        { auth_index: 'third', name: 'synthetic-third', status: 'refused', old_priority: 0, target_priority: -20, new_priority: null, error_code: '', message: '' },
      ],
    }).mockResolvedValueOnce({
      ...success({ batch_id: 'batch-2' }),
      cards: [
        { auth_index: 'third', name: 'synthetic-third', status: 'applied', old_priority: 0, target_priority: -20, new_priority: -20, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({
      lending: overview([pool([
        card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1 }),
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 2, suggested_priority: -10, needs_change: true }),
        card({ auth_index: 'third', name: 'synthetic-third', tier: 3, suggested_priority: -20, needs_change: true }),
      ])]),
      nowMS: NOW,
    });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Wrote 1; number 2 failed')).toBeTruthy();
    expect(screen.getByText(/The other credentials keep their old numbers/)).toBeTruthy();
    expect(screen.getByText('In effect')).toBeTruthy();
    expect(screen.getByText('Not written: CPA refused the change')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Leave it' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Undo what was written' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Retry the failed one' }));

    await waitFor(() => expect(applyMock).toHaveBeenCalledTimes(2));
    expect(applyMock.mock.calls[1][0]).toEqual({
      pool_id: 'codex:pro',
      cards: [{ auth_index: 'third', name: 'synthetic-third', current_priority: 0, target_priority: -20 }],
    });
    // Nothing follows the retried card, so the retry closes as a written batch with every row in
    // effect; "this one is in effect" would suggest cards were left behind (PRD v1.0.3, 6.3).
    expect(await screen.findByText('Written')).toBeTruthy();
    expect(document.querySelector('[data-lending-result-card="third"]')?.textContent).toContain('In effect');
    expect(screen.queryByText(/This one is in effect/)).toBeNull();
    expect(screen.queryByText(/remaining/)).toBeNull();
    expectNoPlaceholders();
  });

  it('numbers the failed card among the attempted ones, without counting a pre-write skip', async () => {
    applyMock.mockResolvedValueOnce({
      ...success({ result: 'partial' }),
      counts: { requested: 3, applied: 1, failed: 1, skipped: 1, not_attempted: 0 },
      cards: [
        { auth_index: 'primary', name: 'synthetic-primary', status: 'applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'skipped_changed', old_priority: 25, target_priority: -20, new_priority: 25, error_code: '', message: '' },
        { auth_index: 'third', name: 'synthetic-third', status: 'refused', old_priority: 0, target_priority: -30, new_priority: null, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({
      lending: overview([pool([
        card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1, suggested_priority: -10, needs_change: true }),
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 2, suggested_priority: -20, needs_change: true }),
        card({ auth_index: 'third', name: 'synthetic-third', tier: 3, suggested_priority: -30, needs_change: true }),
      ])]),
      nowMS: NOW,
    });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    // The skip keeps its own row but consumes no number: the refused card is the second one this
    // batch attempted, not the third row of the list (PRD v1.0.4, 6.3).
    expect(await screen.findByText('Wrote 1; number 2 failed')).toBeTruthy();
    expect(screen.getByText('Changed since the list; not written')).toBeTruthy();
    expect(screen.getByText('Not written: CPA refused the change')).toBeTruthy();
    expect(screen.queryByText(/number 3/)).toBeNull();
    expectNoPlaceholders();
  });

  it('reports an uncertain card without saying it was not written, and retries only that card', async () => {
    applyMock.mockResolvedValueOnce({
      ...success({ result: 'partial' }),
      counts: { requested: 3, applied: 1, failed: 2, skipped: 0, not_attempted: 1 },
      cards: [
        { auth_index: 'primary', name: 'synthetic-primary', status: 'applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'unknown', old_priority: 0, target_priority: -20, new_priority: null, error_code: '', message: '' },
        { auth_index: 'third', name: 'synthetic-third', status: 'not_attempted', old_priority: 0, target_priority: -30, new_priority: null, error_code: '', message: '' },
      ],
    }).mockResolvedValueOnce(success({ batch_id: 'batch-2' }));
    const { container } = renderView({
      lending: overview([pool([
        card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1, suggested_priority: -10, needs_change: true }),
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 2, suggested_priority: -20, needs_change: true }),
        card({ auth_index: 'third', name: 'synthetic-third', tier: 3, suggested_priority: -30, needs_change: true }),
      ])]),
      nowMS: NOW,
    });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Wrote 1; number 2 is uncertain')).toBeTruthy();
    const unknownRow = document.querySelector('[data-lending-result-card="secondary"]') as HTMLElement;
    expect(unknownRow.textContent)
      .toContain('Uncertain: could not read the current number; check the credential detail');
    expect(unknownRow.textContent).not.toContain('Not written');
    expect(document.querySelector('[data-lending-result-card="third"]')?.textContent)
      .toContain('An earlier credential is uncertain; the rest were not written');
    expect(document.querySelector('[data-lending-apply-order-note]')).toBeNull();
    expect(screen.queryByText(/Nothing was written/)).toBeNull();
    expectNoPlaceholders();

    fireEvent.click(screen.getByRole('button', { name: 'Retry this one' }));
    await waitFor(() => expect(applyMock).toHaveBeenCalledTimes(2));
    expect(applyMock.mock.calls[1][0]).toEqual({
      pool_id: 'codex:pro',
      cards: [{ auth_index: 'secondary', name: 'synthetic-secondary', current_priority: 0, target_priority: -20 }],
    });
    expect(await screen.findByText('This one is in effect; the remaining one was not written')).toBeTruthy();
  });

  it('titles a batch with only pre-write skips as written and offers the list again', async () => {
    applyMock.mockResolvedValue({
      ...success({ result: 'success' }),
      counts: { requested: 3, applied: 1, failed: 0, skipped: 2, not_attempted: 0 },
      cards: [
        { auth_index: 'primary', name: 'synthetic-primary', status: 'applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'skipped_changed', old_priority: 25, target_priority: -20, new_priority: 25, error_code: '', message: '' },
        { auth_index: 'third', name: 'synthetic-third', status: 'skipped_advice_changed', old_priority: 0, target_priority: -30, new_priority: 0, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({
      lending: overview([pool([
        card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1, suggested_priority: -10, needs_change: true }),
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 2, suggested_priority: -20, needs_change: true }),
        card({ auth_index: 'third', name: 'synthetic-third', tier: 3, suggested_priority: -30, needs_change: true }),
      ])]),
      nowMS: NOW,
    });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Written')).toBeTruthy();
    expect(screen.getByText('In effect')).toBeTruthy();
    expect(screen.getByText('Changed since the list; not written')).toBeTruthy();
    expect(screen.getByText('The advice changed; not written')).toBeTruthy();
    expect(screen.queryByText(/Wrote 1; number 2 failed/)).toBeNull();
    expect(document.querySelector('[data-lending-apply-order-note]')).toBeNull();
    expect(screen.getByRole('button', { name: 'Review the list again' })).toBeTruthy();
    expectNoPlaceholders();
  });

  it('titles a first-card uncertainty without the nothing-written sentence', async () => {
    applyMock.mockResolvedValue({
      ...success({ result: 'nothing_written', revert: null }),
      counts: { requested: 2, applied: 0, failed: 1, skipped: 0, not_attempted: 1 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'unknown', old_priority: 0, target_priority: -10, new_priority: null, error_code: '', message: '' },
        { auth_index: 'third', name: 'synthetic-third', status: 'not_attempted', old_priority: 0, target_priority: -20, new_priority: null, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({
      lending: overview([pool([
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 1, suggested_priority: -10, needs_change: true }),
        card({ auth_index: 'third', name: 'synthetic-third', tier: 2, suggested_priority: -20, needs_change: true }),
      ])]),
      nowMS: NOW,
    });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Number 1 is uncertain')).toBeTruthy();
    expect(screen.queryByText('Nothing was written; no credential changed')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Undo what was written' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Retry this one' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Leave it' })).toBeTruthy();
    expectNoPlaceholders();
  });

  it('offers all three next steps when an uncertain batch carries a revert', async () => {
    // R-3: nothing was confirmed written, but the server still returned a revert handle for the card
    // it may have written. Hiding "Undo what was written" there would leave the operator no way back.
    applyMock.mockResolvedValue({
      ...success({ result: 'nothing_written' }),
      counts: { requested: 1, applied: 0, failed: 1, skipped: 0, not_attempted: 0 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'unknown', old_priority: 0, target_priority: -10, new_priority: null, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({ lending: overview([changeOnePool()]), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Number 1 is uncertain')).toBeTruthy();
    const footer = within(document.querySelector('.ant-modal-footer') as HTMLElement);
    expect(footer.getByRole('button', { name: 'Undo what was written' })).toBeTruthy();
    expect(footer.getByRole('button', { name: 'Retry this one' })).toBeTruthy();
    expect(footer.getByRole('button', { name: 'Leave it' })).toBeTruthy();
    expectNoPlaceholders();
  });

  it('writes the uncertain row in Chinese without the "not written" wording', async () => {
    applyMock.mockResolvedValue({
      ...success({ result: 'nothing_written', revert: null }),
      counts: { requested: 2, applied: 0, failed: 1, skipped: 0, not_attempted: 1 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'unknown', old_priority: 0, target_priority: -10, new_priority: null, error_code: '', message: '' },
        { auth_index: 'third', name: 'synthetic-third', status: 'not_attempted', old_priority: 0, target_priority: -20, new_priority: null, error_code: '', message: '' },
      ],
    });
    window.localStorage.setItem('omc-lang', 'zh');
    const { container } = renderView({
      lending: overview([pool([
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 1, suggested_priority: -10, needs_change: true }),
        card({ auth_index: 'third', name: 'synthetic-third', tier: 2, suggested_priority: -20, needs_change: true }),
      ])]),
      nowMS: NOW,
    });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: '确认写入' }));

    expect(await screen.findByText('第 1 张结果不确定')).toBeTruthy();
    const text = document.body.textContent ?? '';
    expect(text).toContain('结果不确定');
    expect(text).toContain('没读到现在的数字，请到卡详情核对');
    expect(text).toContain('前面一张结果不确定，后面的不写');
    expect(text).not.toContain('没写进去');
    expect(text).not.toContain('{');
  });

  it('treats an already-applied retry as in effect and does not offer an undo', async () => {
    applyMock.mockResolvedValue({
      ...success({ revert: null }),
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'already_applied', old_priority: -10, target_priority: -10, new_priority: -10, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({ lending: overview([changeOnePool()]), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Written')).toBeTruthy();
    expect(screen.getByText('Already at this number; nothing was written this time')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Undo this' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Retry this one' })).toBeNull();
    expect(within(document.querySelector('.ant-modal-footer') as HTMLElement).getByRole('button', { name: 'Done' })).toBeTruthy();
    expectNoPlaceholders();
  });

  it('sends 0 rather than null when retrying a card whose priority was never set', async () => {
    // R-4: the write endpoint rejects a null pre-check value, and the page shows an unset priority
    // as 0 (AC-20), so the retry must carry that displayed number.
    applyMock.mockResolvedValueOnce({
      ...success({ result: 'partial' }),
      counts: { requested: 2, applied: 1, failed: 1, skipped: 0, not_attempted: 0 },
      cards: [
        { auth_index: 'primary', name: 'synthetic-primary', status: 'applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'refused', old_priority: null, target_priority: -20, new_priority: null, error_code: '', message: '' },
      ],
    }).mockResolvedValueOnce(success({ batch_id: 'batch-2' }));
    const { container } = renderView({
      lending: overview([pool([
        card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1, suggested_priority: -10, needs_change: true }),
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 2, priority: undefined, priority_known: true, suggested_priority: -20, needs_change: true }),
      ])]),
      nowMS: NOW,
    });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));
    expect(await screen.findByText(/number 2 failed/)).toBeTruthy();
    // The sheet's first request must not carry null either, even with a known-but-missing number.
    const firstBody = applyMock.mock.calls[0][0] as { cards: Array<{ current_priority: unknown }> };
    expect(firstBody.cards[1].current_priority).toBe(0);
    expect(JSON.stringify(firstBody)).not.toContain('null');

    fireEvent.click(screen.getByRole('button', { name: 'Retry the failed one' }));
    await waitFor(() => expect(applyMock).toHaveBeenCalledTimes(2));
    const retryBody = applyMock.mock.calls[1][0] as { cards: Array<{ current_priority: unknown }> };
    expect(retryBody.cards[0].current_priority).toBe(0);
    expect(JSON.stringify(retryBody)).not.toContain('null');
    expectNoPlaceholders();
  });

  it('adds the incomplete-record warning to a needs-review batch and keeps undo', async () => {
    applyMock.mockResolvedValue(success({ result: 'needs_review' }));
    const { container } = renderView({ lending: overview([changeOnePool()]), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Written')).toBeTruthy();
    expect(screen.getByText("This batch's record was not fully saved; check the credential detail for the current numbers")).toBeTruthy();
    expect(document.querySelector('[data-lending-apply-needs-review="true"]')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Leave it' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Undo what was written' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Retry the failed one' })).toBeNull();
    expectNoPlaceholders();
  });

  it('numbers the failed card in a needs-review batch as the card after the written ones', async () => {
    // T-4: `needs_review` says the batch's record was not fully saved; it does not say the batch is
    // complete. A card that also failed keeps its number, so the title counts it the same way a
    // plain half-written batch does and the reader is not told the record was the only problem.
    applyMock.mockResolvedValue({
      ...success({ result: 'needs_review' }),
      counts: { requested: 2, applied: 1, failed: 1, skipped: 0, not_attempted: 0 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'applied', old_priority: 0, target_priority: -10, new_priority: -10, error_code: '', message: '' },
        { auth_index: 'third', name: 'synthetic-third', status: 'refused', old_priority: 0, target_priority: -20, new_priority: null, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({
      lending: overview([pool([
        card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1 }),
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 2, suggested_priority: -10, needs_change: true }),
        card({ auth_index: 'third', name: 'synthetic-third', tier: 3, suggested_priority: -20, needs_change: true }),
      ])]),
      nowMS: NOW,
    });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Wrote 1; number 2 failed')).toBeTruthy();
    expect(screen.getByText("This batch's record was not fully saved; check the credential detail for the current numbers")).toBeTruthy();
    expect(document.querySelector('[data-lending-apply-needs-review="true"]')).toBeTruthy();
    expectNoPlaceholders();
  });

  it('reports a batch that wrote nothing and keeps the retry', async () => {
    applyMock.mockResolvedValue({
      ...success({ result: 'nothing_written', reason_code: 'gateway_unavailable', revert: null }),
      counts: { requested: 1, applied: 0, failed: 1, skipped: 0, not_attempted: 0 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'refused', old_priority: 0, target_priority: -10, new_priority: null, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({ lending: overview([changeOnePool()]), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Nothing was written; no credential changed')).toBeTruthy();
    expect(screen.getByText("CPA's credential list could not be read.")).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
    expect(within(document.querySelector('.ant-modal-footer') as HTMLElement).getByRole('button', { name: 'Close' })).toBeTruthy();
    expectNoPlaceholders();
  });

  it('reports a batch where the server skipped every card', async () => {
    applyMock.mockResolvedValue({
      ...success({ result: 'nothing_written', reason_code: 'none_eligible', revert: null }),
      counts: { requested: 1, applied: 0, failed: 0, skipped: 1, not_attempted: 0 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'skipped_not_eligible', old_priority: 0, target_priority: -10, new_priority: null, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({ lending: overview([changeOnePool()]), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
    fireEvent.click(screen.getByRole('button', { name: 'Write' }));

    expect(await screen.findByText('Nothing written this time')).toBeTruthy();
    expect(screen.getByText('No credential needs a change now.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Review the list again' })).toBeTruthy();
  });

  it('maps every refusal code to its own notice without a blank screen', async () => {
    const cases: Array<[unknown, string, boolean]> = [
      [new ApiError('busy', 503, { code: 'write_busy' }), 'OMC is busy; try again shortly.', true],
      [new ApiError('pool busy', 409, { code: 'lending_batch_busy' }), 'This pool is already writing; try again shortly.', true],
      [new ApiError('off', 409, { code: 'lending_disabled' }), 'The master switch is off', false],
      [new ApiError('managed', 409, { code: 'lending_managed_active' }), 'Pause managed hosting before undoing', false],
      [new ApiError('record', 500, { code: 'lending_record_failed' }), 'The record could not be saved.', true],
      [new ApiError('expired', 409, { code: 'revert_expired' }), 'The undo window has passed; the record remains', false],
      [new ApiError('gone', 404, { code: 'lending_batch_not_found' }), 'That batch no longer exists', false],
      [new ApiError('invalid', 400, { code: 'invalid_request' }), 'The request was invalid', false],
      // F-9: a transport failure or an unclassified status may have reached the server, so the notice
      // says the result is unknown rather than claiming nothing was written.
      [new Error('socket closed'), 'The result could not be confirmed; refresh and check the credential detail', true],
      [new ApiError('odd', 418, { code: 'unheard_of' }), 'The result could not be confirmed; refresh and check the credential detail', true],
    ];
    for (const [error, copy, canRetry] of cases) {
      applyMock.mockRejectedValueOnce(error);
      const { container, unmount } = renderView({ lending: overview([changeOnePool()]), nowMS: NOW });
      fireEvent.click(container.querySelector('[data-lending-apply="codex:pro"]') as HTMLElement);
      fireEvent.click(screen.getByRole('button', { name: 'Write' }));
      const notice = await screen.findByTestId('lending-apply-failure');
      expect(notice.textContent).toContain(copy);
      expect(Boolean(screen.queryByRole('button', { name: 'Retry' }))).toBe(canRetry);
      expect(within(document.querySelector('.ant-modal-footer') as HTMLElement).getByRole('button', { name: 'Close' })).toBeTruthy();
      expectNoPlaceholders();
      unmount();
    }
  });
});

describe('undo a batch', () => {
  const withRevert = () => overview([changeOnePool({
    cards: [
      card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1 }),
      card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 2, priority: -10, suggested_priority: -10, needs_change: false }),
    ],
    revert_batch_id: 'batch-1', revert_available: true, revert_expires_at_ms: NOW + 7 * DAY,
  })]);

  it('labels an automatic batch as the most recent adjustment', () => {
    const lending = overview([changeOnePool({
      cards: [
        card({ auth_index: 'primary', name: 'synthetic-primary', tier: 1 }),
        card({ auth_index: 'secondary', name: 'synthetic-secondary', tier: 2, priority: -10, suggested_priority: -10, needs_change: false }),
      ],
      revert_batch_id: 'batch-1', revert_available: true, revert_expires_at_ms: NOW + 7 * DAY,
      revert_source: 'auto',
    })]);
    const { container } = renderView({ lending, nowMS: NOW });
    const bar = container.querySelector('[data-lending-revert-bar="codex:pro"]') as HTMLElement;
    expect(bar.textContent).toContain('Most recent adjustment · undo');
    expect(bar.getAttribute('data-lending-revert-source')).toBe('auto');
  });

  it('previews every row, leaves a changed card alone and then restores the rest', async () => {
    previewMock.mockResolvedValue({
      batch_id: 'batch-1', pool_id: 'codex:pro', provider: 'codex', expires_at_ms: NOW + 7 * DAY,
      expired: false, restorable_count: 1,
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'restore', current_priority: -10, restore_priority: 0, message: '' },
        { auth_index: 'primary', name: 'synthetic-primary', status: 'skipped_changed', current_priority: 25, restore_priority: 0, message: 'changed after write' },
        { auth_index: 'third', name: 'synthetic-third', status: 'already_restored', current_priority: 0, restore_priority: 0, message: '' },
      ],
    });
    revertMock.mockResolvedValue(success({ batch_id: 'batch-2', revert_of_batch_id: 'batch-1', result: 'success' }));
    const { container } = renderView({ lending: withRevert(), nowMS: NOW });

    expect(container.querySelector('[data-lending-revert-bar="codex:pro"]')?.textContent)
      .toContain('Just set from advice · undo');
    fireEvent.click(container.querySelector('[data-lending-revert-bar="codex:pro"] button') as HTMLElement);

    expect(await screen.findByRole('button', { name: 'Undo' })).toBeTruthy();
    expect(document.querySelector('[data-lending-revert-row="secondary"]')?.textContent).toContain('-10');
    expect(document.querySelector('[data-lending-revert-row="primary"]')?.textContent).not.toContain('→');
    expect(screen.getByText('Changed to 25 after the write; left alone')).toBeTruthy();
    expect(screen.getByText('Already at the old number; left alone')).toBeTruthy();
    expectNoPlaceholders();

    fireEvent.click(screen.getByRole('button', { name: 'Undo' }));
    expect(await screen.findByText('Undone')).toBeTruthy();
    expect(screen.getByText('Restored')).toBeTruthy();
    expect(within(document.querySelector('.ant-modal-footer') as HTMLElement).getByRole('button', { name: 'Close' })).toBeTruthy();
  });

  it('takes a skipped revert row current number from old_priority, reading an unset one as 0', async () => {
    previewMock.mockResolvedValue({
      batch_id: 'batch-1', pool_id: 'codex:pro', provider: 'codex', expires_at_ms: NOW + 7 * DAY,
      expired: false, restorable_count: 3,
      cards: [
        {
          auth_index: 'secondary', name: 'synthetic-secondary.json', display_name: 'Operator Two',
          status: 'restore', current_priority: -10, restore_priority: 0, message: '',
        },
        {
          auth_index: 'primary', name: 'synthetic-primary.json', display_name: 'Operator One',
          status: 'restore', current_priority: 0, restore_priority: 0, message: '',
        },
        {
          auth_index: 'third', name: 'synthetic-third.json', display_name: 'Operator Three',
          status: 'restore', current_priority: null, restore_priority: null, message: '',
        },
      ],
    });
    revertMock.mockResolvedValue({
      ...success({ batch_id: 'batch-2', revert_of_batch_id: 'batch-1', result: 'success', revert: null }),
      counts: { requested: 2, applied: 0, failed: 0, skipped: 2, not_attempted: 0 },
      cards: [
        {
          auth_index: 'secondary', name: 'synthetic-secondary.json', display_name: 'Operator Two',
          status: 'skipped_changed', old_priority: 7, target_priority: 0, new_priority: null,
          error_code: '', message: '',
        },
        {
          auth_index: 'primary', name: 'synthetic-primary.json', display_name: 'Operator One',
          status: 'skipped_changed', old_priority: null, target_priority: 0, new_priority: null,
          error_code: '', message: '',
        },
      ],
    });
    const { container } = renderView({ lending: withRevert(), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-revert-bar="codex:pro"] button') as HTMLElement);
    await screen.findByRole('button', { name: 'Undo' });

    // F-3: the confirmation row uses the page name, not the CPA file name.
    const confirmRow = document.querySelector('[data-lending-revert-row="secondary"]') as HTMLElement;
    expect(confirmRow.textContent).toContain('Operator Two');
    expect(confirmRow.textContent).not.toContain('synthetic-secondary.json');
    // F-5: an unset "now" and restore value both read 0, never the "could not read" dash.
    const unsetRow = document.querySelector('[data-lending-revert-row="third"]') as HTMLElement;
    expect(unsetRow.textContent).toContain('0');
    expect(unsetRow.textContent).not.toContain('—');
    fireEvent.click(screen.getByRole('button', { name: 'Undo' }));

    // R-2: the now-number is old_priority; null is CPA's "not set", which reads as 0 (F-5).
    expect(await screen.findByText('Changed to 7 after the write; left alone')).toBeTruthy();
    expect(screen.getByText('Changed to 0 after the write; left alone')).toBeTruthy();
    const resultRow = document.querySelector('[data-lending-result-card="secondary"]') as HTMLElement;
    expect(resultRow.textContent).toContain('Operator Two');
    expect(resultRow.textContent).not.toContain('synthetic-secondary.json');
    expectNoPlaceholders();
  });

  it('shows an uncertain revert row in the same five classes', async () => {
    previewMock.mockResolvedValue({
      batch_id: 'batch-1', pool_id: 'codex:pro', provider: 'codex', expires_at_ms: NOW + 7 * DAY,
      expired: false, restorable_count: 2,
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'restore', current_priority: -10, restore_priority: 0, message: '' },
        { auth_index: 'primary', name: 'synthetic-primary', status: 'restore', current_priority: 0, restore_priority: 0, message: '' },
      ],
    });
    revertMock.mockResolvedValue({
      ...success({ batch_id: 'batch-2', revert_of_batch_id: 'batch-1', result: 'partial', revert: null }),
      counts: { requested: 2, applied: 1, failed: 1, skipped: 0, not_attempted: 1 },
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'applied', old_priority: -10, target_priority: 0, new_priority: 0, error_code: '', message: '' },
        { auth_index: 'primary', name: 'synthetic-primary', status: 'unknown', old_priority: 0, target_priority: 0, new_priority: null, error_code: '', message: '' },
      ],
    });
    const { container } = renderView({ lending: withRevert(), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-revert-bar="codex:pro"] button') as HTMLElement);
    fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));

    expect(await screen.findByText('Restored 1; number 2 is uncertain')).toBeTruthy();
    const unknownRow = document.querySelector('[data-lending-result-card="primary"]') as HTMLElement;
    expect(unknownRow.textContent)
      .toContain('Uncertain: could not read the current number; check the credential detail');
    expect(unknownRow.textContent).not.toContain('Not written');
    const footer = within(document.querySelector('.ant-modal-footer') as HTMLElement);
    expect(footer.getByRole('button', { name: 'Leave it' })).toBeTruthy();
    expect(footer.getByRole('button', { name: 'Retry this one' })).toBeTruthy();
    expect(footer.queryByRole('button', { name: 'Undo what was written' })).toBeNull();
    expectNoPlaceholders();
  });

  it('shows the record without an undo button once the window has passed', async () => {
    previewMock.mockResolvedValue({
      batch_id: 'batch-1', pool_id: 'codex:pro', provider: 'codex', expires_at_ms: NOW - DAY,
      expired: true, restorable_count: 0,
      cards: [
        { auth_index: 'secondary', name: 'synthetic-secondary', status: 'skipped_expired', current_priority: -10, restore_priority: 0, message: '' },
      ],
    });
    const { container } = renderView({ lending: withRevert(), nowMS: NOW });
    fireEvent.click(container.querySelector('[data-lending-revert-bar="codex:pro"] button') as HTMLElement);

    expect(await screen.findByText('The undo window has passed; the record remains')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
    expect(within(document.querySelector('.ant-modal-footer') as HTMLElement).getByRole('button', { name: 'Cancel' })).toBeTruthy();
  });

  it('shows no revert bar and no apply control when writing is off', () => {
    const { container } = renderView({ lending: { ...withRevert(), write_enabled: false }, nowMS: NOW });
    expect(container.querySelector('[data-lending-apply]')).toBeNull();
    expect(container.querySelector('[data-lending-revert-bar]')).toBeNull();
  });
});
