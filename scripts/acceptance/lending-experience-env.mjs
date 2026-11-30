#!/usr/bin/env node
// Experience environment for the quota-lending first phase.
//
// Starts the in-process fake CPA with the `hero` scene (two Codex Pro 200 seats
// named codex-demo-a / codex-demo-b), starts the built Windows app against a
// durable data directory, turns the automatic quota policy off, and seeds one
// reading so the OAuth page shows the advice entry and the second-level page
// shows the two cards at the ratios the operator captured.
//
// Run: node scripts/acceptance/lending-experience-env.mjs
//      node scripts/acceptance/lending-experience-env.mjs --check
//      node scripts/acceptance/lending-experience-env.mjs --reseed
//
// Scenes (`OMC_LENDING_FIXTURE`, run mode only): `hero` (default, the two cards from
// the capture), `revHeroKeep` (the same two already ranked right), `revOutside` (the
// pool plus same-model cards outside it), and `revCommandCode` (a Command Code pool
// with mixed window shapes). A scene other than the hero needs its own data
// directory, because the stored snapshot from a previous scene would otherwise stay
// on the roster:
//
//   OMC_LENDING_FIXTURE=revCommandCode OMC_LENDING_DATA_DIR=tmp/lending-scene-cmdcode \
//     OMC_LENDING_APP_PORT=18651 OMC_LENDING_CPA_PORT=18652 OMC_LENDING_CONTROL_PORT=18653 \
//     node scripts/acceptance/lending-experience-env.mjs
//
// The default mode keeps running until stopped. `--check` starts a private
// environment on 18441/18442, asserts the seeded numbers and the rendered entry
// and tag, then exits non-zero on any mismatch. `--reseed` asks the running
// default environment to re-anchor the hero scene at the current instant, which
// is also how the "two hours later it says balanced" drift is reset.

import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright-core';
import { createFakeCpaServer, FAKE_CPA_MANAGEMENT_KEY } from '../fake-cpa.mjs';
import { createLendingControlServer } from './lending-managed/control.mjs';
import { restartApplication } from './lending-managed/app-restart.mjs';
import { isolatedAppEnvironment } from './environment.mjs';
import { closeBrowser, closeServer, launchBrowser, stopProcess } from './lifecycle.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const mode = process.argv.includes('--check') ? 'check' : process.argv.includes('--reseed') ? 'reseed' : 'run';
// The check run always uses the hero scene it asserts; a manual run may pick another fixture
// to inspect a scene the hero cards cannot express (for example two plans).
const HERO = mode === 'run' ? (process.env.OMC_LENDING_FIXTURE?.trim() || 'hero') : 'hero';
const PASSWORD = FAKE_CPA_MANAGEMENT_KEY;
const BINARY = path.resolve(root, process.env.OMCPA_BROWSER_BINARY?.trim() || 'tmp/omc-lending.exe');
// Settings a suite needs the application to see (a faster background loop, its
// on/off switch) travel as OMCPA_* like any deployment setting. These two name
// tools of this script, not settings, so they stay out of the application.
const TOOL_ONLY_ENV = new Set(['OMCPA_BROWSER_BINARY', 'OMCPA_SEED_USAGE_BINARY']);
const appPassthrough = Object.fromEntries(Object.entries(process.env)
  .filter(([name]) => /^OMCPA_/i.test(name) && !TOOL_ONLY_ENV.has(name.toUpperCase())));

function port(name, fallback) {
  const raw = process.env[name];
  const value = raw == null || raw === '' ? fallback : Number(raw);
  if (!Number.isInteger(value) || value <= 0) throw new Error(`${name} must be a positive integer`);
  return value;
}

const APP_PORT = port('OMC_LENDING_APP_PORT', mode === 'check' ? 18644 : 18641);
const CPA_PORT = port('OMC_LENDING_CPA_PORT', mode === 'check' ? 18645 : 18642);
const CONTROL_PORT = port('OMC_LENDING_CONTROL_PORT', mode === 'check' ? 18646 : 18643);
const dataDir = path.resolve(root, process.env.OMC_LENDING_DATA_DIR || (mode === 'check' ? 'tmp/lending-check-data' : 'tmp/lending-experience-data'));
const appURL = `http://127.0.0.1:${APP_PORT}/omc`;
const pageURL = `${appURL}/oauth-management?page_size=48`;
const lendingURL = `${appURL}/quota-lending`;
// A check run must not overwrite the long-running environment's state file, or the recorded
// PIDs and URL would point at the short-lived private ports.
// A second, one-off environment on another port must not overwrite the default one's state file.
const stateName = mode === 'check' ? 'lending-experience-env-check.json' : APP_PORT === 18641 ? 'lending-experience-env.json' : 'lending-experience-env-' + APP_PORT + '.json';
const statePath = path.join(root, 'tmp', stateName);
const logPath = path.join(root, 'tmp', 'lending-experience-app.log');

