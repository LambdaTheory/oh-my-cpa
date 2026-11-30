// Environment for the write-side integration suite (fake CPA only).
//
// One call starts: the in-process fake CPA with a lending scene, the same HTTP
// control surface the experience environment mounts, and the built application
// binary on its own data directory. Nothing here talks to a real CPA.
//
// Every environment gets a brand-new data directory (never reused, never deleted),
// so a case that needs "a fresh environment" simply starts another one.
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { createFakeCpaServer, FAKE_CPA_MANAGEMENT_KEY } from '../../../../../scripts/fake-cpa.mjs';
import { createLendingControlServer } from '../../../../../scripts/acceptance/lending-managed/control.mjs';
import { createFakeCpaClient, createLendingControl } from '../../../../../scripts/acceptance/lending-managed/client.mjs';
import { isolatedAppEnvironment } from '../../../../../scripts/acceptance/environment.mjs';
import { closeServer, stopProcess } from '../../../../../scripts/acceptance/lifecycle.mjs';

export const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../../..');
export const BINARY = path.resolve(ROOT, process.env.OMCPA_BROWSER_BINARY?.trim() || 'tmp/omc-lending.exe');
export const PASSWORD = FAKE_CPA_MANAGEMENT_KEY;
export const EVIDENCE_DIR = path.resolve(ROOT, 'docs/delivery/2026-11-27-omc-quota-lending-managed/acceptance/shots');

// The slice owns 18831-18839: slot A is the default environment, slot B a second
// one (a restart or a side-by-side comparison).
export const SLOTS = {
  A: { app: 18831, cpa: 18832, control: 18833 },
  B: { app: 18834, cpa: 18835, control: 18836 },
};

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// Poll an observable condition; the deadline is a guard, not a wait.
export async function waitFor(check, { timeoutMs = 60_000, intervalMs = 120, label = 'condition' } = {}) {
  const deadline = Date.now() + timeoutMs;
  let last;
  while (Date.now() < deadline) {
    try {
      last = await check();
      if (last) return last;
    } catch (error) {
      last = error;
    }
    await sleep(intervalMs);
  }
  throw new Error(`timed out waiting for ${label}${last instanceof Error ? `: ${last.message}` : ''}`);
}

let counter = 0;

/**
 * @param {object} options
 * @param {string} options.fixture      lending scene name (lending-fixtures.mjs)
 * @param {string} [options.name]       label used in the data directory and log names
 * @param {'A'|'B'} [options.slot]
 * @param {Record<string,string>} [options.env]   OMCPA_* settings handed to the application
 * @param {boolean} [options.secret]    F-SECRET: every card file carries three fake secret strings
 * @param {boolean} [options.enableSwitch]  turn the web master switch on after login
 * @param {string} [options.dataDir]    reuse an existing data directory (for a restart on the same data)
 */
