import { fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { EvidencePanel } from '../src/pages/subscriptionAdvice/EvidencePanel';
import { configureTimeZone } from '../src/utils/time';
import type {
  AdviceClassBlock,
  AdviceEconomicsRow,
  AdviceUnderusedRow,
} from '../src/types/subscriptionAdvice';
import { QUOTA_LENDING_PATH } from '../src/types/quotaLendingMount';

const NOW = Date.parse('2026-12-02T09:00:00Z');
const DAY = 86_400_000;

const CARD_A: AdviceEconomicsRow = {
  auth_index: 'card-a', price_usd: 100, grant: 300, grant_unit: 'usd', grant_period: 'month',
  quality: 1, ratio: 3, effective: 3, selected: true,
};
const cardB = (quality: number): AdviceEconomicsRow => ({
  auth_index: 'card-b', price_usd: 10, grant: 100, grant_unit: 'usd', grant_period: 'month',
  quality, ratio: 10, effective: 10 * quality, selected: false,
});

function block(overrides: Partial<AdviceClassBlock> = {}): AdviceClassBlock {
  return {
    class: 'primary',
    providers: ['codex', 'claude'],
    card_count: 2,
    state: 'advice',
    closed: false,
    readiness: { slowest_cycles: 3, days_to_next: 0, stale: { all: false, count: 0, days: 0 } },
    coverage: [],
    topped: { measured: { n: 2, m: 1 }, estimated: { n: 2, m: 0 } },
    suggestion: {
      side: 'primary', card: 'card-a', subscription: 'sub-team', quantity: 1,
      cost_usd: 100, gain_weighted: 300, gain_raw: 300, budget_exceeded: false,
    },
    downgrade: { reasons: [], needs_price: false, needs_refresh: false },
    evidence: {
      cycles: [{ period: 'weekly', ends_at_ms: NOW - DAY, used_percent: 88, topped: { n: 2, m: 1 } }],
      capacity: [{ auth_index: 'card-a', window: 'weekly', tokens: 1_200_000, error_percent: 5.3, reason: '' }],
      demand: { need_weighted: 210, held_weighted: 180, borrowed: 60, gap: 30, missing_models: false },
      economics: [CARD_A, cardB(1)],
      tps: [{ auth_index: 'card-a', model: 'gpt-5', tps: 42.5, samples: 120 }],
      underused: [],
      updated_at_ms: NOW - DAY,
      valid_until_ms: NOW + 3 * DAY,
    },
    ...overrides,
  };
}

function renderPanel(overrides: Partial<AdviceClassBlock> = {}, onFillPrice = vi.fn()) {
  const view = render(
    <MemoryRouter initialEntries={['/omc/subscription-advice']}>
      <I18nProvider>
        <EvidencePanel block={block(overrides)} onFillPrice={onFillPrice} lendingPath={QUOTA_LENDING_PATH} />
      </I18nProvider>
    </MemoryRouter>,
  );
  return { view, onFillPrice };
}

function open(view: { container: HTMLElement }) {
  const details = view.container.querySelector('details') as HTMLDetailsElement;
  details.open = true;
  return details;
}

beforeEach(() => {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false, media: query, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  }));
  window.localStorage.setItem('omc-lang', 'en');
  configureTimeZone('UTC');
});

