// Driver library for the managed-lending acceptance suite (integration test r1,
// managed side). It launches the real experience-environment script (fake CPA +
// built application) once per scenario on a port triple of this squad's segment,
// and wraps the three doors a case needs: the application's console API, the fake
// CPA's own management API, and the fake CPA's control door.
//
// Nothing here talks to a real CPA or a real Feishu: the fake CPA is in-process
// in the launched script and the application only knows its address.

import { spawn } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { FAKE_CPA_MANAGEMENT_KEY } from '../../../../../scripts/fake-cpa.mjs';
import { createFakeCpaClient, createLendingControl } from '../../../../../scripts/acceptance/lending-managed/client.mjs';
import { expectNoWrites, expectOnlyPriorityFields, expectPriority, expectWriteCount, expectWrites, writeBodies } from '../../../../../scripts/acceptance/lending-managed/assertions.mjs';

export const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../../..');
export const SUITE_TMP = path.join(ROOT, 'tmp', 's26');
export const SHOTS = path.join(ROOT, 'docs', 'delivery', '2026-11-27-omc-quota-lending-managed', 'acceptance', 'shots');
const ENV_SCRIPT = path.join(ROOT, 'scripts', 'acceptance', 'lending-experience-env.mjs');
export const PASSWORD = FAKE_CPA_MANAGEMENT_KEY;
export const MINUTE = 60_000;
export const DAY = 24 * 60 * MINUTE;

export const LANES = [
  [18881, 18882, 18883],
  [18884, 18885, 18886],
  [18887, 18888, 18889],
];

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Polls `fn` until it returns a truthy value; the timeout is a guard, never a success delay. */
export async function waitUntil(fn, { timeout = 60_000, every = 500, label = 'condition' } = {}) {
  const deadline = Date.now() + timeout;
  let last;
  for (;;) {
    try {
      last = await fn();
      if (last) return last;
    } catch (error) {
      last = error;
    }
    if (Date.now() > deadline) {
      throw new Error(`timed out after ${timeout}ms waiting for ${label}${last instanceof Error ? `: ${last.message}` : ''}`);
    }
    await sleep(every);
  }
}

/** Watches an invariant for a fixed window: used to prove that something did NOT happen. */
export async function observe(durationMs, check, { every = 1000 } = {}) {
  const deadline = Date.now() + durationMs;
  const samples = [];
  while (Date.now() < deadline) {
    samples.push(await check());
    await sleep(every);
  }
  samples.push(await check());
  return samples;
}

const portIsFree = (port) => new Promise((resolve) => {
  const probe = net.createServer();
  probe.once('error', () => resolve(false));
  probe.listen(port, '127.0.0.1', () => probe.close(() => resolve(true)));
});

const killTree = (pid) => new Promise((resolve) => {
  if (!pid) { resolve(); return; }
  // Only ever a process this suite started: its own node child and that child's app.
  const killer = spawn('taskkill', ['/PID', String(pid), '/T', '/F'], { windowsHide: true, stdio: 'ignore' });
  killer.on('close', () => resolve());
  killer.on('error', () => resolve());
});

async function readJsonResponse(response) {
  const text = await response.text();
  let body = text;
  try { body = text === '' ? {} : JSON.parse(text); } catch { /* keep text */ }
  return { status: response.status, body, text, headers: response.headers };
}

/**
 * Starts one scenario. `env` carries OMCPA_* settings for the application; the
 * loop interval and the pool interval default to the smallest allowed values.
 */
