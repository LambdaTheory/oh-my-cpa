import { fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { VacuumBoard } from '../src/pages/subscriptionAdvice/VacuumBoard';
import { vacuumPreview } from '../src/pages/subscriptionAdvice/vacuumModel';
import type { AdviceVacuumClass, SubscriptionAdviceVacuumResponse } from '../src/types/subscriptionAdvice';

const DAY = 86_400_000;
const HOUR = 3_600_000;
const TODAY = Date.UTC(2026, 11, 2);

function primary(overrides: Partial<AdviceVacuumClass> = {}): AdviceVacuumClass {
  return {
    class: 'primary',
    card_count: 2,
    lanes: [
      {
        auth_index: 'Codex 卡',
        state: 'exhausted',
        segments: [
          { from_ms: TODAY - DAY, to_ms: TODAY + HOUR, kind: 'available', label: '' },
          { from_ms: TODAY + HOUR, to_ms: TODAY + DAY, kind: 'exhausted', label: '12-03 00:00' },
          { from_ms: TODAY + DAY, to_ms: TODAY + 6 * DAY, kind: 'available', label: '' },
        ],
      },
      {
        auth_index: 'Claude 卡',
        state: 'estimated',
        segments: [
          { from_ms: TODAY - DAY, to_ms: TODAY + 2 * HOUR, kind: 'available', label: '' },
          { from_ms: TODAY + 2 * HOUR, to_ms: TODAY + DAY, kind: 'exhausted_estimated', label: '12-03 00:00' },
          { from_ms: TODAY + DAY, to_ms: TODAY + 6 * DAY, kind: 'available', label: '' },
        ],
      },
    ],
    usable: [
      { at_ms: TODAY - DAY, count: 2 },
      { at_ms: TODAY + HOUR, count: 1 },
      { at_ms: TODAY + 2 * HOUR, count: 0 },
      { at_ms: TODAY + DAY, count: 2 },
    ],
    gaps: [{ from_ms: TODAY + 2 * HOUR, to_ms: TODAY + DAY, evidence: 'estimated' }],
    labor_covers: [],
    actions: ['stagger', 'lending'],
    ...overrides,
  };
}

function labour(overrides: Partial<AdviceVacuumClass> = {}): AdviceVacuumClass {
  return {
    class: 'labor',
    card_count: 1,
    lanes: [
      {
        auth_index: 'Ollama 卡',
        state: 'ok',
        segments: [{ from_ms: TODAY - DAY, to_ms: TODAY + 6 * DAY, kind: 'available', label: '' }],
      },
    ],
    usable: [{ at_ms: TODAY - DAY, count: 1 }],
    gaps: [],
    labor_covers: [],
    actions: [],
    ...overrides,
  };
}

function response(classes: AdviceVacuumClass[], overrides: Partial<SubscriptionAdviceVacuumResponse> = {}): SubscriptionAdviceVacuumResponse {
  return { generated_at_ms: TODAY + 9 * HOUR, window_days: 7, today_ms: TODAY, classes, ...overrides };
}

function renderBoard(
  data: SubscriptionAdviceVacuumResponse,
  opts: { range?: number; onRangeChange?: (range: 7 | 30) => void } = {},
) {
  const onRangeChange = opts.onRangeChange ?? vi.fn();
  const view = render(
    <MemoryRouter initialEntries={['/omc/subscription-advice']}>
      <I18nProvider>
        <VacuumBoard data={data} range={opts.range ?? 7} onRangeChange={onRangeChange} />
      </I18nProvider>
    </MemoryRouter>,
  );
  return { view, onRangeChange };
}

function classNode(className: 'primary' | 'labor'): HTMLElement {
  return document.querySelector(`[data-vacuum-class="${className}"]`) as HTMLElement;
}

beforeEach(() => {
  // The block queries the 760px breakpoint; a wide screen by default, no live changes.
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false, media: query, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  }));
  window.localStorage.setItem('omc-lang', 'en');
});

