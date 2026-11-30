// R2 · AC-43 end to end on the final binary (58cda758 / source 739f0b44).
//
// Why this can finish quickly without pretending it is the default setup:
//  - OMCPA_LENDING_POOL_INTERVAL=1m is the shortest value the config accepts (range 1m..24h);
//    the default is 1h. Every wait below is labelled with the value actually used.
//  - "the same result still holds on the next reading" is readingsAdvanced(): a strictly
//    newer reading confirms the proposal, so no full hour is needed for that half either.
//
// Scenario: managedRefillSoon. Join writes a (0 -> -10). Then the fake CPA clock moves 3h so
// a's window refills; the board flips: a (later reset) leads with suggestion 0 and b is one
// rung lower at -10. Both cards now need a change, which is the exchange shape.
import { startEnv, sleep } from './env.mjs';
import { DatabaseSync } from 'node:sqlite';
import fs from 'node:fs';
import path from 'node:path';

const POOL = 'codex:pro';
const A = 'codex-demo-a.json';
const B = 'codex-demo-b.json';
const ENV = {
  OMCPA_REQUEST_TIMEOUT: '3s',
  OMCPA_LENDING_LOOP_INTERVAL: '5s',
  OMCPA_LENDING_POOL_INTERVAL: '1m',
  OMCPA_LENDING_WRITE_RETRY: '1',
};
const results = [];
const record = (label, ok, detail = '') => {
  results.push({ label, ok: Boolean(ok), detail: ok ? '' : String(detail).slice(0, 600) });
  console.log(`  ${ok ? 'PASS' : 'FAIL'} ${label}${ok ? '' : ` — ${String(detail).slice(0, 600)}`}`);
};

const managedOf = async (env) => (await env.api('GET', env.paths.managed)).json?.providers?.find((entry) => entry.provider === 'codex') ?? {};
const patchCount = async (env) => (((await env.control.requests()) ?? []).filter((entry) => entry.method === 'PATCH')).length;
const patchNames = async (env) => (((await env.control.requests()) ?? []).filter((entry) => entry.method === 'PATCH')).map((entry) => {
  try { return JSON.parse(entry.body).name; } catch { return entry.body; }
});
const outboxCount = (dir) => {
  const file = path.join(dir, 'oh-my-cpa.db');
  if (!fs.existsSync(file)) return 'no-db';
  try {
    const db = new DatabaseSync(file, { readOnly: true });
    const row = db.prepare('SELECT COUNT(*) AS n FROM feishu_notifications').get();
    db.close();
    return row?.n ?? 0;
  } catch (error) {
    return `unreadable: ${error.message}`;
  }
};

// The loop calls the Feishu receiver for every state change. With Feishu not configured the
// receiver drops the event and logs one line per event, so the line is the evidence that the
// loop emitted the event; delivery is not in this slice's scope.
const notifySkipped = (logPath, kind) => {
  try {
    const text = fs.readFileSync(logPath, 'utf8');
    return text.split('\n').filter((line) => line.includes('feishu lending notification skipped') && line.includes(`"kind":"${kind}"`)).length;
  } catch { return 'no-log'; }
};


// Poll a predicate while nudging the fake CPA clock forward a little on every round. The
// nudge keeps the readings inside their freshness window and gives the next loop pass a
// strictly newer observed_at (readingsAdvanced) without any real waiting.
const pollWithClock = async (env, predicate, { timeoutMs = 240_000, intervalMs = 7000, stepMs = 60_000 } = {}) => {
  const deadline = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < deadline) {
    last = await predicate();
    if (last?.done) return last;
    await env.control.advanceClock(stepMs);
    await env.refresh();
    await sleep(intervalMs);
  }
  return { ...(last ?? {}), timedOut: true };
};

// Join, install the rules, flip the board with the fake clock. Everything after that is
// driven by the case's own wait loop: each round refreshes the readings (a newer reading is
// what readingsAdvanced() needs) and lets the loop take one pass.
async function prepare(name, rules) {
  // startEnv, not withEnv: the caller keeps the environment alive across its own assertions.
  const env = await startEnv({ fixture: 'managedRefillSoon', name, enableSwitch: true, env: ENV });
  try {
    const join = await env.api('POST', env.paths.provider('codex'), { cards: [] });
    record(`${name}: join answers 200`, join.status === 200, `${join.status} ${join.text}`);
    record(`${name}: join leaves the provider running`, join.json?.managed?.state === 'running', JSON.stringify(join.json?.managed ?? {}));
    record(`${name}: the join wrote one card`, join.json?.managed?.last_adjustment?.cards?.length === 1, JSON.stringify(join.json?.managed?.last_adjustment ?? null).slice(0, 300));
    await sleep(1500); // let the join's own write finish being recorded
    // Rules match the write counter as counted from here: the join's write is #1.
    await env.control.resetWriteCounters();
    for (const rule of rules) await env.control.addWriteRule(rule);
    const before = await patchCount(env);
    await env.control.advanceClock(3 * 3600_000);
    await env.refresh();
    const pool = await env.pool(POOL);
    const needs = (pool?.cards ?? []).filter((card) => card.needs_change).map((card) => `${card.name}:${card.priority}->${card.suggested_priority}`);
    console.log(`  [${name}] board after flip: ${JSON.stringify(needs)}`);
    record(`${name}: the flip gives the loop two cards to move`, needs.length === 2, JSON.stringify(needs));
    return { env, before, joinedAt: Date.now() };
  } catch (error) {
    await env.stop().catch(() => {});
    throw error;
  }
}

