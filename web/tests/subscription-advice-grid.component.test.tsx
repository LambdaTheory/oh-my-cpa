import { render, screen, within } from '@testing-library/react';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { ClassGrid } from '../src/pages/subscriptionAdvice/ClassGrid';
import {
  coverageWindow,
  subscriptionAdvicePreview,
} from '../src/pages/subscriptionAdvice/gridModel';
import type {
  AdviceClassBlock,
  SubscriptionAdviceResponse,
} from '../src/types/subscriptionAdvice';
import { OAUTH_MANAGEMENT_PATH } from '../src/types/quotaLendingMount';

const DAY = 86_400_000;
const NOW = Date.parse('2026-12-02T09:00:00Z');

function renderGrid(advice: SubscriptionAdviceResponse, onFillPrice = vi.fn()) {
  const view = render(
    <MemoryRouter initialEntries={['/omc/subscription-advice']}>
      <I18nProvider>
        <ClassGrid advice={advice} refreshPath={OAUTH_MANAGEMENT_PATH} onFillPrice={onFillPrice} />
      </I18nProvider>
    </MemoryRouter>,
  );
  return { view, onFillPrice };
}

function classBlock(overrides: Partial<AdviceClassBlock> = {}): AdviceClassBlock {
  return {
    class: 'primary',
    providers: ['codex', 'claude'],
    card_count: 2,
    state: 'advice',
    closed: false,
    readiness: { slowest_cycles: 3, days_to_next: 0, stale: { all: false, count: 0, days: 0 } },
    coverage: [{ from_ms: NOW - DAY, to_ms: NOW + DAY, kind: 'covered', evidence: 'measured' }],
    topped: { measured: { n: 2, m: 1 }, estimated: { n: 2, m: 0 } },
    suggestion: {
      side: 'primary', card: 'Codex 卡', subscription: 'sub-team', quantity: 1,
      cost_usd: 100, gain_weighted: 300, gain_raw: 300, budget_exceeded: false,
    },
    downgrade: { reasons: [], needs_price: false, needs_refresh: false },
    evidence: {
      cycles: [], capacity: [], demand: { need_weighted: null, held_weighted: null, borrowed: null, gap: null, missing_models: false },
      economics: [], tps: [], underused: [], updated_at_ms: NOW, valid_until_ms: NOW + DAY,
    },
    ...overrides,
  };
}

function adviceResponse(classes: AdviceClassBlock[], overrides: Partial<SubscriptionAdviceResponse> = {}): SubscriptionAdviceResponse {
  return {
    generated_at_ms: NOW,
    coverage_days: 42,
    window_days: 7,
    classes,
    unclassified: null,
    not_in_advice: [],
    alerts: [],
    settings_summary: { budget_usd: null, next_period: 'same', alerts: { expiring: true, exhausted: true, stale: true } },
    ...overrides,
  };
}

beforeEach(() => {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false, media: query, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  }));
  window.localStorage.setItem('omc-lang', 'en');
});

