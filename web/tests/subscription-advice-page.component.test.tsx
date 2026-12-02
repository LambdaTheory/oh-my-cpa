import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { buildNavGroups } from '../src/components/common/navigation';
import { I18nProvider } from '../src/i18n';
import {
  SubscriptionAdvicePage,
  type SubscriptionAdviceReading,
  type SubscriptionAdviceReader,
} from '../src/pages/subscriptionAdvice/SubscriptionAdvicePage';
import { configureTimeZone } from '../src/utils/time';
import { navEntryLabel, resolveNavLocation, retainVisibleGroups } from '../src/types/sidebarNav';
import { OAUTH_MANAGEMENT_PATH } from '../src/types/quotaLendingMount';
import {
  SUBSCRIPTION_ADVICE_BACK_LABEL_KEY,
  SUBSCRIPTION_ADVICE_NAV_LABEL_KEY,
  SUBSCRIPTION_ADVICE_PATH,
} from '../src/types/subscriptionAdviceMount';

const NOW = Date.parse('2026-11-23T09:30:00Z');
const HERE = path.dirname(fileURLToPath(import.meta.url));

function renderPage(reader: SubscriptionAdviceReader) {
  return render(
    <MemoryRouter initialEntries={['/omc/subscription-advice']}>
      <I18nProvider><SubscriptionAdvicePage reader={reader} /></I18nProvider>
    </MemoryRouter>,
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
  window.localStorage.setItem('omc-lang', 'en');
  window.history.replaceState({ idx: 0 }, '', '/omc/subscription-advice');
  configureTimeZone('UTC');
});

describe('subscription advice mount', () => {
  it('keeps the path, the menu label and the back label in one module', () => {
    expect(SUBSCRIPTION_ADVICE_PATH).toBe('/subscription-advice');
    expect(SUBSCRIPTION_ADVICE_NAV_LABEL_KEY).toBe('nav.subscription_advice');
    expect(SUBSCRIPTION_ADVICE_BACK_LABEL_KEY).toBe('common.back');
  });

  it('places the entry last under Capabilities, after quota lending', () => {
    window.__OMCPA_CONFIG__ = { basePath: '/omc', demo: false };
    const groups = buildNavGroups([]);
    const { entry, group } = resolveNavLocation(groups, SUBSCRIPTION_ADVICE_PATH);
    expect(entry?.key).toBe(SUBSCRIPTION_ADVICE_PATH);
    expect(entry?.labelKey).toBe(SUBSCRIPTION_ADVICE_NAV_LABEL_KEY);
    expect(group?.key).toBe('capabilities');
    const items = group?.items.map((item) => item.key) ?? [];
    expect(items[items.length - 1]).toBe(SUBSCRIPTION_ADVICE_PATH);
    expect(items[items.indexOf(SUBSCRIPTION_ADVICE_PATH) - 1]).toBe('/quota-lending');
    // The breadcrumb and the tab title read the same entry name.
    expect(navEntryLabel(entry!, (key) => (key === 'nav.subscription_advice' ? 'Subscription advice' : key)))
      .toBe('Subscription advice');
  });

  it('hides the entry through the existing rail-hiding preference and keeps the rest', () => {
    window.__OMCPA_CONFIG__ = { basePath: '/omc', demo: false };
    const visible = retainVisibleGroups(buildNavGroups([]), new Set([SUBSCRIPTION_ADVICE_PATH]));
    const keys = visible.flatMap((group) => group.items.map((item) => item.key));
    expect(keys).not.toContain(SUBSCRIPTION_ADVICE_PATH);
    expect(keys).toContain('/quota-lending');
    expect(visible.find((group) => group.key === 'capabilities')?.items.map((item) => item.key)).toEqual([
      '/model-groups', '/repo-keys', '/quota-lending',
    ]);
  });

});