// Drive the loop: each round lets it take one pass, then hands it a newer reading.
const driveLoop = async (env, { before, joinedAt, until, timeoutMs = 300_000 }) => {
  const out = await pollWithClock(env, async () => {
    const managed = await managedOf(env);
    const patches = await patchCount(env);
    return { done: until({ managed, patches, before }), managed, patches, waited: Date.now() - joinedAt };
  }, { timeoutMs });
  return out;
};

// --- Case 1: the first loop write is refused once; the retry really writes it.
async function case1() {
  console.log('\n[1] one temporary refusal, retry applied, provider keeps running');
  const { env, before, joinedAt } = await prepare('ac43-e2e-1', [{ nth: 1, respond: { status: 422 } }]);
  try {
    const outcome = await driveLoop(env, {
      before, joinedAt,
      until: ({ managed, patches, before: base }) => patches >= base + 3 && managed.state === 'running',
    });
    const waited = outcome.waited;
    const names = await patchNames(env);
    console.log(`  [1] state=${outcome.managed.state}/${outcome.managed.reason_code} patches=${names.length} waited=${waited}ms`);
    console.log(`  [1] PATCH order: ${JSON.stringify(names)}`);
    const attempts = names.slice(before);
    record('1: three attempts after the refusal', attempts.length === 3, JSON.stringify(attempts));
    record('1: first attempt is b, the retry is b again', attempts[0] === B && attempts[1] === B, JSON.stringify(attempts));
    const retried = await env.api('GET', `${env.paths.adjustments}?limit=20`);
    const bRows = (retried.json?.items ?? []).flatMap((entry) => (entry.cards ?? []).filter((card) => card.name === B).map((card) => card.status));
    const recordCards = outcome.managed.last_adjustment?.cards ?? [];
    console.log(`  [1] recorded statuses for b: ${JSON.stringify(bRows)}; last automatic adjustment cards: ${JSON.stringify(recordCards.map((card) => [card.name, card.new_priority]))}`);
    record('1: b is recorded as written by the retry',
      bRows.includes('applied') || recordCards.some((card) => card.name === B && card.new_priority === -10),
      JSON.stringify({ bRows, recordCards }));
    record('1: provider stays in the managed loop (running), not paused',
      outcome.managed.state === 'running' && outcome.managed.state !== 'paused' && outcome.managed.state !== 'failed',
      JSON.stringify(outcome.managed).slice(0, 400));
    record('1: the loop reported an automatic adjustment that includes b',
      outcome.managed.last_adjustment?.source === 'auto' && (outcome.managed.last_adjustment?.cards ?? []).some((card) => card.name === B),
      JSON.stringify(outcome.managed.last_adjustment ?? null).slice(0, 400));
    const priorities = await env.priorities();
    record('1: both cards end on their targets', priorities[A] === 0 && priorities[B] === -10, JSON.stringify(priorities));
    await sleep(12_000);
    const settled = await managedOf(env);
    record('1: no late pause after the successful retry', settled.state === 'running', JSON.stringify(settled).slice(0, 300));
    record('1: no failure notification was emitted', notifySkipped(env.logPath, 'failed') === 0, `skipped-lines=${notifySkipped(env.logPath, 'failed')}`);
    console.log(`  [1] waited ${(waited / 1000).toFixed(1)}s at POOL_INTERVAL=1m`);
  } finally {
    await env.stop();
  }
}

// --- Case 2: both attempts are refused -> keep the failure, pause, numbers unchanged.
async function case2() {
  console.log('\n[2] two real refusals, original failure kept, provider pauses');
  const { env, before, joinedAt } = await prepare('ac43-e2e-2', [
    { nth: 1, respond: { status: 422 } },
    { nth: 2, respond: { status: 422 } },
  ]);
  try {
    const outcome = await driveLoop(env, {
      before, joinedAt,
      until: ({ managed }) => managed.state === 'failed',
    });
    const waited = outcome.waited;
    const names = await patchNames(env);
    console.log(`  [2] state=${outcome.managed.state}/${outcome.managed.reason_code} values=${JSON.stringify(outcome.managed.reason_values)} waited=${waited}ms`);
    console.log(`  [2] PATCH order: ${JSON.stringify(names)}`);
    record('2: paused as failed with the write-failed reason', outcome.managed.state === 'failed' && outcome.managed.reason_code === 'write_failed', JSON.stringify(outcome.managed).slice(0, 400));
    record('2: the original refusal is the carried code', outcome.managed.reason_values?.error_code === 'refused', JSON.stringify(outcome.managed.reason_values));
    record('2: the failing card is named', outcome.managed.reason_values?.card_name === B, JSON.stringify(outcome.managed.reason_values));
    const priorities = await env.priorities();
    record('2: neither number moved (a -10, b 0)', priorities[A] === -10 && priorities[B] === 0, JSON.stringify(priorities));
    record('2: exactly two attempts, both on b', names.length === before + 2 && names.slice(before).join(',') === `${B},${B}`, JSON.stringify(names.slice(before)));
    const emitted = notifySkipped(env.logPath, 'failed');
    record('2: the loop emitted a failure notification event', emitted >= 1, `skipped-lines=${emitted}`);
    record('2: no outbox row (Feishu inactive), so nothing was delivered', outboxCount(env.dir) === 0 || outboxCount(env.dir) === 'no-db', `outbox=${outboxCount(env.dir)}`);
    await sleep(12_000);
    const patchesAfter = await patchCount(env);
    record('2: a failed provider is not retried again', patchesAfter === before + 2, `count=${patchesAfter}`);
    console.log(`  [2] waited ${(waited / 1000).toFixed(1)}s at POOL_INTERVAL=1m`);
  } finally {
    await env.stop();
  }
}

