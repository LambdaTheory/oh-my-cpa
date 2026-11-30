// Browser helper for the managed-lending suite: Edge headless through
// playwright-core (the built-in Playwright browsers are not installed on this
// machine). Pages are opened with a fresh context per call, already logged in.

import fs from 'node:fs';
import path from 'node:path';
import { chromium } from 'playwright-core';
import { PASSWORD, SHOTS, SUITE_TMP } from './lib.mjs';

const EDGE = 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe';

export async function launchEdge() {
  return chromium.launch({ executablePath: EDGE, headless: true });
}

/**
 * Opens a page of the scene. `waitFor` is a selector that proves the page rendered
 * what the case needs; the default is the first pool of the lending page.
 */
export async function openPage(browser, scene, {
  route = '/quota-lending',
  lang = 'zh',
  theme = 'omc-light',
  width = 1280,
  height = 1000,
  waitFor = '[data-lending-pool]',
  timezoneId,
  managedStub,
} = {}) {
  const context = await browser.newContext({ viewport: { width, height }, reducedMotion: 'reduce', ...(timezoneId ? { timezoneId } : {}) });
  if (managedStub) {
    // Answers only the managed-state list with the given payload; every other request goes through.
    // This checks how the page words a state the real loop cannot be made to produce.
    await context.route('**/management/quota/lending/managed', (route) => (route.request().method() === 'GET'
      ? route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(managedStub) })
      : route.continue()));
  }
  await context.addInitScript(([chosenLang, chosenTheme]) => {
    if (!/^https?:$/.test(location.protocol)) return;
    localStorage.setItem('omc-lang', chosenLang);
    localStorage.setItem('omc-theme', chosenTheme);
  }, [lang, theme]);
  const login = await context.request.post(`${scene.appURL}/api/auth/login`, { data: { password: PASSWORD } });
  if (login.status() !== 200) throw new Error(`browser login returned ${login.status()}`);
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  await page.goto(`${scene.appURL}${route}`, { waitUntil: 'domcontentloaded' });
  if (waitFor) await page.locator(waitFor).first().waitFor({ timeout: 45_000 });
  return { context, page, errors, async close() { await context.close(); } };
}

/** Collapses the whitespace runs innerText leaves behind so sentences can be compared. */
export const flat = (text) => String(text ?? '').replace(/\s+/g, ' ').trim();

export async function textOf(page, selector) {
  const node = page.locator(selector).first();
  if ((await node.count()) === 0) return null;
  return flat(await node.innerText());
}

export async function allTextsOf(page, selector) {
  const nodes = page.locator(selector);
  const count = await nodes.count();
  const out = [];
  for (let i = 0; i < count; i += 1) out.push(flat(await nodes.nth(i).innerText()));
  return out;
}

/** Saves a screenshot under shots/<caseId>/ (never committed) and returns its path. */
export async function shoot(page, caseId, name, { fullPage = true } = {}) {
  const dir = path.join(SHOTS, caseId);
  fs.mkdirSync(dir, { recursive: true });
  const file = path.join(dir, `${name}.png`);
  await page.screenshot({ path: file, fullPage });
  return file;
}

/** The status bar for one provider as the operator reads it. */
export async function statusBar(page, provider = 'codex') {
  const bar = page.locator(`[data-lending-managed-bar][data-lending-managed-provider="${provider}"]`).first();
  if ((await bar.count()) === 0) return null;
  const state = await bar.getAttribute('data-lending-managed-bar');
  const buttons = await bar.locator('button').evaluateAll((nodes) => nodes.map((node) => ({
    action: node.getAttribute('data-lending-managed-action'),
    text: (node.innerText || '').replace(/\s+/g, ' ').trim(),
    disabled: node.disabled || node.getAttribute('aria-disabled') === 'true',
  })));
  return { state, text: flat(await bar.innerText()), buttons };
}

export { SUITE_TMP };