export async function startEnv({
  fixture, name = fixture, slot = process.env.S18_SLOT || 'A', env = {}, secret = false, enableSwitch = false, dataDir = null, seed = true,
} = {}) {
  if (!fs.existsSync(BINARY)) throw new Error(`binary does not exist: ${BINARY}`);
  const ports = SLOTS[slot];
  const stamp = new Date().toISOString().replace(/[-:TZ.]/g, '').slice(0, 14);
  counter += 1;
  const dir = dataDir ?? path.join(ROOT, 'tmp', 's18-data', `${name}-${stamp}-${counter}`);
  fs.mkdirSync(dir, { recursive: true });
  fs.mkdirSync(path.join(ROOT, 'tmp', 's18-logs'), { recursive: true });
  const logPath = path.join(ROOT, 'tmp', 's18-logs', `${name}-${stamp}-${counter}.log`);
  const appBase = `http://127.0.0.1:${ports.app}/omc`;
  const origin = `http://127.0.0.1:${ports.app}`;

  const fakeCpa = createFakeCpaServer({ lendingFixture: fixture, lendingOnly: true, lendingSecret: secret });
  await new Promise((resolve, reject) => {
    fakeCpa.server.once('error', reject);
    fakeCpa.server.listen(ports.cpa, '127.0.0.1', resolve);
  });

  const handle = { fixtureName: fixture, name, ports, dir, logPath, appBase, origin, cookie: '', appProcess: null, fakeCpa, appEnvExtra: env };
  const control = createLendingControlServer({ fakeCpa });
  await new Promise((resolve, reject) => {
    control.once('error', reject);
    control.listen(ports.control, '127.0.0.1', resolve);
  });

  const appLog = fs.createWriteStream(logPath, { flags: 'a' });
  const appEnvironment = () => isolatedAppEnvironment({
    ...env,
    OMCPA_LISTEN_ADDR: `127.0.0.1:${ports.app}`,
    OMCPA_BASE_PATH: '/omc',
    OMCPA_DATA_DIR: dir,
    OMCPA_MASTER_KEY: 'fixture-master-key-for-the-lending-experience',
    OMCPA_CPA_BASE_URL: `http://127.0.0.1:${ports.cpa}`,
    OMCPA_CPA_MANAGEMENT_KEY: PASSWORD,
    OMCPA_CPA_USAGE_ADDR: '',
    OMCPA_USAGE_INGEST_ENABLED: 'false',
    OMCPA_UPDATE_CHECK_ENABLED: 'false',
    OMCPA_UPDATE_CHECK_ON_PAGE_LOAD: 'false',
    OMCPA_PUBLIC_URL: env.OMCPA_PUBLIC_URL ?? '',
    OMCPA_VERSION: 'v0.1.0-lending-s18',
    TZ: 'Asia/Shanghai',
  });
  const launch = () => {
    const child = spawn(BINARY, [], { cwd: ROOT, windowsHide: true, env: appEnvironment(), stdio: ['ignore', 'pipe', 'pipe'] });
    child.stdout.on('data', (chunk) => appLog.write(chunk));
    child.stderr.on('data', (chunk) => appLog.write(chunk));
    return child;
  };

  const login = async () => {
    const response = await fetch(`${appBase}/api/auth/login`, {
      method: 'POST', headers: { 'Content-Type': 'application/json', Origin: origin }, body: JSON.stringify({ password: PASSWORD }),
    });
    if (response.status !== 200) throw new Error(`login returned ${response.status}`);
    return (response.headers.getSetCookie?.() ?? []).map((entry) => entry.split(';')[0]).join('; ');
  };
  const ready = () => waitFor(async () => {
    const response = await fetch(appBase, { redirect: 'manual', signal: AbortSignal.timeout(1000) });
    return response.status > 0;
  }, { timeoutMs: 60_000, label: 'application to answer' });

  // Authenticated JSON call against the application (same-origin header on writes).
  handle.api = async (method, route, body, { headers = {}, cookie = true, timeoutMs = 120_000 } = {}) => {
    const started = Date.now();
    const response = await fetch(route.startsWith('http') ? route : `${appBase}${route}`, {
      method,
      headers: {
        ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}),
        ...(cookie ? { Cookie: handle.cookie } : {}),
        ...(method !== 'GET' && method !== 'HEAD' ? { Origin: origin } : {}),
        ...headers,
      },
      body: body === undefined ? undefined : typeof body === 'string' ? body : JSON.stringify(body),
      signal: AbortSignal.timeout(timeoutMs),
    });
    const text = await response.text();
    let json;
    try { json = JSON.parse(text); } catch { json = undefined; }
    return { status: response.status, ms: Date.now() - started, text, json, headers: response.headers };
  };
  const Q = '/api/v1/management/quota';
  handle.paths = {
    quota: Q,
    apply: `${Q}/lending/apply`,
    adjustments: `${Q}/lending/adjustments`,
    settings: `${Q}/lending/settings`,
    managed: `${Q}/lending/managed`,
    pauseAll: `${Q}/lending/managed/pause-all`,
    provider: (provider, action = '') => `${Q}/lending/managed/providers/${provider}${action ? `/${action}` : ''}`,
    revert: (batchId) => `${Q}/lending/batches/${batchId}/revert`,
    audit: '/api/v1/management/audit/events',
  };
  handle.lending = async () => (await handle.api('GET', Q)).json?.lending;
  handle.pools = async () => (await handle.lending())?.pools ?? [];
  handle.pool = async (id) => (await handle.pools()).find((entry) => entry.id === id);
  handle.setSwitch = (enabled) => handle.api('PUT', handle.paths.settings, { enabled });
  handle.refresh = (authIndexes) => handle.api('POST', `${Q}/refresh`, { auth_indexes: authIndexes ?? fakeCpa.fixture.lendingAuthIndexes() });

  // A write-log slice: everything the fake CPA received after this call.
  handle.mark = () => {
    const start = fakeCpa.requests.length;
    return () => fakeCpa.requests.slice(start).map((entry) => ({ ...entry }));
  };
  handle.control = createLendingControl({ baseURL: `http://127.0.0.1:${ports.control}` });
  handle.client = createFakeCpaClient({ baseURL: `http://127.0.0.1:${ports.cpa}` });
  handle.priorities = async () => Object.fromEntries((await handle.client.credentials()).map((file) => [file.name, file.priority]));

  handle.restartApp = async () => {
    await stopProcess(handle.appProcess, 8000);
    handle.appProcess = launch();
    await ready();
    handle.cookie = await login();
    return handle.appProcess.pid;
  };

  handle.stop = async () => {
    await closeServer(control).catch(() => {});
    appLog.end();
    await stopProcess(handle.appProcess, 8000).catch(() => {});
    fakeCpa.fixture.restart?.();
    await closeServer(fakeCpa.server).catch(() => {});
  };

  handle.appProcess = launch();
  try {
    await ready();
    handle.cookie = await login();
    // The suite takes readings by hand so the number of reads is countable.
    await handle.api('PUT', '/api/v1/preferences/omc_quota_auto_refresh', { interval_minutes: 0, refresh_on_reset: false });
    if (seed) {
      const refreshed = await handle.refresh();
      if (refreshed.status !== 200) throw new Error(`seed refresh returned ${refreshed.status}: ${refreshed.text}`);
    }
    if (enableSwitch) {
      const turned = await handle.setSwitch(true);
      if (turned.status !== 200) throw new Error(`enabling the switch returned ${turned.status}: ${turned.text}`);
    }
    return handle;
  } catch (error) {
    await handle.stop().catch(() => {});
    throw error;
  }
}

export async function withEnv(options, task) {
  const environment = await startEnv(options);
  try {
    return await task(environment);
  } finally {
    await environment.stop();
  }
}
