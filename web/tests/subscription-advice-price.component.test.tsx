import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../src/i18n';
import { PricePanel } from '../src/pages/subscriptionAdvice/PricePanel';
import {
  buildSavePayload,
  defaultSettings,
  type PricePanelCard,
  type PricePanelSource,
  type PriceSavePayload,
} from '../src/pages/subscriptionAdvice/pricePanelModel';

const HERE = path.dirname(fileURLToPath(import.meta.url));

function official(overrides: Partial<{ price_usd: number | null; grant: number | null; checked_on: string; source_url: string }> = {}) {
  return {
    price_usd: 100,
    grant: 300,
    grant_unit: 'usd',
    grant_period: 'month',
    source_url: 'https://example.test/pricing',
    checked_on: '2026-11-30',
    ...overrides,
  };
}

function card(overrides: Partial<PricePanelCard> = {}): PricePanelCard {
  return {
    auth_index: 'card-a',
    display_name: 'Card A',
    provider: 'codex',
    class: 'primary',
    subscription: 'Sub A',
    quality: 1,
    official: null,
    ...overrides,
  };
}

function source(cards: PricePanelCard[], overrides: Partial<PricePanelSource> = {}): PricePanelSource {
  return { cards, settings: defaultSettings(), ...overrides };
}

function renderPanel(panelSource: PricePanelSource, opts: { save?: (payload: PriceSavePayload) => Promise<void>; onSaved?: () => void } = {}) {
  const onClose = vi.fn();
  const save = opts.save ?? vi.fn(() => Promise.resolve());
  const onSaved = opts.onSaved ?? vi.fn();
  const view = render(
    <MemoryRouter initialEntries={['/omc/subscription-advice']}>
      <I18nProvider>
        <PricePanel open onClose={onClose} source={panelSource} save={save} onSaved={onSaved} />
      </I18nProvider>
    </MemoryRouter>,
  );
  return { view, onClose, save, onSaved };
}

beforeEach(() => {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false, media: query, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  }));
  // The status control opens an antd Select, whose popup measures with a ResizeObserver.
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  window.localStorage.setItem('omc-lang', 'en');
});

