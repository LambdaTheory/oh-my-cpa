// Browser helper: Playwright's bundled headless Chromium against the console.
// (The Orca embedded browser is not used by this suite; scripted headless runs
// are repeatable for the incremental retests the dispatch expects.)
import path from 'node:path';
import fs from 'node:fs';
import { chromium } from 'playwright-core';
import { closeBrowser, launchBrowser } from '../../../../../scripts/acceptance/lifecycle.mjs';
import { EVIDENCE_DIR, PASSWORD } from './env.mjs';

export async function openBrowser(env, { lang = 'zh', theme = 'omc-light', viewport = { width: 1440, height: 1000 } } = {}) {
  const browser = await launchBrowser(chromium, { headless: true });
  const context = await browser.newContext({ viewport, reducedMotion: 'reduce' });
  await context.addInitScript(({ language, appearance }) => {
    if (!/^https?:$/.test(location.protocol)) return;
    localStorage.setItem('omc-lang', language);
    localStorage.setItem('omc-theme', appearance);
  }, { language: lang, appearance: theme });
  const login = await context.request.post(`${env.appBase}/api/auth/login`, {
    data: { password: PASSWORD }, headers: { Origin: env.origin },
  });
  if (login.status() !== 200) throw new Error(`browser login returned ${login.status()}`);
  const page = await context.newPage();
  const errors = [];
  const requests = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('console', (message) => { if (message.type() === 'error') errors.push(`console: ${message.text()}`); });
  page.on('request', (request) => requests.push({ method: request.method(), url: request.url(), body: request.postData() ?? '' }));
  return {
    browser, context, page, errors, requests,
    lendingURL: `${env.appBase}/quota-lending`,
    async goLending() {
      await page.goto(`${env.appBase}/quota-lending`, { waitUntil: 'domcontentloaded' });
      await page.locator('[data-lending-pool]').first().waitFor({ timeout: 30_000 });
    },
    async shot(name) {
      fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
      const file = path.join(EVIDENCE_DIR, `${name}.png`);
      await page.screenshot({ path: file, fullPage: true });
      return file;
    },
    async close() { await closeBrowser(browser).catch(() => {}); },
  };
}

export const normalise = (text) => String(text).replace(/[  \t]+/g, ' ').replace(/\n\s*\n+/g, '\n').trim();

// "OMC 设置" page, group "额度拆借": tag the group once, then read or drive its two rows.
export async function openSettingsGroup(page, env) {
  await page.goto(`${env.appBase}/omc-settings`, { waitUntil: 'domcontentloaded' });
  await page.locator('[role=radiogroup]').first().waitFor({ timeout: 30_000 });
  const tagged = await page.evaluate(() => {
    const heading = [...document.querySelectorAll('h3')].find((node) => /额度拆借|[Ll]ending|Quota lending/.test(node.textContent));
    if (!heading) return { found: false, headings: [...document.querySelectorAll('h3')].map((node) => node.textContent) };
    let group = heading;
    while (group && !(group.querySelector('[role=switch]') && group.querySelector('[role=radiogroup]'))) group = group.parentElement;
    if (!group) return { found: false, headings: [heading.textContent] };
    group.setAttribute('data-s18-lending-group', '');
    return { found: true };
  });
  if (!tagged.found) throw new Error(`lending settings group not found: ${JSON.stringify(tagged)}`);
  return page.locator('[data-s18-lending-group]');
}

export async function readSettingsGroup(page) {
  return page.evaluate(() => {
    const group = document.querySelector('[data-s18-lending-group]');
    const sw = group.querySelector('[role=switch]');
    const radios = [...group.querySelectorAll('input[type=radio]')].map((input) => ({
      label: input.closest('label')?.innerText.trim(), checked: input.checked, disabled: input.disabled,
    }));
    const insideCard = Boolean(group.closest('.ant-card'));
    return {
      heading: group.querySelector('h3')?.textContent.trim(),
      text: group.innerText.replace(/\s+/g, ' ').trim(),
      switch: { label: sw.getAttribute('aria-label'), checked: sw.getAttribute('aria-checked') === 'true', disabled: sw.disabled || sw.getAttribute('aria-disabled') === 'true' },
      radios,
      insideCard,
      previousHeading: (() => { let node = group.previousElementSibling; while (node && !node.querySelector?.('h3') && !(node.tagName === 'H3')) node = node.previousElementSibling; return node?.querySelector?.('h3')?.textContent.trim() ?? node?.textContent?.trim() ?? null; })(),
    };
  });
}

// ---- apply / revert dialogs ------------------------------------------------
import { cjk } from './lib.mjs';

// Text and buttons (spaces removed from the button names) of the open dialog, or null.
export async function dialogState(page) {
  return page.evaluate(() => {
    const dialog = document.querySelector('[role=dialog]');
    if (!dialog) return null;
    return {
      text: dialog.innerText.replace(/[ \t]+/g, ' ').replace(/\n+/g, '\n').trim(),
      buttons: [...dialog.querySelectorAll('button')].map((node) => node.innerText.replace(/\s+/g, '').trim()).filter(Boolean),
    };
  });
}

// Open the confirm sheet of "按推荐配置" (optionally of one pool).
export async function openApply(page, poolId) {
  const trigger = poolId ? page.locator(`[data-lending-apply="${poolId}"]`) : page.locator('[data-lending-apply]').first();
  await trigger.click();
  await page.getByRole('dialog').waitFor({ timeout: 20_000 });
  return dialogState(page);
}

export const dialogButton = (page, label) => page.getByRole('dialog').getByRole('button', { name: cjk(label) });

// Click a confirm button that posts to `urlPart`, wait for the response and the dialog to change.
export async function confirmAndCapture(page, { label = '确认写入', urlPart = '/lending/apply', method = 'POST' } = {}) {
  const waiting = page.waitForResponse((response) => response.url().includes(urlPart) && response.request().method() === method, { timeout: 90_000 });
  await dialogButton(page, label).click();
  const response = await waiting;
  const json = await response.json().catch(() => null);
  await dialogButton(page, label).waitFor({ state: 'detached', timeout: 30_000 }).catch(() => {});
  return { status: response.status(), json, dialog: await dialogState(page) };
}

// What the page shows for each card row: now / suggested / whether it offers "去设置".
export async function cardRows(page) {
  return page.evaluate(() => [...document.querySelectorAll('[data-lending-card]')].map((row) => ({
    id: row.getAttribute('data-lending-card'),
    name: row.querySelector('[data-lending-name]')?.innerText.trim(),
    now: row.querySelector('[data-lending-now]')?.innerText.trim(),
    suggested: row.querySelector('[data-lending-suggested]')?.innerText.trim(),
    go: Boolean(row.querySelector('[data-lending-go]')),
  })));
}