async function waitFor(url, timeoutMs = 60_000) {
  const deadline = Date.now() + timeoutMs;
  let lastError;
  while (Date.now() < deadline) {
    try {
      const response = await fetch(url, { redirect: 'manual', signal: AbortSignal.timeout(1000) });
      if (response.status > 0) return response;
    } catch (error) {
      lastError = error;
    }
    await new Promise((resolve) => setTimeout(resolve, 150));
  }
  throw new Error(`timed out waiting for ${url}: ${lastError?.message ?? 'no response'}`);
}

function assertBinary() {
  if (!fs.existsSync(BINARY)) {
    console.error(`app binary does not exist: ${BINARY}`);
    console.error('build it first: pnpm build, then cross-compile cmd/oh-my-cpa into tmp/omc-lending.exe with docker golang:1.27.1');
    process.exit(2);
  }
}

// The application's own settings. A restart relaunches with exactly this set, so
// the environment variables are built once and must not depend on run state.
function applicationEnvironment() {
  return isolatedAppEnvironment({
    ...appPassthrough,
    OMCPA_LISTEN_ADDR: `127.0.0.1:${APP_PORT}`,
    OMCPA_BASE_PATH: '/omc',
    OMCPA_DATA_DIR: dataDir,
    OMCPA_MASTER_KEY: 'fixture-master-key-for-the-lending-experience',
    OMCPA_CPA_BASE_URL: `http://127.0.0.1:${CPA_PORT}`,
    OMCPA_CPA_MANAGEMENT_KEY: PASSWORD,
    OMCPA_CPA_USAGE_ADDR: '',
    OMCPA_USAGE_INGEST_ENABLED: 'false',
    OMCPA_UPDATE_CHECK_ENABLED: 'false',
    OMCPA_UPDATE_CHECK_ON_PAGE_LOAD: 'false',
    // N4: a caller may point the console at its own public address, which is how
    // a notification's page link is checked; unset keeps what a deployment gets.
    OMCPA_PUBLIC_URL: process.env.OMCPA_PUBLIC_URL ?? '',
    OMCPA_VERSION: 'v0.1.0-lending-experience',
    TZ: 'Asia/Shanghai',
  });
}