describe('subscription advice price panel', () => {
  it('opens from one drawer and lists labour before planning, one row per subscription', () => {
    renderPanel(source([
      card({ auth_index: 'p', class: 'primary', subscription: 'Sub P', display_name: 'Claude 卡' }),
      card({ auth_index: 'l1', class: 'labor', subscription: 'Team', display_name: 'CMC 卡' }),
      card({ auth_index: 'l2', class: 'labor', subscription: 'Team', display_name: 'OPC 卡' }),
    ]));
    // The drawer portals its content to the document body, so the panel is read from there.
    const sections = document.querySelectorAll('[data-price-section]');
    expect([...sections].map((section) => section.getAttribute('data-price-section'))).toEqual(['labor', 'primary']);
    // The two labour cards share "Team": one row, two card names inside it.
    const labour = document.querySelector('[data-price-section="labor"]') as HTMLElement;
    const groups = labour.querySelectorAll('[data-price-group]');
    expect(groups.length).toBe(1);
    expect(within(groups[0] as HTMLElement).getByText('CMC 卡')).toBeTruthy();
    expect(within(groups[0] as HTMLElement).getByText('OPC 卡')).toBeTruthy();
  });

  it('expresses the defaults through the controls, not through "if blank" copy', () => {
    renderPanel(source([card()]));
    // Quality factor shows 1 in its input; the alert switches are on; next-cycle is "same".
    const quality = screen.getByRole('spinbutton', { name: /Quality factor/ }) as HTMLInputElement;
    expect(Number(quality.value)).toBe(1);
    const nextPeriod = screen.getByRole('radio', { name: 'Same as now' }) as HTMLInputElement;
    expect(nextPeriod.checked).toBe(true);
    for (const name of ['Expiring soon', 'Topped repeatedly', 'Readings stopped']) {
      expect((screen.getByRole('switch', { name }) as HTMLElement).getAttribute('aria-checked')).toBe('true');
    }
    // The one head sentence is present; no field explains what happens if it is left blank.
    expect(screen.getByText('Everything can be left blank')).toBeTruthy();
    expect(screen.queryByText(/if blank|leave blank to/i)).toBeNull();
  });

  it('prefills an official default with its checked date and link, without counting it as entered', () => {
    renderPanel(source([card({ official: official({ price_usd: 20, grant: 60 }) })]));
    const spend = screen.getByRole('spinbutton', { name: 'Spend ($ · monthly)' }) as HTMLInputElement;
    expect(spend.value).toBe('20');
    expect(screen.getByText('Official · checked 2026-11-30')).toBeTruthy();
    const link = screen.getByRole('link', { name: /See the official page/ });
    expect(link.getAttribute('href')).toBe('https://example.test/pricing');
  });

  it('leaves a cell with no official default reading "To fill"', () => {
    renderPanel(source([card({ official: null })]));
    expect(screen.getByText('To fill')).toBeTruthy();
    expect(screen.queryByRole('link', { name: /See the official page/ })).toBeNull();
  });

  it('shows the classification read-only by provider and offers no model-group control', () => {
    renderPanel(source([
      card({ auth_index: 'p1', class: 'primary', provider: 'codex' }),
      card({ auth_index: 'p2', class: 'primary', provider: 'claude' }),
      card({ auth_index: 'l1', class: 'labor', provider: 'commandcode' }),
    ]));
    const classification = document.querySelector('[data-price-classification]') as HTMLElement;
    expect(within(classification).getByText('Codex · Claude')).toBeTruthy();
    expect(within(classification).getByText('Command Code')).toBeTruthy();
    // No writable classification: no select / combobox for a model group anywhere in the panel.
    expect(within(classification).queryByRole('combobox')).toBeNull();
    expect(screen.queryByText(/model group/i)).toBeNull();
  });

  it('writes one subscription once, even with two cards sharing it', async () => {
    const { save } = renderPanel(source([
      card({ auth_index: 'a', subscription: 'Team', display_name: 'A' }),
      card({ auth_index: 'b', subscription: 'Team', display_name: 'B' }),
    ]));
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    const payload = (save as unknown as ReturnType<typeof vi.fn>).mock.calls[0][0] as PriceSavePayload;
    expect(payload.prices.subscriptions.length).toBe(1);
    expect(payload.prices.subscriptions[0].cards.length).toBe(2);
    // Only the two cards' names, never a doubled price row.
    expect(document.querySelectorAll('[data-price-group]').length).toBe(1);
  });

  it('saves a blank panel: every item may be empty and the write is still accepted', async () => {
    const onSaved = vi.fn();
    const { save, onClose } = renderPanel(source([card()]), { onSaved });
    const saveButton = screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement;
    expect(saveButton.disabled).toBe(false);
    fireEvent.click(saveButton);
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    const payload = (save as unknown as ReturnType<typeof vi.fn>).mock.calls[0][0] as PriceSavePayload;
    expect(payload.prices.subscriptions[0].price_usd).toBeNull();
    expect(payload.settings.monthly_budget_usd).toBeNull();
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(onSaved).toHaveBeenCalled();
  });

  it('sets a subscription verified with a date, then back to unset without a date', async () => {
    const onClose = vi.fn();
    const save = vi.fn(() => Promise.resolve());
    render(
      <MemoryRouter initialEntries={['/omc/subscription-advice']}>
        <I18nProvider>
          {/* A no-op close keeps the panel mounted so the same controls drive both saves. */}
          <PricePanel open onClose={onClose} source={source([card({ subscription: 'Sub A' })])} save={save} />
        </I18nProvider>
      </MemoryRouter>,
    );
    const status = screen.getByRole('combobox', { name: 'Price status' });
    // Picking "Verified" reveals the verification date beside the status.
    fireEvent.mouseDown(status);
    fireEvent.click(await screen.findByText('Verified', { selector: '.ant-select-item-option-content' }));
    const date = screen.getByLabelText('Verification date') as HTMLInputElement;
    expect(date.value).toBe('');
    fireEvent.change(date, { target: { value: '2026-12-02' } });
    expect(date.value).toBe('2026-12-02');

    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    const verified = (save as unknown as ReturnType<typeof vi.fn>).mock.calls[0][0] as PriceSavePayload;
    expect(verified.prices.subscriptions[0].status).toBe('verified');
    expect(verified.prices.subscriptions[0].verified_on).toBe('2026-12-02');

    // Switching back to "To fill" drops the state and clears the date it carried.
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Price status' }));
    fireEvent.click(await screen.findByText('To fill', { selector: '.ant-select-item-option-content' }));
    expect(screen.queryByLabelText('Verification date')).toBeNull();
    // The first save flips the footer button into its loading state until the promise settles.
    const saveButton = () => document.querySelector('button[data-price-save="true"]') as HTMLButtonElement;
    await waitFor(() => expect(saveButton().disabled).toBe(false));
    fireEvent.click(saveButton());
    await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
    const unset = (save as unknown as ReturnType<typeof vi.fn>).mock.calls[1][0] as PriceSavePayload;
    expect(unset.prices.subscriptions[0].status).toBe('unset');
    expect(unset.prices.subscriptions[0].verified_on).toBeNull();
  });

  it('does not invent a grant unit for a card the catalog and operator both leave blank', () => {
    renderPanel(source([card({ official: null })]));
    // A card with no official default and nothing typed shows "To fill" and no "$ · month" guess.
    const group = document.querySelector('[data-price-group="sub:Sub A"]') as HTMLElement;
    expect(within(group).getByText('To fill')).toBeTruthy();
    // The grant figure carries no unit suffix; the static spend label still names "$ · monthly".
    const grantFigure = within(group).getByText('Granted amount (unit follows the subscription)').closest('label') as HTMLElement;
    expect(within(grantFigure).queryByText(/\$|month/i)).toBeNull();
  });

  it('refuses to save a negative budget', async () => {
    renderPanel(source([card()]));
    const budget = screen.getByRole('spinbutton', { name: 'Budget cap' }) as HTMLInputElement;
    fireEvent.change(budget, { target: { value: '-5' } });
    fireEvent.keyDown(budget, { key: 'Enter' });
    fireEvent.blur(budget);
    await waitFor(() => {
      expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(true);
    });
  });

  it('keeps a save payload consistent with the model builder', () => {
    const panelSource = source([card({ official: official() })]);
    const { save } = renderPanel(panelSource);
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    return waitFor(() => expect(save).toHaveBeenCalled()).then(() => {
      const payload = (save as unknown as ReturnType<typeof vi.fn>).mock.calls[0][0] as PriceSavePayload;
      // The official default is not turned into an operator override by simply opening the panel.
      const expected = buildSavePayload({
        cards: panelSource.cards,
        prices: { 'sub:Sub A': { price_usd: null, grant: null, grant_unit: '', grant_period: '', status: 'unset', verified_on: null } },
        settings: panelSource.settings,
      });
      expect(payload.prices.subscriptions[0].price_usd).toBe(expected.prices.subscriptions[0].price_usd);
      expect(payload.prices.subscriptions[0].status).toBe('unset');
    });
  });
});

describe('subscription advice price panel typography', () => {
  it('never asks for a size below the secondary step, and shrinks figures under 760px', () => {
    const sheet = fs.readFileSync(
      path.resolve(HERE, '../src/pages/subscriptionAdvice/pricePanel.module.css'),
      'utf8',
    );
    const sizes = [...sheet.matchAll(/font-size:\s*([^;]+);/g)].map((match) => match[1].trim());
    for (const size of sizes) {
      expect(size.startsWith('var(--text-') || size === 'inherit').toBe(true);
    }
    expect(sheet).not.toContain('--text-2xs');
    expect(sheet).not.toContain('--text-xs');
    expect(sheet).not.toContain('--text-sm');
    // The phone rule stacks the two figures so nothing overflows the drawer (AC-24).
    expect(sheet).toContain('max-width: 760px');
    expect(sheet).toContain('grid-template-columns: minmax(0, 1fr)');
  });
});
