// R2 · R-1 (uncertain classification) and R-2/R-3 (revert of skipped / unknown-only batches).
// Final binary tmp/omc-lending-r2.exe (58cda758), fake CPA only, ports 18831-18839.
// Run: OMCPA_BROWSER_BINARY=tmp/omc-lending-r2.exe node <this file>
import { withEnv, waitFor, sleep } from './env.mjs';
import { poolBody } from './lib.mjs';

const POOL = 'codex:pro';
const ENV3 = { OMCPA_REQUEST_TIMEOUT: '3s', OMCPA_LENDING_BATCH_TIMEOUT: '2m' };
const NAMES = { b: 'codex-demo-b.json', c: 'codex-demo-c.json', d: 'codex-demo-d.json' };
const short = (name) => String(name ?? '').replace('codex-demo-', '').replace('.json', '');
const results = [];
const record = (id, label, ok, detail = '') => {
  results.push({ id, label, ok: Boolean(ok), detail: ok ? '' : String(detail).slice(0, 400) });
  console.log(`  ${ok ? 'PASS' : 'FAIL'} [${id}] ${label}${ok ? '' : ` — ${String(detail).slice(0, 400)}`}`);
};

async function manualApply(env, names) {
  const pool = await env.pool(POOL);
  const cards = names.map((name) => {
    const card = pool.cards.find((entry) => entry.name === NAMES[name] || entry.name === name);
    return { auth_index: card.auth_index, name: card.name, current_priority: card.priority ?? 0, target_priority: card.suggested_priority };
  });
  return cards;
}