async function startEnvironment() {
  assertBinary();
  fs.mkdirSync(dataDir, { recursive: true });
  const fakeCpa = createFakeCpaServer({ lendingFixture: HERO, lendingOnly: true });
  await new Promise((resolve, reject) => {
    fakeCpa.server.once('error', reject);
    fakeCpa.server.listen(CPA_PORT, '127.0.0.1', resolve);
  });

  const appLog = fs.createWriteStream(logPath, { flags: 'a' });
  const launchApp = () => {
    const child = spawn(BINARY, [], {
      cwd: root,
      windowsHide: true,
      env: applicationEnvironment(),
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    child.stdout.on('data', (chunk) => appLog.write(chunk));
    child.stderr.on('data', (chunk) => appLog.write(chunk));
    return child;
  };
  const login = async () => {
    const response = await fetch(`${appURL}/api/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password: PASSWORD }),
    });
    if (response.status !== 200) throw new Error(`login returned ${response.status}`);
    return (response.headers.getSetCookie?.() ?? []).map((entry) => entry.split(';')[0]).join('; ');
  };

  const environment = {
    fakeCpa,
    appProcess: null,
    cookie: '',
    async seed() {
      const response = await fetch(`${appURL}/api/v1/management/quota/refresh`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Cookie: environment.cookie },
        body: JSON.stringify({ auth_indexes: fakeCpa.fixture.lendingAuthIndexes() }),
      });
      if (response.status !== 200) throw new Error(`seed refresh returned ${response.status}: ${await response.text()}`);
      return response.status;
    },
    // N6: only the application process. The fake CPA, its clock and the data
    // directory stay untouched; the session is fetched again because a stopped
    // process can drop the one it issued.
    async restart() {
      const restarted = await restartApplication({
        stop: () => stopProcess(environment.appProcess, 5000),
        launch: launchApp,
        waitUntilReady: () => waitFor(appURL),
        login,
      });
      environment.appProcess = restarted.appProcess;
      environment.cookie = restarted.session;
      return environment.appProcess.pid;
    },
    async stop() {
      appLog.end();
      await stopProcess(environment.appProcess, 5000);
      await closeServer(fakeCpa.server);
    },
  };

  environment.appProcess = launchApp();
  try {
    await waitFor(appURL);
    environment.cookie = await login();
    await fetch(`${appURL}/api/v1/preferences/omc_quota_auto_refresh`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', Cookie: environment.cookie },
      body: JSON.stringify({ interval_minutes: 0, refresh_on_reset: false }),
    });
    await environment.seed();
    return environment;
  } catch (error) {
    await environment.stop().catch(() => {});
    throw error;
  }
}
async function overview(environment) {
  const response = await fetch(`${appURL}/api/v1/management/quota`, {
    headers: { Cookie: environment.cookie },
  });
  if (response.status !== 200) throw new Error(`quota overview returned ${response.status}`);
  return response.json();
}

function findPool(lending) {
  return (lending?.pools ?? []).find((pool) => pool.provider === 'codex' && pool.plan_type === 'pro');
}

function findCard(pool, authIndex) {
  return (pool?.cards ?? []).find((card) => card.auth_index === authIndex);
}

function closeEnough(actual, expected, tolerance = 0.15) {
  return typeof actual === 'number' && Math.abs(actual - expected) <= tolerance;
}

function report(check, name, condition, detail = '') {
  check.total += 1;
  if (!condition) check.failed.push(name);
  console.log(`${condition ? 'PASS' : 'FAIL'}  ${name}${detail ? ` - ${detail}` : ''}`);
}
async function checkHero() {
  const environment = await startEnvironment();
  let browser;
  const check = { total: 0, failed: [] };
  try {
    const data = await overview(environment);
    const lending = data.lending;
    const pool = findPool(lending);
    const cardA = findCard(pool, 'auth-lend-hero-a');
    const cardB = findCard(pool, 'auth-lend-hero-b');

    report(check, 'pool is advised', pool?.state === 'advised', `state=${pool?.state}`);
    report(check, 'A is ranked first', cardA?.role === 'suggested' && cardA?.tier === 1, `role=${cardA?.role} tier=${cardA?.tier}`);
    report(check, 'B is ranked second', cardB?.role === 'suggested' && cardB?.tier === 2, `role=${cardB?.role} tier=${cardB?.tier}`);
    report(check, 'both current priorities are unset', cardA?.priority === 0 && cardA?.priority_is_default === true
      && cardB?.priority === 0 && cardB?.priority_is_default === true, `A=${cardA?.priority}/${cardA?.priority_is_default} B=${cardB?.priority}/${cardB?.priority_is_default}`);
    report(check, 'A needs no change', cardA?.suggested_priority === 0 && cardA?.needs_change === false, `suggested=${cardA?.suggested_priority} change=${cardA?.needs_change}`);
    report(check, 'B is suggested -10', cardB?.suggested_priority === -10 && cardB?.needs_change === true, `suggested=${cardB?.suggested_priority} change=${cardB?.needs_change}`);
    report(check, 'the pool counts one change', pool?.needs_change_count === 1, `count=${pool?.needs_change_count}`);
    report(check, 'pool has a validity instant', typeof pool?.valid_until_ms === 'number', `valid_until_ms=${pool?.valid_until_ms}`);

    browser = await launchBrowser(chromium, { headless: true });
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, reducedMotion: 'reduce' });
    await context.addInitScript(() => {
      if (!/^https?:$/.test(location.protocol)) return;
      localStorage.setItem('omc-lang', 'zh');
      localStorage.setItem('omc-theme', 'omc-light');
    });
    const login = await context.request.post(`${appURL}/api/auth/login`, { data: { password: PASSWORD } });
    report(check, 'browser context login', login.status() === 200, `status=${login.status()}`);

    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', (error) => errors.push(error.message));
    await page.goto(pageURL, { waitUntil: 'domcontentloaded' });
    const entry = page.locator('[data-lending-entry="change"]');
    await entry.waitFor({ timeout: 20_000 });
    const entryText = (await entry.innerText()).replace(/[ ]+/g, ' ').trim();
    report(check, 'OAuth entry says one card needs a change', entryText.includes('额度拆借 · 1 张要改'), entryText);
    const isLink = await entry.evaluate((node) => node.tagName === 'A' && Boolean(node.getAttribute('href')));
    report(check, 'entry is a link', isLink, entryText);

    const rowState = await page.waitForFunction(() => {
      const text = document.body.innerText;
      return text.includes('codex-demo-a') && text.includes('codex-demo-b') ? {
        fast: Array.from(document.querySelectorAll('*'))
          .filter((node) => node.getAttribute('data-fast-reset') === 'low')
          .map((node) => {
            let current = node;
            for (let depth = 0; depth < 10 && current; depth += 1, current = current.parentElement) {
              const content = current.textContent ?? '';
              if (content.includes('codex-demo-a') || content.includes('codex-demo-b')) {
                return content.includes('codex-demo-b') ? 'b' : 'a';
              }
            }
            return 'unknown';
          }),
      } : false;
    }, null, { timeout: 20_000 });
    const owners = await rowState.jsonValue();
    // A's long window is not close to resetting, but its 5-hour window is (5% left, 20 minutes out),
    // so both rows show the reading-level mark. It is not the lending verdict either way.
    report(check, 'A row carries the low tag for its 5-hour window', owners.fast.includes('a'), JSON.stringify(owners.fast));
    report(check, 'B row carries the low tag for its weekly window', owners.fast.includes('b'), JSON.stringify(owners.fast));

    await page.goto(lendingURL, { waitUntil: 'domcontentloaded' });
    const poolNode = page.locator('[data-lending-pool]');
    await poolNode.waitFor({ timeout: 20_000 });
    report(check, 'lending page pool state is advised', await poolNode.getAttribute('data-lending-state') === 'advised');
    const verdictCount = await page.locator('[data-lending-pool-verdict]').count();
    report(check, 'the pool title row carries no verdict tag', verdictCount === 0, `count=${verdictCount}`);
    const sentence = (await page.locator('[data-lending-sentence]').innerText()).replace(/[ ]+/g, ' ').trim();
    report(check, 'the sentence names only B at -10',
      sentence.includes('codex-demo-b') && /-10|−10/.test(sentence) && !sentence.includes('codex-demo-a'), sentence);
    const rowA = await page.locator('[data-lending-card="auth-lend-hero-a"]').innerText();
    const rowB = await page.locator('[data-lending-card="auth-lend-hero-b"]').innerText();
    report(check, 'A row carries no change tag and no way to the field',
      !rowA.includes('不用改') && !rowA.includes('要改') && (await page.locator('[data-lending-card="auth-lend-hero-a"] [data-lending-go]').count()) === 0,
      rowA.replace(/[ ]+/g, ' ').trim());
    report(check, 'B row says now 0, suggests -10 and offers the field',
      rowB.includes('0') && /-10|−10/.test(rowB) && !rowB.includes('要改')
        && (await page.locator('[data-lending-card="auth-lend-hero-b"] [data-lending-go]').count()) === 1,
      rowB.replace(/[ ]+/g, ' ').trim());
    // This environment runs a backend that does not send `write_enabled` yet, so the advice must
    // render without either write control (AC-50).
    report(check, 'a backend without write_enabled offers no write control',
      (await page.locator('[data-lending-apply]').count()) === 0 && (await page.locator('[data-lending-revert-bar]').count()) === 0);
    const goLink = page.locator('[data-lending-card="auth-lend-hero-b"] [data-lending-go="page"]');
    const goHref = (await goLink.getAttribute('href')) || '';
    report(check, 'B offers the way to the field without a number', (await goLink.count()) === 1 && goHref.includes('auth-lend-hero-b') && !goHref.includes('10'), goHref);
    report(check, 'A offers no way to the field', (await page.locator('[data-lending-card="auth-lend-hero-a"] [data-lending-go]').count()) === 0);
    fs.mkdirSync(path.resolve(root, 'tmp/lending-proof'), { recursive: true });
    await page.screenshot({ path: path.resolve(root, 'tmp/lending-proof/hero-lending.png'), fullPage: true });
    report(check, 'no page error', errors.length === 0, errors.join(' | '));
    const state = {
      url: pageURL,
      lendingUrl: lendingURL,
      password: PASSWORD,
      appPort: APP_PORT,
      fakeCpaPort: CPA_PORT,
      controlPort: CONTROL_PORT,
      dataDir,
      binary: BINARY,
      nodePid: process.pid,
      appPid: environment.appProcess.pid,
      checkedAt: new Date().toISOString(),
    };
    fs.mkdirSync(path.dirname(statePath), { recursive: true });
    fs.writeFileSync(statePath, JSON.stringify(state, null, 2) + String.fromCharCode(10));

    console.log('');
    console.log(`${check.total - check.failed.length}/${check.total} checks passed`);
    if (check.failed.length > 0) {
      console.error(`failed: ${check.failed.join(', ')}`);
      process.exitCode = 1;
    }
  } finally {
    if (browser) await closeBrowser(browser).catch(() => {});
    await environment.stop().catch(() => {});
  }
}

async function reseed() {
  const response = await fetch(`http://127.0.0.1:${CONTROL_PORT}/reseed`, { method: 'POST' });
  const body = await response.text();
  if (response.status !== 200) {
    console.error(`reseed failed (${response.status}): ${body}`);
    process.exit(1);
  }
  console.log(`reseeded the hero scene at ${new Date().toISOString()}`);
  console.log(body);
}
async function run() {
  const environment = await startEnvironment();
  const state = {
    url: pageURL,
    lendingUrl: lendingURL,
    password: PASSWORD,
    appPort: APP_PORT,
    fakeCpaPort: CPA_PORT,
    controlPort: CONTROL_PORT,
    dataDir,
    binary: BINARY,
    nodePid: process.pid,
    appPid: environment.appProcess.pid,
    startedAt: new Date().toISOString(),
  };
  const writeState = () => {
    fs.mkdirSync(path.dirname(statePath), { recursive: true });
    fs.writeFileSync(statePath, JSON.stringify(state, null, 2) + String.fromCharCode(10));
  };
  // The fake CPA's controls (clock, injected failures, direct edits, restart) come
  // from the shared module so a suite can drive this environment and an
  // in-process fixture through the same client. The host adds the two routes that
  // need the application.
  const control = createLendingControlServer({
    fakeCpa: environment.fakeCpa,
    extraRoutes: {
      'POST /reseed': async () => {
        environment.fakeCpa.fixture.setLendingFixture(HERO);
        const seedStatus = await environment.seed();
        return { payload: { ok: true, seedStatus, seededAt: new Date().toISOString() } };
      },
      // N6: the application alone restarts; the fake CPA and the data directory
      // keep their state, and the recorded PID moves with the new process.
      'POST /app/restart': async () => {
        const appPid = await environment.restart();
        state.appPid = appPid;
        state.restartedAt = new Date().toISOString();
        writeState();
        return { payload: { ok: true, appPid } };
      },
      'GET /status': async () => ({
        payload: {
          ok: true,
          url: pageURL,
          lendingUrl: lendingURL,
          clockMS: environment.fakeCpa.fixture.now(),
        },
      }),
    },
  });
  await new Promise((resolve, reject) => {
    control.once('error', reject);
    control.listen(CONTROL_PORT, '127.0.0.1', resolve);
  });

  let stopping = false;
  const stop = async (code = 0) => {
    if (stopping) return;
    stopping = true;
    await closeServer(control).catch(() => {});
    await environment.stop().catch(() => {});
    process.exit(code);
  };
  process.on('SIGINT', () => { void stop(0); });
  process.on('SIGTERM', () => { void stop(0); });

  writeState();
  console.log('lending experience environment ready');
  console.log(`URL:       ${pageURL}`);
  console.log(`lending:   ${lendingURL}`);
  console.log(`password:  ${PASSWORD}`);
  console.log(`fake CPA:  http://127.0.0.1:${CPA_PORT}`);
  console.log(`control:   http://127.0.0.1:${CONTROL_PORT}`);
  console.log(`state:     ${path.relative(root, statePath)}`);
  console.log(`log:       ${path.relative(root, logPath)}`);
  console.log('write controls: inject failures/delays (`POST /write-rules`), edit a card (`POST /priority`),');
  console.log('                refill a window (`POST /refill`), advance the clock (`POST /clock`),');
  console.log('                simulate a gateway restart (`POST /restart`), restart only the');
  console.log('                application (`POST /app/restart`); inspect calls at `GET /requests`.');
  console.log('reseed:    node scripts/acceptance/lending-experience-env.mjs --reseed');
  console.log(`stop:      stop this node process (PID ${process.pid}); the app (PID ${environment.appProcess.pid}) stops with it`);

  await new Promise(() => {});
}

try {
  if (mode === 'check') await checkHero();
  else if (mode === 'reseed') await reseed();
  else await run();
} catch (error) {
  console.error(`lending experience environment failed: ${error?.stack ?? error}`);
  process.exit(1);
}