describe('quota vacuum block', () => {
  it('draws the block on the page title with both classes in planning-then-labour order', () => {
    renderBoard(response([labour(), primary()]));
    const board = screen.getByText('Quota vacuum');
    expect(board).toBeTruthy();
    const classes = document.querySelectorAll('[data-vacuum-class]');
    expect(Array.from(classes).map((node) => node.getAttribute('data-vacuum-class'))).toEqual(['primary', 'labor']);
  });

  it('states its default horizon through the control value, and reports a switch to 30 days', () => {
    const { onRangeChange } = renderBoard(response([primary()]), { range: 7 });
    const segmented = document.querySelector('.ant-segmented') as HTMLElement;
    expect(within(segmented).getByText('Next 7 days')).toBeTruthy();
    fireEvent.click(within(segmented).getByText('Next 30 days'));
    expect(onRangeChange).toHaveBeenCalledWith(30);
  });

  it('re-scales the shared timeline when the range changes, not just the control value', () => {
    // The preview always reports a seven-day window; switching to thirty has to stretch the axis,
    // so the last tick date and the tick count both move with the chosen range (AC-32).
    const { view } = renderBoard(response([primary()]), { range: 30 });
    const monthBoard = view.container.querySelector('[data-vacuum="board"]') as HTMLElement;
    const monthTicks = monthBoard.querySelectorAll('[data-vacuum-tick]').length;
    const monthLastTick = monthBoard.querySelectorAll('[data-vacuum-tick]')[monthTicks - 1].getAttribute('data-vacuum-tick');

    view.rerender(
      <MemoryRouter initialEntries={['/omc/subscription-advice']}>
        <I18nProvider>
          <VacuumBoard data={response([primary()])} range={7} onRangeChange={vi.fn()} />
        </I18nProvider>
      </MemoryRouter>,
    );
    const weekBoard = view.container.querySelector('[data-vacuum="board"]') as HTMLElement;
    const weekLastTick = weekBoard.querySelectorAll('[data-vacuum-tick]')[weekBoard.querySelectorAll('[data-vacuum-tick]').length - 1].getAttribute('data-vacuum-tick');

    expect(monthTicks).toBeGreaterThan(weekBoard.querySelectorAll('[data-vacuum-tick]').length);
    expect(monthLastTick).not.toBe(weekLastTick);
  });

  it('draws one row per card, its measured and estimated stretches apart, and one usable line', () => {
    renderBoard(response([primary()]));
    const block = classNode('primary');
    expect(within(block).getByText('Codex 卡')).toBeTruthy();
    expect(within(block).getByText('Claude 卡')).toBeTruthy();
    const measured = block.querySelector('[data-vacuum-evidence="measured"][data-vacuum-segment="exhausted"]');
    const estimated = block.querySelector('[data-vacuum-evidence="estimated"][data-vacuum-segment="exhausted_estimated"]');
    expect(measured).not.toBeNull();
    expect(estimated).not.toBeNull();
    // The words that keep the two apart, not just the hatch styles (AC-34).
    expect(within(block).getAllByText('Measured').length).toBeGreaterThan(0);
    expect(within(block).getAllByText('Estimated').length).toBeGreaterThan(0);
    expect(within(block).getByText('Still usable of 2')).toBeTruthy();
  });

  it('writes how many of N are still usable per stretch, and the count follows the step line', () => {
    // Two sample points with different counts: the line must show both 2 and 1 over the axis, not a
    // single frozen total (AC-56). The class has two cards, so each stretch reads "of 2".
    renderBoard(response([primary()]));
    const block = classNode('primary');
    const steps = Array.from(block.querySelectorAll<HTMLElement>('[data-vacuum-usable-step]'));
    expect(steps.map((node) => node.getAttribute('data-vacuum-usable-step'))).toEqual(['2', '1', '0', '2']);
    // Every stretch keeps its number: the wide stretches show a bare count, the slivers the
    // compact M/N, so no count is dropped (AC-40, AC-56).
    expect(steps[0].textContent).toBe('2');
    expect(steps[1].textContent).toBe('1/2');
    expect(steps[2].textContent).toBe('0');
    expect(steps[3].textContent).toBe('2');
    // The full sentence is kept on every stretch, compact or bare.
    expect(steps[1].getAttribute('title')).toBe('Still usable in 2: 1');
  });

  it('bands the class gap across every row and labels its dates', () => {
    renderBoard(response([primary()]));
    const gap = classNode('primary').querySelector('[data-vacuum-gap]') as HTMLElement;
    expect(gap).not.toBeNull();
    expect(gap.getAttribute('data-vacuum-gap')).toBe('estimated');
    // The gap overlays the whole body, not a single lane.
    expect(gap.closest('[aria-hidden="true"]')).not.toBeNull();
  });

  it('offers two departure controls for a gap class and none for a quiet one', () => {
    renderBoard(response([primary(), labour()]));
    // The stagger entry is a disabled placeholder until the catalogue lands; it must not navigate
    // back to this page (AC-39).
    const stagger = classNode('primary').querySelector('[data-vacuum-action="stagger"]') as HTMLElement;
    expect(stagger.tagName).toBe('BUTTON');
    expect(stagger.hasAttribute('disabled')).toBe(true);
    expect(stagger.textContent).toBe('Stagger reset days');
    expect(stagger.getAttribute('title')).toBe('Unavailable until the package catalogue is live');
    expect(classNode('primary').querySelector('[data-vacuum-action="stagger"] a')).toBeNull();
    expect(within(classNode('primary')).getByText('Go to quota lending')).toBeTruthy();
    expect(classNode('labor').querySelector('[data-vacuum-actions]')).toBeNull();
    // A quiet class folds down to a single usable row, no card rows.
    expect(classNode('labor').querySelector('[data-vacuum-quiet-note]')).not.toBeNull();
    expect(classNode('labor').querySelector('[data-vacuum-usable]')).not.toBeNull();
    expect(classNode('labor').querySelector('[data-vacuum-lane]')).toBeNull();
  });

  it('draws a labour cover as the accent side, naming it, never as a red gap', () => {
    const covering = primary({
      gaps: [],
      labor_covers: [{ from_ms: TODAY + 2 * HOUR, to_ms: TODAY + DAY, evidence: 'measured' }],
      actions: ['lending'],
    });
    renderBoard(response([covering]));
    const cover = classNode('primary').querySelector('[data-vacuum-cover]') as HTMLElement;
    expect(cover).not.toBeNull();
    expect(cover.getAttribute('data-vacuum-cover')).toBe('measured');
    expect(within(cover).getByText('Labour covers')).toBeTruthy();
    expect(classNode('primary').querySelector('[data-vacuum-gap]')).toBeNull();
  });

  it('writes only "readings stopped" and a refresh control when every card is stale', () => {
    const stale = primary({
      lanes: [
        { auth_index: 'Codex 卡', state: 'stale', segments: [] },
        { auth_index: 'Claude 卡', state: 'stale', segments: [] },
      ],
      usable: [],
      gaps: [],
      actions: [],
    });
    renderBoard(response([stale]));
    const block = classNode('primary');
    expect(block.querySelector('[data-vacuum-stale]')).not.toBeNull();
    expect(within(block).getByText('Refresh quota')).toBeTruthy();
    expect(block.querySelector('[data-vacuum-usable]')).toBeNull();
  });

  it('shows the empty sentence when there is no reading at all', () => {
    renderBoard(response([]));
    expect(screen.getByText('No usable quota reading yet')).toBeTruthy();
  });

  it('renders the typed preview with both classes and a real gap', () => {
    renderBoard(vacuumPreview());
    expect(classNode('primary')).not.toBeNull();
    expect(classNode('labor')).not.toBeNull();
    expect(classNode('primary').querySelector('[data-vacuum-gap]')).not.toBeNull();
  });
});