// ---- R-1: a write whose response is lost must be "unknown", not "refused".
async function r1(label, rule, nth) {
  await withEnv({ fixture: 'managedBatch', name: `r2-r1-${label}`, enableSwitch: true, env: ENV3 }, async (env) => {
    const pool = await env.pool(POOL);
    const [card] = pool.cards.filter((entry) => entry.needs_change && entry.can_edit_priority && entry.suggested_priority != null);
    await env.control.resetWriteCounters();
    await env.control.addWriteRule({ nth, ...rule });
    const since = env.mark();
    const started = Date.now();
    const response = await env.api('POST', env.paths.apply, {
      pool_id: POOL,
      cards: [{ auth_index: card.auth_index, name: card.name, current_priority: card.priority ?? 0, target_priority: card.suggested_priority }],
    }, { timeoutMs: 200_000 });
    const elapsed = Date.now() - started;
    const body = response.json ?? {};
    const dealt = (body.cards ?? []).find((entry) => entry.name === card.name) ?? {};
    console.log(`  [R-1 ${label}] HTTP ${response.status} ${elapsed}ms result=${body.result} card=${dealt.status}/${dealt.error_code} text=${JSON.stringify(dealt.message ?? '').slice(0, 120)}`);
    record('R-1', `${label}: HTTP 200`, response.status === 200, `${response.status} ${response.text?.slice(0, 200)}`);
    record('R-1', `${label}: card status unknown`, dealt.status === 'unknown', `status=${dealt.status} code=${dealt.error_code}`);
    record('R-1', `${label}: not cpa_rejected`, dealt.error_code !== 'cpa_rejected', `code=${dealt.error_code}`);
    record('R-1', `${label}: batch not success`, body.result !== 'success', `result=${body.result}`);
    const patches = since().filter((entry) => entry.method === 'PATCH');
    record('R-1', `${label}: exactly one PATCH attempt`, patches.length === 1, `count=${patches.length}`);
    // the uncertain card must be recorded as uncertain so a revert can find it
    const adjustments = (await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? [];
    console.log(`  [R-1 ${label}] adjustments rows: ${JSON.stringify(adjustments.map((entry) => ({ id: entry.id ?? entry.batch_id ?? '-', status: entry.status, cards: (entry.cards ?? []).map((c) => [c.name, c.status]) }))).slice(0, 400)}`);
    const row = adjustments.find((entry) => (entry.cards ?? []).some((c) => c.name === card.name));
    const dealtRow = row?.cards?.find((c) => c.name === card.name);
    console.log(`  [R-1 ${label}] adjustment: batch=${row?.id ?? '-'} status=${row?.status ?? '-'} card=${JSON.stringify(dealtRow ?? null).slice(0, 200)}`);
    record('R-1', `${label}: card recorded as uncertain (not an applied snapshot)`, !dealtRow || dealtRow.status !== 'applied' || dealtRow.new_priority == null, `card=${JSON.stringify(dealtRow ?? null).slice(0, 160)}`);
    if (label === 'hang') {
      const landed = await waitFor(async () => ((await env.priorities())[card.name] === card.suggested_priority ? true : null), { timeoutMs: 60_000, intervalMs: 500, label: 'late write' }).catch(() => false);
      record('R-1', 'hang: the late write did land (uncertainty is real)', landed, 'priority never reached the target');
    }
    return { card, body, dealt };
  });
}

// ---- R-2: a skipped row in the revert sheet keeps its current number.
// ---- R-3: a batch where nothing was written but a card is unknown still offers revert.
async function r2r3() {
  await withEnv({ fixture: 'managedBatch', name: 'r2-r2r3', enableSwitch: true, env: ENV3 }, async (env) => {
    const pool = await env.pool(POOL);
    const cards = pool.cards.filter((entry) => entry.suggested_priority != null).slice(0, 2);
    // first card writes, second is refused; then the user changes the first card
    await env.control.addWriteRule({ nth: 2, respond: { status: 422 } });
    const response = await env.api('POST', env.paths.apply, {
      pool_id: POOL,
      cards: cards.map((card) => ({ auth_index: card.auth_index, name: card.name, current_priority: card.priority ?? 0, target_priority: card.suggested_priority })),
    });
    const body = response.json ?? {};
    console.log(`  [R-2 pre] HTTP ${response.status} result=${body.result} batch=${body.batch_id} cards=${JSON.stringify((body.cards ?? []).map((c) => [short(c.name), c.status, c.old_priority, c.new_priority]))}`);
    const batchId = body.batch_id;
    const written = (body.cards ?? []).find((entry) => entry.status === 'applied' || entry.status === 'already_applied');
    if (!written) { record('R-2', 'precondition: one card written', false, JSON.stringify(body).slice(0, 300)); return; }
    // change the written card behind the batch's back, then ask for the revert preview
    const current = (await env.priorities())[written.name];
    await env.control.setPriority(written.name, current + 5);
    const preview = await env.api('GET', env.paths.revert(batchId));
    const sheet = preview.json ?? {};
    console.log(`  [R-2 preview] HTTP ${preview.status} ${JSON.stringify(sheet).slice(0, 600)}`);
    const rows = sheet.cards ?? sheet.items ?? [];
    const changedRow = rows.find((row) => row.name === written.name || row.auth_index === written.auth_index);
    const text = JSON.stringify(changedRow ?? sheet);
    record('R-2', 'preview shows the current (changed) number, not "—"', /[0-9]/.test(text.replace(/"auth_index":"[^"]*"/g, '')) && !/被改成了\s*—/.test(text), text.slice(0, 300));
    record('R-2', 'preview does not claim it will overwrite the changed card', !/overwrite/i.test(text) || changedRow?.action !== 'revert', text.slice(0, 300));
  });
}

// ---- R-3: unknown-only batch (nothing written) still offers a revert entry.
async function r3() {
  await withEnv({ fixture: 'managedBatch', name: 'r2-r3', enableSwitch: true, env: ENV3 }, async (env) => {
    const pool = await env.pool(POOL);
    const [card] = pool.cards.filter((entry) => entry.needs_change && entry.can_edit_priority && entry.suggested_priority != null);
    await env.control.addWriteRule({ nth: 1, hang: true });
    const response = await env.api('POST', env.paths.apply, {
      pool_id: POOL,
      cards: [{ auth_index: card.auth_index, name: card.name, current_priority: card.priority ?? 0, target_priority: card.suggested_priority }],
    }, { timeoutMs: 200_000 });
    const body = response.json ?? {};
    console.log(`  [R-3 apply] HTTP ${response.status} result=${body.result} batch=${body.batch_id} revert=${JSON.stringify(body.revert ?? null)} counts=${JSON.stringify(body.counts ?? null)}`);
    record('R-3', 'unknown-only apply answers 200', response.status === 200, response.status);
    record('R-3', 'nothing written (applied=0)', (body.counts?.applied ?? 0) === 0, JSON.stringify(body.counts));
    record('R-3', 'apply response carries a revert entry', body.revert != null || body.revert_available === true, `revert=${JSON.stringify(body.revert ?? null)} available=${body.revert_available}`);
    const preview = await env.api('GET', env.paths.revert(body.batch_id));
    console.log(`  [R-3 preview] HTTP ${preview.status} ${JSON.stringify(preview.json ?? preview.text).slice(0, 400)}`);
    record('R-3', 'revert preview reachable for an unknown-only batch', preview.status === 200, `${preview.status} ${preview.text?.slice(0, 200)}`);
  });
}

await r1('hang', { delayMs: 8000 }, 1);
await r1('5xx', { respond: { status: 502 } }, 1);
await r2r3();
await r3();
const failed = results.filter((entry) => !entry.ok);
console.log(failed.length ? `FAILED ${failed.length}/${results.length}` : `ALL PASS ${results.length}`);
process.exitCode = failed.length ? 1 : 0;
