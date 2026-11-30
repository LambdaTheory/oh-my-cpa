import { render } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { LendingAdviceEntryLink } from '../src/pages/quota/LendingAdviceEntryLink';
import type { LendingOverview, LendingPool } from '../src/types/quota';

const NOW = Date.parse('2026-11-27T10:00:00Z');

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

function lending(pools: LendingPool[]): LendingOverview {
  return { generated_at_ms: NOW, pools, unpooled_count: 0, unpooled: [] };
}

function renderEntry(value?: LendingOverview | null) {
  return render(
    <MemoryRouter>
      <I18nProvider><LendingAdviceEntryLink lending={value} /></I18nProvider>
    </MemoryRouter>,
  );
}

describe('the OAuth lending entry', () => {
  it('names the count when cards need changing', () => {
    const { container } = renderEntry(lending([pool({ needs_change_count: 2 })]));
    expect(container.textContent).toBe('额度拆借 · 2 张要改');
  });

  it('drops to the plain label when every card is already right', () => {
    const { container } = renderEntry(lending([pool({ state: 'advised', needs_change_count: 0 })]));
    expect(container.textContent).toBe('额度拆借');
    expect(container.textContent).not.toContain('都不用改');
  });

  it('drops to the plain label when no pool produced advice', () => {
    const { container } = renderEntry(lending([pool({ state: 'no_advice' })]));
    expect(container.textContent).toBe('额度拆借');
  });

  it('appends the running marker without growing into a block', () => {
    const { container } = renderEntry(lending([pool({ managed_state: 'running' })]));
    expect(container.textContent).toBe('额度拆借 · 托管中');
    const link = container.querySelector('[data-lending-entry]') as HTMLElement;
    expect(link.getAttribute('data-lending-entry-managed')).toBe('running');
  });

  it('turns the marker orange in words when any managed provider is halted', () => {
    const { container } = renderEntry(lending([
      pool({ managed_state: 'running' }),
      pool({ id: 'claude:max', provider: 'claude', managed_state: 'failed' }),
    ]));
    expect(container.textContent).toBe('额度拆借 · 托管已暂停');
    const marker = container.querySelector('[data-lending-managed-marker]') as HTMLElement;
    expect(marker.getAttribute('data-lending-managed-marker')).toBe('paused');
  });

  it('adds no marker when nothing is managed', () => {
    const { container } = renderEntry(lending([pool()]));
    expect(container.querySelector('[data-lending-managed-marker]')).toBeNull();
  });
});