export async function startScene({
  name,
  fixture,
  ports,
  env = {},
  dataDir,
  enable = true,
  loopInterval = '5s',
  poolInterval = '1m',
}) {
  const [appPort, cpaPort, ctlPort] = ports;
  for (const port of ports) {
    // The previous scene's process tree can take a moment to release its listening sockets.
    // This only waits; it never touches whoever holds the port.
    let free = false;
    for (let wait = 0; wait < 20 && !free; wait += 1) {
      free = await portIsFree(port);
      if (!free) await sleep(500);
    }
    if (!free) throw new Error(`port ${port} is already in use; not touching whoever holds it`);
  }
  const stamp = new Date().toISOString().replace(/[-:T]/g, '').slice(0, 14);
  const dir = dataDir ?? path.join(SUITE_TMP, 'data', `${name}-${stamp}-${appPort}`);
  fs.mkdirSync(path.join(SUITE_TMP, 'logs'), { recursive: true });
  const logFile = path.join(SUITE_TMP, 'logs', `scene-${name}-${stamp}-${appPort}.log`);
  const logFd = fs.openSync(logFile, 'a');
  const childEnv = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^OMCPA_/i.test(key)));
  // The application binary under test can be overridden for an incremental re-test
  // (e.g. OMCPA_BROWSER_BINARY=tmp/omc-lending-<sha>.exe); every other OMCPA_* the
  // caller may have set is dropped above and only the per-scene `env` reaches the app.
  if (process.env.OMCPA_BROWSER_BINARY) childEnv.OMCPA_BROWSER_BINARY = process.env.OMCPA_BROWSER_BINARY;
  Object.assign(childEnv, {
    OMC_LENDING_FIXTURE: fixture,
    OMC_LENDING_DATA_DIR: dir,
    OMC_LENDING_APP_PORT: String(appPort),
    OMC_LENDING_CPA_PORT: String(cpaPort),
    OMC_LENDING_CONTROL_PORT: String(ctlPort),
    OMCPA_LENDING_LOOP_INTERVAL: loopInterval,
    OMCPA_LENDING_POOL_INTERVAL: poolInterval,
    // The request timeout is deliberately not set here: a short one is only what the
    // uncertain-result cases need, and on a loaded machine it would turn ordinary
    // slowness into timeouts. Cases that need it pass OMCPA_REQUEST_TIMEOUT in `env`.
    ...env,
  });
  for (const [key, value] of Object.entries(childEnv)) if (value === undefined || value === null) delete childEnv[key];
  const child = spawn(process.execPath, [ENV_SCRIPT], { cwd: ROOT, env: childEnv, windowsHide: true, stdio: ['ignore', logFd, logFd] });
  const scene = {
    name,
    fixture,
    ports,
    dir,
    logFile,
    nodePid: child.pid,
    appURL: `http://127.0.0.1:${appPort}/omc`,
    cpaURL: `http://127.0.0.1:${cpaPort}`,
    ctlURL: `http://127.0.0.1:${ctlPort}`,
    cookie: '',
    startedAtMs: Date.now(),
    stopped: false,
  };
  scene.ctl = createLendingControl({ baseURL: scene.ctlURL });
  scene.cpa = createFakeCpaClient({ baseURL: scene.cpaURL });
  child.on('exit', (code) => { scene.exitCode = code; });
  try {
    await waitUntil(async () => {
      if (scene.exitCode != null) throw new Error(`environment script exited early (code ${scene.exitCode}); see ${logFile}`);
      const response = await fetch(`${scene.ctlURL}/status`, { signal: AbortSignal.timeout(2000) }).catch(() => null);
      return response?.ok;
    }, { timeout: 120_000, every: 700, label: `scene ${name} ready` });
    await login(scene);
    if (enable) await setEnabled(scene, true);
  } catch (error) {
    await stopScene(scene);
    throw error;
  }
  scene.stop = () => stopScene(scene);
  scene.api = (method, p, body, options) => api(scene, method, p, body, options);
  return scene;
}

export async function stopScene(scene) {
  if (scene.stopped) return;
  scene.stopped = true;
  const statePath = path.join(ROOT, 'tmp', `lending-experience-env-${scene.ports[0]}.json`);
  let appPid;
  try { appPid = JSON.parse(fs.readFileSync(statePath, 'utf8')).appPid; } catch { /* no state file */ }
  await killTree(scene.nodePid);
  if (appPid) await killTree(appPid);
  await sleep(300);
}

export async function login(scene) {
  const response = await fetch(`${scene.appURL}/api/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ password: PASSWORD }),
  });
  if (response.status !== 200) throw new Error(`login returned ${response.status}`);
  scene.cookie = (response.headers.getSetCookie?.() ?? []).map((entry) => entry.split(';')[0]).join('; ');
  return scene.cookie;
}

/** Console API call under /api/v1 with the session cookie and the same-origin header writes need. */
export async function api(scene, method, p, body, { retryLogin = true, rawBody } = {}) {
  const send = async () => {
    const headers = { Cookie: scene.cookie };
    if (method !== 'GET') headers.Origin = `http://127.0.0.1:${scene.ports[0]}`;
    const init = { method, headers, signal: AbortSignal.timeout(60_000) };
    if (rawBody !== undefined) { init.body = rawBody; headers['Content-Type'] = 'application/json'; }
    else if (body !== undefined) { init.body = JSON.stringify(body); headers['Content-Type'] = 'application/json'; }
    return readJsonResponse(await fetch(`${scene.appURL}/api/v1${p}`, init));
  };
  let result = await send();
  if (result.status === 401 && retryLogin) {
    await login(scene);
    result = await send();
  }
  return result;
}

// ---- domain helpers -------------------------------------------------------