// --- Case 3: the exchange - the second card is refused once, then the recompute skips it.
async function case3() {
  console.log('\n[3] exchange: second card refused once, recompute skips it, must still fail');
  const { env, before, joinedAt } = await prepare('ac43-e2e-3', [{ nth: 2, respond: { status: 422 } }]);
  try {
    const outcome = await driveLoop(env, {
      before, joinedAt,
      until: ({ managed }) => managed.state === 'failed',
    });
    const waited = outcome.waited;
    const names = await patchNames(env);
    console.log(`  [3] state=${outcome.managed.state}/${outcome.managed.reason_code} values=${JSON.stringify(outcome.managed.reason_values)} waited=${waited}ms`);
    console.log(`  [3] PATCH order: ${JSON.stringify(names)}`);
    record('3: the retry did not write again (two attempts total)', names.length === before + 2, `count=${names.length}`);
    record('3: first write landed on b, the refusal hit a', names.slice(before).join(',') === `${B},${A}`, JSON.stringify(names.slice(before)));
    record('3: a skipped retry still pauses as failed', outcome.managed.state === 'failed' && outcome.managed.reason_code === 'write_failed', JSON.stringify(outcome.managed).slice(0, 400));
    record('3: the carried code is the original refusal, not the skip', outcome.managed.reason_values?.error_code === 'refused', JSON.stringify(outcome.managed.reason_values));
    record('3: the sentence names the card for manual handling', outcome.managed.reason_values?.card_name === A, JSON.stringify(outcome.managed.reason_values));
    const priorities = await env.priorities();
    record('3: the skipped card keeps its number', priorities[A] === -10, JSON.stringify(priorities));
    record('3: the written card keeps the value it reached', priorities[B] === -10, JSON.stringify(priorities));
    const rows = await env.api('GET', `${env.paths.adjustments}?limit=20`);
    const listed = (rows.json?.items ?? []).flatMap((entry) => (entry.cards ?? []).filter((card) => card.name === A).map((card) => [entry.status, card.status, card.error_code ?? '']));
    console.log(`  [3] recorded attempts for a: ${JSON.stringify(listed)}`);
    record('3: no recorded attempt reports a as applied', !listed.some((row) => row[1] === 'applied' || row[1] === 'already_applied'), JSON.stringify(listed));
    // Each Apply reads the roster twice (advice, then the live files before planning). Two
    // applies therefore leave at least four roster reads; a run that never retried would
    // leave two. This proves the retry really ran and wrote nothing.
    const rosterReads = (((await env.control.requests()) ?? []).filter((entry) => entry.method === 'GET' && String(entry.path).startsWith('/v8/management/credentials'))).length;
    record('3: a second apply really ran (>=4 roster reads)', rosterReads >= 4, `roster-reads=${rosterReads}`);
    const emitted = notifySkipped(env.logPath, 'failed');
    record('3: the loop emitted a failure notification event', emitted >= 1, `skipped-lines=${emitted}`);
    await sleep(12_000);
    const patchesAfter = await patchCount(env);
    record('3: no further automatic attempt after the failure', patchesAfter === before + 2, `count=${patchesAfter}`);
    console.log(`  [3] waited ${(waited / 1000).toFixed(1)}s at POOL_INTERVAL=1m`);
  } finally {
    await env.stop();
  }
}

// Run one case per process (a case takes ~90s at POOL_INTERVAL=1m): pass 1, 2 or 3.
const which = process.argv[2] ?? '';
if (!['1', '2', '3'].includes(which)) throw new Error('pass the case number: 1, 2 or 3');
if (which === '1') await case1();
if (which === '2') await case2();
if (which === '3') await case3();
const failed = results.filter((entry) => !entry.ok);
console.log(failed.length ? `\nFAILED ${failed.length}/${results.length}` : `\nALL PASS ${results.length}`);
process.exitCode = failed.length ? 1 : 0;