describe('subscription advice evidence panel', () => {
  it('is collapsed by default and reads "See the evidence"', () => {
    const { view } = renderPanel();
    const details = view.container.querySelector('details') as HTMLDetailsElement;
    expect(details.open).toBe(false);
    expect(screen.getByText('See the evidence')).toBeTruthy();
  });

  it('opening reads cycles, capacity, demand, value and validity in order, then closing keeps the numbers', () => {
    const { view } = renderPanel();
    const before = view.container.textContent;
    const details = open(view);
    const sections = [...details.querySelectorAll('[data-advice-cycles], [data-advice-capacity-section], [data-advice-demand], [data-advice-economics], [data-advice-validity]')]
      .map((el) => el.getAttribute('data-advice-cycles') ? 'cycles'
        : el.hasAttribute('data-advice-capacity-section') ? 'capacity'
          : el.hasAttribute('data-advice-demand') ? 'demand'
            : el.hasAttribute('data-advice-economics') ? 'economics' : 'validity');
    expect(sections).toEqual(['cycles', 'capacity', 'demand', 'economics', 'validity']);
    // Toggling visibility never changes the underlying block, so the rendered text is identical.
    details.open = false;
    expect(view.container.textContent).toBe(before);
  });

  it('tags each demand figure measured/estimated/operator and keeps the shortfall estimated', () => {
    const { view } = renderPanel();
    open(view);
    expect(view.container.querySelector('[data-advice-demand-line="need"] [data-advice-evidence-kind="estimated"]')).toBeTruthy();
    expect(view.container.querySelector('[data-advice-demand-line="held"] [data-advice-evidence-kind="operator"]')).toBeTruthy();
    expect(view.container.querySelector('[data-advice-demand-line="borrowed"] [data-advice-evidence-kind="estimated"]')).toBeTruthy();
    expect(view.container.querySelector('[data-advice-demand-line="gap"] [data-advice-evidence-kind="estimated"]')).toBeTruthy();
    expect(view.container.textContent).toContain('Demand 210');
    expect(view.container.textContent).toContain('Held 180');
    expect(view.container.textContent).toContain('Short 30');
  });

  it('writes a cycle topped count measured, never as an estimate', () => {
    const { view } = renderPanel();
    open(view);
    const cycle = view.container.querySelector('[data-advice-cycle]') as HTMLElement;
    expect(cycle.textContent).toContain('2 cards, 1 topped');
    expect(cycle.querySelector('[data-advice-evidence-kind="measured"]')).toBeTruthy();
    expect(cycle.querySelector('[data-advice-evidence-kind="estimated"]')).toBeNull();
  });

  it('shows a whole-window estimate with its error, and "no estimate" with its reason', () => {
    const { view } = renderPanel({
      evidence: {
        ...block().evidence,
        capacity: [
          { auth_index: 'card-a', window: 'weekly', tokens: 1_200_000, error_percent: 5.3, reason: '' },
          { auth_index: 'card-b', window: 'rolling', tokens: null, error_percent: null, reason: 'history_unavailable' },
        ],
      },
    });
    open(view);
    const capacity = view.container.querySelector('[data-advice-capacity-section]') as HTMLElement;
    expect(capacity.textContent).toContain('1200000');
    expect(capacity.textContent).toContain('±5.3%');
    expect(capacity.textContent).toContain('No estimate');
    // The reason is a readable category, never the wire code (AC-7).
    expect(capacity.textContent).toContain('Observation history is unavailable, so no estimate');
    expect(capacity.textContent).not.toContain('history_unavailable');
    // The estimated line is tagged estimated; the unknown line is not tagged at all.
    expect(capacity.querySelector('[data-advice-evidence-kind="estimated"]')).toBeTruthy();
  });

  it('translates every capacity reason into a category and never leaks an internal code', () => {
    const reasons = [
      'scope_unknown', 'history_unavailable', 'usage_unavailable', 'boundary_unknown',
      'rolling_window', 'expired', 'stale', 'low_usage', 'no_traffic', 'reset_mid_cycle',
    ];
    const { view } = renderPanel({
      evidence: {
        ...block().evidence,
        capacity: reasons.map((reason, index) => ({
          auth_index: `card-${index}`, window: 'weekly', tokens: null, error_percent: null, reason,
        })),
      },
    });
    open(view);
    const capacity = view.container.querySelector('[data-advice-capacity-section]') as HTMLElement;
    // No `_`-separated English code is printed in place of a category.
    expect(capacity.textContent).not.toMatch(/[a-z]+_[a-z]+/);
    for (const reason of reasons) expect(capacity.textContent).not.toContain(reason);
    // The rolling window keeps its own "no fixed period" wording (AC-58).
    expect(capacity.textContent).toContain('Rolling window has no fixed period');

    // An unknown code falls back to the plain "no estimate" rather than surfacing the code.
    const unknown = renderPanel({
      evidence: {
        ...block().evidence,
        capacity: [{ auth_index: 'card-z', window: 'weekly', tokens: null, error_percent: null, reason: 'something_new' }],
      },
    });
    open(unknown.view);
    const unknownCapacity = unknown.view.container.querySelector('[data-advice-capacity-section]') as HTMLElement;
    expect(unknownCapacity.textContent).toContain('No estimate');
    expect(unknownCapacity.textContent).not.toContain('something_new');
  });

  it('marks the capacity and demand figures as converted from usage (AC-7)', () => {
    const { view } = renderPanel();
    open(view);
    const capacity = view.container.querySelector('[data-advice-capacity-section]') as HTMLElement;
    const demand = view.container.querySelector('[data-advice-demand]') as HTMLElement;
    expect(capacity.querySelector('[data-advice-capacity-by-usage]')?.textContent).toBe('Converted from usage');
    expect(demand.querySelector('[data-advice-demand-by-usage]')?.textContent).toBe('Converted from usage');
  });

  it('orders the value table by effective ratio and marks the selected card', () => {
    const { view } = renderPanel({ evidence: { ...block().evidence, economics: [CARD_A, cardB(2)] } });
    open(view);
    const rows = [...view.container.querySelectorAll('[data-advice-economics-row]')];
    expect(rows.map((row) => row.getAttribute('data-advice-economics-row'))).toEqual(['card-b', 'card-a']);
    expect(rows[0].getAttribute('data-selected')).toBe('false');
    expect(rows[1].getAttribute('data-selected')).toBe('true');
  });

  it('shows the raw balance and the quality-weighted value as separate lines', () => {
    const weak: AdviceEconomicsRow = {
      auth_index: 'card-q', price_usd: 100, grant: 100, grant_unit: 'usd', grant_period: 'month',
      quality: 0.3, ratio: 1, effective: 0.3, selected: false,
    };
    const { view } = renderPanel({ evidence: { ...block().evidence, economics: [weak] } });
    open(view);
    const row = view.container.querySelector('[data-advice-economics-row="card-q"]') as HTMLElement;
    expect(row.querySelector('[data-advice-economics-raw="card-q"]')?.textContent).toContain('Raw balance $100');
    // The weighted value carries the same unit and period as the raw balance it sits beside (AC-61).
    expect(row.querySelector('[data-advice-economics-weighted="card-q"]')?.textContent).toContain('Weighted $30 · month');
    // At factor 1 the weighted line is omitted rather than repeating the raw figure.
    const plain = renderPanel({ evidence: { ...block().evidence, economics: [CARD_A] } });
    open(plain.view);
    expect(plain.view.container.querySelector('[data-advice-economics-weighted="card-a"]')).toBeNull();
  });

  it('at quality 0.3 the stronger-quality card wins the tie and is not reordered by name', () => {
    const { view } = renderPanel({ evidence: { ...block().evidence, economics: [cardB(0.3), CARD_A] } });
    open(view);
    const rows = [...view.container.querySelectorAll('[data-advice-economics-row]')];
    // Effective ties at 3; the higher quality (A) breaks the tie and leads.
    expect(rows.map((row) => row.getAttribute('data-advice-economics-row'))).toEqual(['card-a', 'card-b']);
  });

  it('a blank row keeps its blanks and offers the fill control, without a fabricated zero', () => {
    const blank: AdviceEconomicsRow = {
      auth_index: 'card-x', price_usd: null, grant: null, grant_unit: 'usd', grant_period: 'month',
      quality: 1, ratio: null, effective: null, selected: false,
    };
    const { view, onFillPrice } = renderPanel({ evidence: { ...block().evidence, economics: [CARD_A, blank] } });
    open(view);
    const row = view.container.querySelector('[data-advice-economics-row="card-x"]') as HTMLElement;
    expect(row.textContent).not.toContain('0');
    const fill = row.querySelector('[data-advice-economics-fill="card-x"]') as HTMLElement;
    expect(fill).toBeTruthy();
    fireEvent.click(fill);
    expect(onFillPrice).toHaveBeenCalledTimes(1);
    // The complete row leads; the blank row trails.
    const rows = [...view.container.querySelectorAll('[data-advice-economics-row]')];
    expect(rows[0].getAttribute('data-advice-economics-row')).toBe('card-a');
  });

  it('shows TPS beside the card as reference only, leaving a card with no sample blank', () => {
    const { view } = renderPanel({ evidence: { ...block().evidence, economics: [CARD_A], tps: [{ auth_index: 'card-a', model: 'gpt-5', tps: 42.5, samples: 120 }] } });
    open(view);
    const row = view.container.querySelector('[data-advice-economics-row="card-a"]') as HTMLElement;
    expect(within(row).getByText(/42\.50 TPS/)).toBeTruthy();
    expect(within(row).getByText('Reference only')).toBeTruthy();

    const empty = renderPanel({ evidence: { ...block().evidence, economics: [CARD_A], tps: [] } });
    open(empty.view);
    expect(empty.view.container.querySelector('[data-advice-tps]')).toBeNull();
  });

  it('writes "reference only" once per card even when the card spans several models', () => {
    const { view } = renderPanel({
      evidence: {
        ...block().evidence,
        economics: [CARD_A],
        tps: [
          { auth_index: 'card-a', model: 'gpt-5', tps: 42.5, samples: 120 },
          { auth_index: 'card-a', model: 'gpt-5-mini', tps: 80, samples: 30 },
        ],
      },
    });
    open(view);
    const row = view.container.querySelector('[data-advice-economics-row="card-a"]') as HTMLElement;
    expect(row.querySelectorAll('[data-advice-tps]').length).toBe(2);
    expect(within(row).getAllByText('Reference only').length).toBe(1);
  });

  it('writes "different units; not directly comparable" and leaves order alone on a unit mismatch', () => {
    const credit: AdviceEconomicsRow = { ...cardB(1), auth_index: 'card-c', grant_unit: 'credit' };
    const { view } = renderPanel({ evidence: { ...block().evidence, economics: [CARD_A, credit] } });
    open(view);
    expect(screen.getByText('Different units; not directly comparable')).toBeTruthy();
    const rows = [...view.container.querySelectorAll('[data-advice-economics-row]')];
    expect(rows.map((row) => row.getAttribute('data-advice-economics-row'))).toEqual(['card-a', 'card-c']);
  });

  it('renders one low-use row per card with its percentages, a reason label and a data point', () => {
    const underused: AdviceUnderusedRow[] = [
      { auth_index: 'card-e', uses: [6, 4], reason: 'not_called', detail: '0 calls in OMC', lending_link: false },
      { auth_index: 'card-t', uses: [12, 8], reason: 'not_turned', detail: 'priority below the rest', lending_link: true },
    ];
    const { view } = renderPanel({ evidence: { ...block().evidence, underused } });
    open(view);
    const rows = [...view.container.querySelectorAll('[data-advice-underused-card]')];
    expect(rows.map((row) => row.getAttribute('data-advice-underused-card'))).toEqual(['card-e', 'card-t']);
    const notCalled = rows[0] as HTMLElement;
    expect(notCalled.textContent).toContain('Used 6%, 4% over the last 2 cycles');
    expect(within(notCalled).getByText('Not called')).toBeTruthy();
    expect(notCalled.textContent).toContain('0 calls in OMC');
    expect(notCalled.querySelector('[data-advice-underused-lending]')).toBeNull();
    // "Not turned" is the one reason that leaves for quota lending.
    const notTurned = rows[1] as HTMLElement;
    const link = notTurned.querySelector('[data-advice-underused-lending]') as HTMLElement;
    expect(link).toBeTruthy();
    expect(link.getAttribute('href')).toBe(QUOTA_LENDING_PATH);
    // No row recommends stopping a card.
    expect(view.container.textContent).not.toMatch(/can stop|can be stopped|reduce the subscription/i);
  });

  it('covers all seven low-use reasons', () => {
    const reasons = ['disabled', 'exhausted', 'cooling', 'failed', 'not_turned', 'not_called', 'undetermined'] as const;
    const underused: AdviceUnderusedRow[] = reasons.map((reason) => ({
      auth_index: `card-${reason}`, uses: [5, 3], reason, detail: 'data', lending_link: false,
    }));
    const { view } = renderPanel({ evidence: { ...block().evidence, underused } });
    open(view);
    const labels = [...view.container.querySelectorAll('[data-advice-underused-label]')]
      .map((el) => el.getAttribute('data-advice-underused-label'));
    expect(labels).toEqual(reasons);
    // "Undetermined" is one of the printed words (AC-57).
    expect(view.container.textContent).toContain('Undetermined');
  });

  it('writes the update and validity line from the block', () => {
    const { view } = renderPanel();
    open(view);
    const validity = view.container.querySelector('[data-advice-validity]') as HTMLElement;
    expect(validity.textContent).toContain('Updated');
    expect(validity.textContent).toContain('valid until');
  });

  it('leaves demand "undetermined" when the model list could not be read', () => {
    const { view } = renderPanel({
      evidence: { ...block().evidence, demand: { need_weighted: null, held_weighted: null, borrowed: null, gap: null, missing_models: true } },
    });
    open(view);
    expect(view.container.querySelector('[data-advice-demand-undetermined]')).toBeTruthy();
  });
});