describe('subscription advice class grid', () => {
  it('draws planning before labour, whatever order the response lists them', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({ class: 'labor', providers: ['commandcode'], state: 'direction', suggestion: { ...classBlock().suggestion!, side: 'labor' } }),
      classBlock({ class: 'primary' }),
    ]));
    const cells = view.container.querySelectorAll('[data-advice-class]');
    expect([...cells].map((cell) => cell.getAttribute('data-advice-class'))).toEqual(['primary', 'labor']);
  });

  it('marks a full suggestion with a solid frame and a direction with a dashed one', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({ class: 'primary', state: 'advice' }),
      classBlock({
        class: 'labor',
        state: 'direction',
        providers: ['commandcode'],
        downgrade: { reasons: ['price_missing'], needs_price: true, needs_refresh: false },
      }),
    ]));
    const primary = view.container.querySelector('[data-advice-class="primary"]');
    const labor = view.container.querySelector('[data-advice-class="labor"]');
    // Shape, not a label: the dashed frame marks a direction, the solid one a conclusion, and
    // the stylesheet's `.cell-dashed` rule is what draws it (jsdom cannot compute the module, so
    // the frame hook is the claim this layer can hold).
    expect(primary?.getAttribute('data-advice-frame')).toBe('solid');
    expect(labor?.getAttribute('data-advice-frame')).toBe('dashed');
    expect(primary?.getAttribute('data-advice-state')).toBe('advice');
    expect(labor?.getAttribute('data-advice-state')).toBe('direction');
    expect(within(labor as HTMLElement).getByRole('button', { name: 'Enter prices' })).toBeTruthy();
    // A full suggestion carries the card and the spend (AC-46).
    expect(primary?.textContent).toContain('Buy Codex 卡 ×1');
    expect(primary?.textContent).toContain('Spend $100');
  });

  it('writes no top-up for a closed class', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({ class: 'primary', state: 'enough', closed: true, suggestion: null }),
    ]));
    const primary = view.container.querySelector('[data-advice-class="primary"]');
    expect(primary?.getAttribute('data-advice-state')).toBe('enough');
    expect(primary?.querySelector('[data-advice-verdict]')).toBeNull();
    expect(primary?.textContent).not.toMatch(/Buy |Spend \$/);
  });

  it('a closed direction says enough and keeps its repair control, without a top-up', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({
        class: 'labor',
        providers: ['commandcode'],
        state: 'direction',
        closed: true,
        suggestion: null,
        downgrade: { reasons: ['price_missing'], needs_price: true, needs_refresh: false },
      }),
    ]));
    const labor = view.container.querySelector('[data-advice-class="labor"]') as HTMLElement;
    // The contract's fourth state combination (§2.2): closed but only a direction drawn, so the
    // cell states "enough" beside the control it still needs rather than falling blank (AC-52).
    expect(labor.querySelector('[data-advice-verdict="direction"]')).toBeTruthy();
    expect(labor.querySelector('[data-advice-enough]')?.textContent).toBe('Enough');
    expect(within(labor).getByRole('button', { name: 'Enter prices' })).toBeTruthy();
    expect(labor.querySelector('[data-advice-card]')).toBeNull();
    expect(labor.textContent).not.toMatch(/Buy |Spend \$|Top up/);
  });

  it('an unjudged class shows a progress bar and the days short, and no suggestion', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({
        class: 'primary',
        state: 'unknown',
        closed: null,
        suggestion: null,
        readiness: { slowest_cycles: 0, days_to_next: 3, stale: { all: false, count: 0, days: 0 } },
      }),
    ]));
    const primary = view.container.querySelector('[data-advice-class="primary"]');
    expect(primary?.querySelector('[data-advice-readiness="progress"]')).toBeTruthy();
    expect(primary?.textContent).toContain('3 days short');
    expect(primary?.querySelector('[data-advice-verdict]')).toBeNull();
    // An unjudged class writes no topped line (AC-56).
    expect(primary?.querySelector('[data-advice-topped]')).toBeNull();
  });

  it('counts the classes still without a conclusion once, above the cells', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({ class: 'primary', state: 'unknown', closed: null, suggestion: null }),
      classBlock({ class: 'labor', state: 'advice' }),
    ]));
    expect(view.container.querySelector('[data-advice-summary="1/2"]')?.textContent)
      .toContain('Not enough yet: 2 classes, 1 ready');
  });

  it('an all-stale class says so and offers the refresh control to the OAuth workspace', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({
        class: 'primary',
        state: 'unknown',
        suggestion: null,
        readiness: { slowest_cycles: 3, days_to_next: 0, stale: { all: true, count: 2, days: 5 } },
      }),
    ]));
    expect(screen.getByText('Readings stopped 5 days ago')).toBeTruthy();
    const refresh = within(view.container).getByRole('link', { name: 'Refresh quota' });
    expect(refresh.getAttribute('href')).toBe(OAUTH_MANAGEMENT_PATH);
  });

  it('places the topped line between the coverage bar and the card rows', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({
        class: 'primary',
        topped: { measured: { n: 2, m: 1 }, estimated: { n: 2, m: 1 } },
        evidence: {
          ...classBlock().evidence,
          economics: [
            { auth_index: 'Codex 卡', price_usd: 100, grant: 300, grant_unit: 'usd', grant_period: 'month', quality: 1, ratio: 3, effective: 3, selected: true },
          ],
        },
      }),
    ]));
    const primary = view.container.querySelector('[data-advice-class="primary"]') as HTMLElement;
    const children = [...primary.children].map((child) => child.getAttribute('data-advice-coverage')
      ? 'coverage'
      : child.hasAttribute('data-advice-topped') ? 'topped'
        : child.getAttribute('data-advice-cards') ? 'cards' : 'other');
    expect(children.indexOf('topped')).toBeGreaterThan(children.indexOf('coverage'));
    expect(children.indexOf('cards')).toBeGreaterThan(children.indexOf('topped'));
    expect(primary.querySelector('[data-advice-topped]')?.textContent).toContain('2 cards, 1 topped');
    expect(primary.querySelector('[data-advice-topped]')?.textContent).toContain('2 cards, 1 expected to run dry');
  });

  it('draws a labour-covered stretch without the gap hatch, and a plain gap with it', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({
        class: 'primary',
        coverage: [
          { from_ms: NOW, to_ms: NOW + DAY, kind: 'labor_covers', evidence: 'measured' },
          { from_ms: NOW + DAY, to_ms: NOW + 2 * DAY, kind: 'gap', evidence: 'estimated' },
        ],
      }),
    ]));
    const spans = view.container.querySelectorAll('[data-advice-span]');
    expect([...spans].map((span) => span.getAttribute('data-advice-span'))).toEqual(['labor_covers', 'gap']);
    const labor = view.container.querySelector('[data-advice-span="labor_covers"]') as HTMLElement;
    const gap = view.container.querySelector('[data-advice-span="gap"]') as HTMLElement;
    // The two kinds carry distinct marks; only the gap takes the hatch rule, and only the
    // labour stretch is named on the bar (AC-33 writes no label on a gap; AC-44 names cover).
    expect(labor.className).not.toBe(gap.className);
    expect(labor.getAttribute('aria-label')).toBe('Labour covers · Measured');
    expect(gap.getAttribute('aria-label')).toBe('Gap · Estimated');
    expect(gap.getAttribute('data-advice-evidence')).toBe('estimated');
    // And the sheet itself: the gap gets a hatch, the labour stretch does not (AC-44).
    const sheet = fs.readFileSync(
      path.join(path.dirname(fileURLToPath(import.meta.url)), '../src/pages/subscriptionAdvice/grid.module.css'),
      'utf8',
    );
    // Its own background rule, not the shared positioning block that lists all three kinds.
    const background = /\.span-labor-covers \{\s*background: ([^;]+);/.exec(sheet)?.[1] ?? '';
    expect(background).toContain('var(--accent)');
    expect(background).not.toContain('var(--danger)');
    expect(sheet).toMatch(/\.span-gap\[data-advice-evidence='estimated'\]\s*\{[^}]*repeating-linear-gradient/);
  });

  it('hatches a covered stretch that is estimated, so an estimate never reads as measured', () => {
    const { view } = renderGrid(adviceResponse([
      classBlock({
        class: 'primary',
        coverage: [
          { from_ms: NOW, to_ms: NOW + DAY, kind: 'covered', evidence: 'measured' },
          { from_ms: NOW + DAY, to_ms: NOW + 2 * DAY, kind: 'covered', evidence: 'estimated' },
        ],
      }),
    ]));
    const measured = view.container.querySelectorAll('[data-advice-span="covered"]')[0];
    const estimated = view.container.querySelectorAll('[data-advice-span="covered"]')[1];
    expect(measured.getAttribute('data-advice-evidence')).toBe('measured');
    expect(estimated.getAttribute('data-advice-evidence')).toBe('estimated');
    expect(measured.getAttribute('aria-label')).toBe('Covered · Measured');
    expect(estimated.getAttribute('aria-label')).toBe('Covered · Estimated');
    // The sheet draws the difference: only an estimated covered stretch takes the hatch (AC-34).
    const sheet = fs.readFileSync(
      path.join(path.dirname(fileURLToPath(import.meta.url)), '../src/pages/subscriptionAdvice/grid.module.css'),
      'utf8',
    );
    expect(sheet).toMatch(/\.span-covered\[data-advice-evidence='estimated'\]\s*\{[^}]*repeating-linear-gradient/);
  });

  it('paints this page\'s secondary note with a token that meets the 4.5:1 body contrast', () => {
    // L2: `.cell-meta` holds the 13px "Undetermined" note; `--muted` reads 3.52 on the dark
    // surface, below AC-25's 4.5:1, so this page uses `--fg-2` (6.63 / 7.43) instead.
    const sheet = fs.readFileSync(
      path.join(path.dirname(fileURLToPath(import.meta.url)), '../src/pages/subscriptionAdvice/grid.module.css'),
      'utf8',
    );
    const rule = /\.cell-meta\s*\{([^}]*)\}/.exec(sheet)?.[1] ?? '';
    expect(rule).toContain('var(--fg-2)');
    expect(rule).not.toContain('var(--muted)');
  });

  it('shows the budget banner only when a budget exists and the suggestion exceeds it', () => {
    const exceeded = classBlock({ suggestion: { ...classBlock().suggestion!, budget_exceeded: true } });
    const withBudget = renderGrid(adviceResponse([exceeded], {
      settings_summary: { budget_usd: 150, next_period: 'same', alerts: { expiring: true, exhausted: true, stale: true } },
    }));
    expect(withBudget.view.container.querySelector('[data-testid="subscription-advice-budget"]')).toBeTruthy();
    expect(withBudget.view.container.textContent).toContain('Buying as suggested would exceed the budget');
    withBudget.view.unmount();

    const noBudget = renderGrid(adviceResponse([exceeded]));
    expect(noBudget.view.container.querySelector('[data-testid="subscription-advice-budget"]')).toBeNull();
  });

  it('keeps unclassified credentials on one line outside both card counts', () => {
    const { view } = renderGrid(adviceResponse([classBlock()], {
      unclassified: { providers: ['some-plugin'], card_count: 1 },
    }));
    const line = view.container.querySelector('[data-advice-unclassified="1"]') as HTMLElement;
    expect(line.textContent).toContain('Unclassified');
    expect(line.textContent).toContain('1 cards');
    expect(line.textContent).toContain('Some-plugin');
    // And it is not inside a class cell.
    expect(view.container.querySelector('[data-advice-class] [data-advice-unclassified]')).toBeNull();
  });

  it('renders the typed preview with both classes and the shared window', () => {
    const preview = subscriptionAdvicePreview();
    const { view } = renderGrid(preview);
    const cells = view.container.querySelectorAll('[data-advice-class]');
    expect(cells.length).toBe(2);
    // Provider keys are painted as their brand names, not raw plugin keys.
    expect(view.container.querySelector('[data-advice-class="primary"]')?.textContent).toContain('Codex · Claude');
    expect(view.container.querySelector('[data-advice-class="labor"]')?.textContent).toContain('Command Code · OpenCode Go · Ollama');
    const window = coverageWindow(preview);
    expect(window.endMS - window.startMS).toBe(preview.window_days * DAY);
  });
});
