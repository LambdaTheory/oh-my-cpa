// Shared primitives for the managed-lending cases: the "flow F" of the cases
// (9.1), tick-based observation, and the status-bar read through the browser.

import * as L from './lib.mjs';
import * as B from './browser.mjs';

export const A = 'codex-demo-a.json';
export const BN = 'codex-demo-b.json';
export const TICK_MS = 5000;
const ticks = (n) => n * TICK_MS + 1000;

export const patchTotal = (scene) => L.patchCount(scene);

/** Joins codex on a managedFlip scene (configure-first a 0 -> -10) and returns the write count after it. */
export async function joinFlip(scene, rec, { provider = 'codex', expectWrites = 1 } = {}) {
  const joined = await L.joinProvider(scene, provider);
  rec.check('join returns 200', joined.status === 200, `${joined.status} ${joined.status === 200 ? '' : joined.text}`);
  const tJoin = Date.now();
  const w0 = await L.patchCount(scene);
  rec.check(`configure-first wrote ${expectWrites} card(s)`, w0 === expectWrites, `writes=${w0}`);
  return { joined, tJoin, w0 };
}

/** Waits until at least `ms` of real time have passed since `since`, so the pool interval is not what gates a write. */
export async function waitSince(since, ms = 70_000) {
  const left = since + ms - Date.now();
  if (left > 0) await L.sleep(left);
}

/** Flow F steps 2-3: pass a's refill instant and take the first new reading. */
export async function firstReading(scene, rec, advanceMs = 1.5 * L.DAY + L.MINUTE) {
  await scene.ctl.advanceClock(advanceMs);
  const reading = await L.refreshAll(scene);
  rec.check('first new reading accepted', reading.status === 200, `${reading.status}`);
  return reading;
}

/** Proves nothing was written for `n` ticks beyond the count `w0`. */
export async function expectQuiet(scene, rec, w0, n, label) {
  const samples = await L.observe(ticks(n), async () => (await L.patchCount(scene)) - w0);
  rec.check(`${label}: no PATCH for ${n} ticks`, samples.every((count) => count === 0), `samples=${JSON.stringify([...new Set(samples)])}`);
}

/** Waits for the loop's writes after the second reading. */
export async function waitForWrites(scene, count, { timeout = 45_000, label = 'loop writes' } = {}) {
  return L.waitUntil(async () => (await L.patchCount(scene)) >= count, { timeout, every: 500, label });
}

export async function stateOf(scene, provider = 'codex') {
  const state = await L.managedOf(scene, provider);
  return state;
}

export const brief = (state) => state
  ? `${state.state}/${state.reason_code || '-'}${state.reason_values && Object.keys(state.reason_values).length ? ` ${JSON.stringify(state.reason_values)}` : ''}`
  : 'not_managed';

/** The status bar as the operator reads it, through the real page. */
export async function readBar(ctx, scene, { provider = 'codex', lang = 'zh', shot } = {}) {
  const edge = await ctx.edge();
  const opened = await B.openPage(edge, scene, { lang, waitFor: '[data-lending-pool]' });
  try {
    await opened.page.locator(`[data-lending-managed-bar][data-lending-managed-provider="${provider}"]`).first()
      .waitFor({ timeout: 20_000 }).catch(() => {});
    const bar = await B.statusBar(opened.page, provider);
    if (shot) await B.shoot(opened.page, shot.id, shot.name);
    return { bar, errors: opened.errors };
  } finally {
    await opened.close();
  }
}

/** Lazily launched, shared by every case body that needs a page. */
export function attachEdge(ctx) {
  let edgePromise;
  ctx.edge = () => {
    edgePromise ??= B.launchEdge();
    return edgePromise;
  };
  ctx.closeEdge = async () => {
    if (!edgePromise) return;
    const edge = await edgePromise.catch(() => null);
    await edge?.close().catch(() => {});
  };
}

export const titleOf = (entry) => entry.title ?? '';