export const setEnabled = async (scene, enabled) => {
  const result = await api(scene, 'PUT', '/management/quota/lending/settings', { enabled });
  if (result.status !== 200) throw new Error(`settings PUT returned ${result.status}: ${result.text}`);
  return result.body;
};
export const getSettings = (scene) => api(scene, 'GET', '/management/quota/lending/settings');
export const getQuota = async (scene) => (await api(scene, 'GET', '/management/quota')).body;
export const getLending = async (scene) => (await getQuota(scene)).lending;
export const getManaged = async (scene) => (await api(scene, 'GET', '/management/quota/lending/managed')).body;
export const managedOf = async (scene, provider = 'codex') => (await getManaged(scene)).providers?.find((entry) => entry.provider === provider);
export const getAdjustments = (scene, query = '') => api(scene, 'GET', `/management/quota/lending/adjustments${query}`);
/** Every credential the scene's pools (and unpooled list) know about, cached per scene. */
export async function authIndexesOf(scene) {
  if (scene.authIndexes) return scene.authIndexes;
  const lending = await getLending(scene);
  const found = new Set();
  for (const pool of lending?.pools ?? []) for (const card of pool.cards ?? []) found.add(card.auth_index);
  for (const entry of lending?.unpooled ?? []) if (entry.auth_index) found.add(entry.auth_index);
  scene.authIndexes = [...found].filter(Boolean);
  return scene.authIndexes;
}
/** A new reading of every card: the application needs the indexes named, an empty body is a 400. */
export const refreshAll = async (scene) => api(scene, 'POST', '/management/quota/refresh', { auth_indexes: await authIndexesOf(scene) });
export const refreshOne = (scene, authIndex) => api(scene, 'POST', '/management/quota/refresh', { auth_index: authIndex });
export const pauseProvider = (scene, provider) => api(scene, 'POST', `/management/quota/lending/managed/providers/${provider}/pause`);
export const resumeProvider = (scene, provider) => api(scene, 'POST', `/management/quota/lending/managed/providers/${provider}/resume`);
export const exitProvider = (scene, provider) => api(scene, 'DELETE', `/management/quota/lending/managed/providers/${provider}`);
export const pauseAll = (scene) => api(scene, 'POST', '/management/quota/lending/managed/pause-all');
export const getAudit = (scene, query = '?limit=200') => api(scene, 'GET', `/management/audit/events${query}`);

/** The cards a join confirm sheet lists: every needs-change, editable card under the provider. */
export function joinCardsOf(lending, provider) {
  return (lending?.pools ?? []).filter((pool) => pool.provider === provider).flatMap((pool) => pool.cards
    .filter((card) => card.role === 'suggested' && card.needs_change === true && card.can_edit_priority && card.suggested_priority !== undefined)
    .map((card) => ({
      pool_id: pool.pool_id ?? pool.id,
      auth_index: card.auth_index,
      name: card.name,
      current_priority: card.priority_known ? (card.priority ?? null) : null,
      target_priority: card.suggested_priority,
    })));
}

export const joinProvider = async (scene, provider, cards) => {
  const body = cards === undefined ? { cards: joinCardsOf(await getLending(scene), provider) } : { cards };
  return api(scene, 'POST', `/management/quota/lending/managed/providers/${provider}`, body);
};

/** Priorities as the fake CPA's own credential list reads back (never the fixture's memory). */
export async function priorities(scene) {
  const files = await scene.cpa.credentials();
  return Object.fromEntries(files.map((file) => [file.name, file.priority]));
}
export const writeLog = async (scene) => writeBodies(await scene.ctl.requests());
export const patchCount = async (scene) => (await writeLog(scene)).length;

/**
 * What the application stored about the managed loop, read straight from the
 * scene's SQLite file (read-only; the application keeps it open in WAL mode).
 * It is evidence for batches the console API only shows in part: a retry that the
 * engine skipped leaves a batch row but no adjustment row.
 */
export async function dbEvidence(scene) {
  const { DatabaseSync } = await import('node:sqlite');
  const db = new DatabaseSync(path.join(scene.dir, 'oh-my-cpa.db'), { readOnly: true });
  try {
    const time = (ms) => (ms ? new Date(ms).toISOString().slice(11, 23) : '-');
    const batches = db.prepare('select id,source,result,reason_code,requested_count,applied_count,failed_count,skipped_count,not_attempted_count,created_at_ms from quota_lending_write_batches order by created_at_ms').all()
      .map((r) => `${time(r.created_at_ms)} ${r.id.slice(0, 8)} ${r.source} ${r.result}/${r.reason_code || '-'} req=${r.requested_count} ok=${r.applied_count} fail=${r.failed_count} skip=${r.skipped_count} na=${r.not_attempted_count}`);
    const adjustments = db.prepare('select id,batch_id,source,name,old_priority,new_priority,result,error_code from quota_lending_adjustments order by id').all()
      .map((r) => `#${r.id} ${r.batch_id.slice(0, 8)} ${r.source} ${r.name} ${r.old_priority}->${r.new_priority} ${r.result}${r.error_code ? `/${r.error_code}` : ''}`);
    const proposals = db.prepare('select pool_id,cards_json,confirmed from quota_lending_managed_proposals').all()
      .map((r) => `${r.pool_id} confirmed=${r.confirmed} ${r.cards_json}`);
    const baseline = db.prepare('select name,priority,source from quota_lending_priority_baseline order by name').all()
      .map((r) => `${r.name}=${r.priority}(${r.source})`);
    return { batches, adjustments, proposals, baseline };
  } finally {
    db.close();
  }
}