describe('subscription advice page shell', () => {
  it('offers no back control on a direct open, and one when history has an entry behind it', async () => {
    const first = renderPage(() => Promise.resolve({ coverageDays: null, generatedAtMS: null }));
    expect(await screen.findByText('No usable quota reading yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Go back' })).toBeNull();
    first.unmount();

    window.history.replaceState({ idx: 1 }, '', '/omc/subscription-advice');
    renderPage(() => Promise.resolve({ coverageDays: null, generatedAtMS: null }));
    expect(await screen.findByRole('button', { name: 'Go back' })).toBeTruthy();
  });

  it('draws the title and the price entry, and no coverage note without a reading', async () => {
    const { container } = renderPage(() => Promise.resolve({ coverageDays: null, generatedAtMS: null }));
    const head = (await waitFor(() => {
      const found = container.querySelector('.terminal-page-head');
      expect(found).toBeTruthy();
      return found as HTMLElement;
    }));
    expect(head.querySelector('.terminal-title')?.textContent).toBe('Subscription advice');
    expect(head.querySelector('.terminal-subtitle')).toBeNull();
    const price = screen.getByRole('button', { name: 'Enter prices' });
    // The panel is wired (P14): the entry opens it rather than being a placeholder.
    expect(price.hasAttribute('disabled')).toBe(false);
    // The coverage days are never repeated in the body.
    expect(container.textContent).not.toContain('Data coverage');
  });

  it('shows the empty state with the way to refresh readings when nothing was ever read', async () => {
    const { container } = renderPage(() => Promise.resolve({ coverageDays: null, generatedAtMS: null }));
    expect(await screen.findByText('No usable quota reading yet')).toBeTruthy();
    const link = screen.getByRole('link', { name: 'Refresh quota in OAuth management' });
    expect(link.getAttribute('href')).toBe(OAUTH_MANAGEMENT_PATH);
    // The empty state is the whole body: no placeholder blocks behind it.
    expect(container.querySelector('[data-subscription-advice-pending]')).toBeNull();
  });

  it('shows the coverage note once a reading exists, and no explanation under the header', async () => {
    const { container } = renderPage(() => Promise.resolve({ coverageDays: 12, generatedAtMS: NOW }));
    expect(await screen.findByText('Data coverage: 12 days')).toBeTruthy();
    expect(screen.queryByText('No usable quota reading yet')).toBeNull();
    // AC-30: a reading with no class blocks yet shows nothing under the header, not a note about it.
    expect(container.textContent).not.toMatch(/not wired|pending blocks|still to come/i);
  });

  it('states a failed read and lets the reader re-read in place', async () => {
    let calls = 0;
    const reader: SubscriptionAdviceReader = () => {
      calls += 1;
      return calls === 1 ? Promise.reject(new Error('gateway unreachable')) : Promise.resolve({ coverageDays: 4, generatedAtMS: NOW });
    };
    const { container } = renderPage(reader);
    expect(await screen.findByText('Subscription advice could not be read')).toBeTruthy();
    expect(container.textContent).toContain('gateway unreachable');
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('Data coverage: 4 days')).toBeTruthy();
    expect(container.textContent).not.toContain('gateway unreachable');
  });

  it('keeps the previous reading and its time on screen when a later read fails', async () => {
    let calls = 0;
    const reader: SubscriptionAdviceReader = async () => {
      calls += 1;
      if (calls === 1) return { coverageDays: 9, generatedAtMS: NOW };
      throw new Error('gateway unreachable');
    };
    const view = renderPage(reader);
    expect(await screen.findByText('Data coverage: 9 days')).toBeTruthy();
    // A second mount is the next day's read, and it fails: the screen must keep yesterday's result
    // and its time rather than replace them with a failure page.
    view.unmount();
    const later = renderPage(reader);
    expect(await screen.findByText('Subscription advice could not be read')).toBeTruthy();
    expect(later.baseElement.textContent).toMatch(/Showing the result from Nov 23, 2026/);
    expect(later.baseElement.textContent).toContain('Data coverage: 9 days');
  });

  it('does not flash the failure on a revisit: a retained reading waits for the read to fail first', async () => {
    const reading: SubscriptionAdviceReading = { coverageDays: 9, generatedAtMS: NOW };
    // One stable reader across both visits: the retained reading is keyed by reader, so a fresh
    // closure per visit would start from nothing and the defect could not appear.
    const answers: Array<Promise<SubscriptionAdviceReading>> = [Promise.resolve(reading)];
    const reader: SubscriptionAdviceReader = () => answers.shift() ?? Promise.resolve(reading);
    const first = renderPage(reader);
    expect(await screen.findByText('Data coverage: 9 days')).toBeTruthy();
    first.unmount();

    let settle: (value: SubscriptionAdviceReading) => void = () => undefined;
    answers.push(new Promise<SubscriptionAdviceReading>((resolve) => { settle = resolve; }));
    const revisit = renderPage(reader);
    // The read has not returned yet: the retained reading must not be painted as a failed one.
    expect(revisit.container.textContent).not.toContain('Subscription advice could not be read');
    expect(revisit.container.textContent).not.toContain('Showing the result from');
    settle(reading);
    expect(await screen.findByText('Data coverage: 9 days')).toBeTruthy();
    expect(revisit.container.textContent).not.toContain('Subscription advice could not be read');
  });

  it('says the stale result without a time when the retained reading has no instant', async () => {
    let calls = 0;
    const reader: SubscriptionAdviceReader = async () => {
      // The placeholder reader resolves "no usable reading" with no instant; the frame that shows it
      // as the fallback must not print "from" with nothing after it.
      calls += 1;
      if (calls === 1) return { coverageDays: 5, generatedAtMS: null };
      throw new Error('gateway unreachable');
    };
    const first = renderPage(reader);
    expect(await screen.findByText('Data coverage: 5 days')).toBeTruthy();
    first.unmount();
    const view = renderPage(reader);
    expect(await screen.findByText('Subscription advice could not be read')).toBeTruthy();
    expect(view.container.textContent).not.toContain('Showing the result from');
    expect(view.container.textContent).toContain('gateway unreachable');
  });

  it('renders the retained time in the console time zone, not the browser one', async () => {
    configureTimeZone('Asia/Shanghai');
    const reading: SubscriptionAdviceReading = { coverageDays: 9, generatedAtMS: NOW };
    let calls = 0;
    const reader: SubscriptionAdviceReader = async () => {
      calls += 1;
      if (calls === 1) return reading;
      throw new Error('gateway unreachable');
    };
    const first = renderPage(reader);
    expect(await screen.findByText('Data coverage: 9 days')).toBeTruthy();
    first.unmount();
    const later = renderPage(reader);
    expect(await screen.findByText('Subscription advice could not be read')).toBeTruthy();
    // 09:30Z is 17:30 in Shanghai; a browser-local format under the test's UTC env would print 9:30.
    expect(later.baseElement.textContent).toMatch(/Showing the result from .*5:30/);
  });
});

describe('subscription advice page typography', () => {
  // AC-25 is about computed size, which jsdom cannot resolve from a CSS module. The one claim a
  // unit test can hold is the sheet's own: every size it names is the secondary step or larger,
  // and none of the smaller steps is used. A regression to `--text-sm` fails here.
  it('never asks for a size below the secondary step on the main screen', () => {
    const sheet = fs.readFileSync(
      path.resolve(HERE, '../src/pages/subscriptionAdvice/page.module.css'),
      'utf8',
    );
    const sizes = [...sheet.matchAll(/font-size:\s*([^;]+);/g)].map((match) => match[1].trim());
    // Every rule makes its own claim; the set is what the sheet promises. An appended rule may add
    // another name from the large end, but no rule below the secondary step becomes allowed.
    expect(new Set(sizes)).toEqual(new Set(['var(--text-md)', 'var(--text-base)']));
    expect(sizes.length).toBeGreaterThanOrEqual(2);
    for (const token of ['--text-2xs', '--text-xs', '--text-sm']) {
      expect(sheet).not.toContain(token);
    }
  });
});