export async function cardIndexes(scene, provider = 'codex') {
  const lending = await getLending(scene);
  const map = {};
  for (const pool of lending.pools.filter((entry) => entry.provider === provider)) {
    for (const card of pool.cards) map[card.name] = card.auth_index;
  }
  return map;
}

/**
 * Flow F of the cases (9.1): flip the order of managedFlip. Steps are exposed one
 * by one so a case can stop after any of them.
 */
export const flow = {
  /** Step 1: join with the configure-first batch, then wait out the pool interval. */
  async join(scene, { waitPool = true } = {}) {
    const joined = await joinProvider(scene, 'codex');
    if (joined.status !== 200) throw new Error(`join returned ${joined.status}: ${joined.text}`);
    if (waitPool) await sleep(63_000);
    return joined;
  },
  /** Step 2 and 3: pass a's refill instant and take the first new reading. */
  async firstReading(scene, advanceMs = 1.5 * DAY + MINUTE) {
    await scene.ctl.advanceClock(advanceMs);
    return refreshAll(scene);
  },
  /** Step 5: the second reading that confirms the flip. */
  secondReading: (scene) => refreshAll(scene),
};

// ---- case recording --------------------------------------------------------

export function createRecorder(id, title, layer) {
  const checks = [];
  const notes = [];
  const started = new Date().toISOString();
  const rec = {
    id,
    title,
    layer,
    checks,
    notes,
    ok(name, detail = '') { checks.push({ name, ok: true, detail: String(detail) }); console.log(`  PASS ${id} ${name}${detail ? ` - ${String(detail).slice(0, 200)}` : ''}`); },
    fail(name, detail = '') { checks.push({ name, ok: false, detail: String(detail) }); console.log(`  FAIL ${id} ${name}${detail ? ` - ${String(detail).slice(0, 400)}` : ''}`); },
    check(name, condition, detail = '') { return condition ? rec.ok(name, detail) : rec.fail(name, detail); },
    equal(name, actual, expected) {
      const same = JSON.stringify(actual) === JSON.stringify(expected);
      return same ? rec.ok(name, JSON.stringify(actual)) : rec.fail(name, `expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
    },
    note(text) { notes.push(String(text)); console.log(`  NOTE ${id} ${String(text).slice(0, 300)}`); },
    verdict() {
      if (checks.length === 0) return 'untested';
      return checks.every((entry) => entry.ok) ? 'pass' : 'fail';
    },
    save() {
      fs.mkdirSync(path.join(SUITE_TMP, 'results'), { recursive: true });
      const out = { id, title, layer, verdict: rec.verdict(), started, finished: new Date().toISOString(), checks, notes };
      fs.writeFileSync(path.join(SUITE_TMP, 'results', `${id}.json`), JSON.stringify(out, null, 2));
      return out;
    },
  };
  return rec;
}

/** Runs a case body, always saving a result and stopping the scenes the body registered. */
export async function runCase(def, lane) {
  const rec = createRecorder(def.id, def.title, def.layer);
  const scenes = [];
  const subs = [];
  const ctx = {
    lane,
    rec,
    async scene(options) {
      const scene = await startScene({ ports: lane, ...options });
      scenes.push(scene);
      return scene;
    },
    // One scenario can answer several case ids; each gets its own saved verdict.
    sub(id, title, layer) {
      const sub = createRecorder(id, title, layer ?? def.layer);
      subs.push(sub);
      return sub;
    },
  };
  console.log(`\n== ${def.id} ${def.title}`);
  try {
    await def.run(ctx, rec);
  } catch (error) {
    rec.fail('case aborted', error?.stack ?? String(error));
  } finally {
    for (const scene of scenes) await stopScene(scene).catch(() => {});
  }
  const saved = rec.save();
  saved.subs = subs.map((sub) => sub.save());
  return saved;
}

export { expectNoWrites, expectOnlyPriorityFields, expectPriority, expectWriteCount, expectWrites, writeBodies, createFakeCpaClient, createLendingControl };
