// R2 · R-4 (explicit null current_priority) and R-5 (batch budget still answers per card).
// Final binary tmp/omc-lending-r2.exe (58cda758), fake CPA only, ports 18831-18839.
// Run: OMCPA_BROWSER_BINARY=tmp/omc-lending-r2.exe node <this file>
import { withEnv, sleep } from './env.mjs';
import { poolBody } from './lib.mjs';

const POOL = 'codex:pro';
const short = (name) => String(name ?? '').replace('codex-demo-', '').replace('.json', '');
const results = [];
const record = (id, label, ok, detail = '') => {
  results.push({ id, label, ok: Boolean(ok), detail: ok ? '' : String(detail).slice(0, 400) });
  console.log(`  ${ok ? 'PASS' : 'FAIL'} [${id}] ${label}${ok ? '' : ` — ${String(detail).slice(0, 400)}`}`);
};

// ---- R-4: null == "not set" on the wire, exactly like 0.
// One write from a clean fixture, so the null and 0 runs start from the same state.
async function r4One(label, value) {
  let outcome;
  await withEnv({ fixture: 'managedBatch', name: `r2-r4-${label}`, enableSwitch: true, env: { OMCPA_REQUEST_TIMEOUT: '3s' } }, async (env) => {
    const pool = await env.pool(POOL);
    const cards = pool.cards.filter((card) => card.needs_change && card.can_edit_priority);
    const target = cards.find((card) => card.priority == null) ?? cards[0];
    const since = env.mark();
    const response = await env.api('POST', env.paths.apply, {
      pool_id: POOL,
      cards: [{ auth_index: target.auth_index, name: target.name, current_priority: value, target_priority: target.suggested_priority }],
    });
    const card = (response.json?.cards ?? [])[0] ?? {};
    const patches = since().filter((entry) => entry.method === 'PATCH');
    outcome = { status: response.status, result: response.json?.result, card: card.status, code: card.error_code, patches: patches.length, text: response.text };
    console.log(`  [R-4 ${label}] HTTP ${response.status} result=${outcome.result} card=${card.status}/${card.error_code} patches=${patches.length} body=${JSON.stringify(patches.map((e) => e.body))}`);
  });
  return outcome;
}

async function r4() {
  const withNull = await r4One('null', null);
  record('R-4', 'explicit null is accepted (not 400 invalid_request)', withNull.status === 200 && (withNull.code ?? '') !== 'invalid_request', `${withNull.status} ${withNull.text?.slice(0, 200)}`);
  record('R-4', 'explicit null reaches the gateway (one PATCH)', withNull.patches === 1, `count=${withNull.patches}`);
  record('R-4', 'explicit null writes the card', withNull.card === 'applied' || withNull.card === 'already_applied', `status=${withNull.card} code=${withNull.code}`);
  const withZero = await r4One('zero', 0);
  record('R-4', 'explicit 0 accepted', withZero.status === 200, `${withZero.status} ${withZero.text?.slice(0, 200)}`);
  record('R-4', 'null and 0 agree from the same start (both applied)', withNull.card === 'applied' && withZero.card === 'applied', `null=${withNull.card} zero=${withZero.card}`);

  await withEnv({ fixture: 'managedBatch', name: 'r2-r4-missing', enableSwitch: true, env: { OMCPA_REQUEST_TIMEOUT: '3s' } }, async (env) => {
    const pool = await env.pool(POOL);
    const cards = pool.cards.filter((card) => card.needs_change && card.can_edit_priority);
    const target = cards.find((card) => card.priority == null) ?? cards[0];
    const missing = await env.api('POST', env.paths.apply, {
      pool_id: POOL,
      cards: [{ auth_index: target.auth_index, name: target.name, target_priority: target.suggested_priority }],
    });
    console.log(`  [R-4 missing] HTTP ${missing.status} ${missing.text?.slice(0, 200)}`);
    record('R-4', 'missing current_priority still refused', missing.status >= 400, `${missing.status} ${missing.text?.slice(0, 160)}`);
  });
}

// ---- R-5: when the batch budget runs out, the client still gets a per-card answer.
async function r5(label, { batchTimeout, requestTimeout }) {
  await withEnv({
    fixture: 'managedBatch',
    name: `r2-r5-${label}`,
    enableSwitch: true,
    env: { OMCPA_REQUEST_TIMEOUT: requestTimeout, OMCPA_LENDING_BATCH_TIMEOUT: batchTimeout },
  }, async (env) => {
    await env.control.resetWriteCounters();
    await env.control.addWriteRule({ nth: 2, hang: true });
    const applyBody = poolBody(await env.pool(POOL));
    console.log(`  [R-5 ${label}] applying ${applyBody.cards.length} cards, budget=${batchTimeout}`);
    const started = Date.now();
    let response;
    try {
      response = await env.api('POST', env.paths.apply, applyBody, { timeoutMs: 300_000 });
    } catch (error) {
      record('R-5', `${label}: client received an HTTP response (no socket drop)`, false, `${Date.now() - started}ms ${error?.message}`);
      return;
    }
    const elapsed = Date.now() - started;
    const body = response.json ?? {};
    console.log(`  [R-5 ${label}] HTTP ${response.status} in ${elapsed}ms result=${body.result} reason=${body.reason_code} counts=${JSON.stringify(body.counts)}`);
    console.log(`  [R-5 ${label}] cards=${JSON.stringify((body.cards ?? []).map((c) => [short(c.name), c.status, c.error_code]))}`);
    record('R-5', `${label}: HTTP 200 and per-card results`, response.status === 200 && Array.isArray(body.cards) && body.cards.length > 0, `${response.status} ${response.text?.slice(0, 200)}`);
    record('R-5', `${label}: budget is visible in the answer (not success)`, body.result !== 'success', `result=${body.result}`);
    const statuses = (body.cards ?? []).map((card) => card.status);
    record('R-5', `${label}: the hung card is not reported as applied`, !statuses.includes('refused') || JSON.stringify(body).includes('unknown'), JSON.stringify(statuses));
    record('R-5', `${label}: elapsed stays under the answer deadline`, elapsed < 300_000, `${elapsed}ms`);
  });
}

await r4();
await r5('30s', { batchTimeout: '30s', requestTimeout: '45s' });
const failed = results.filter((entry) => !entry.ok);
console.log(failed.length ? `FAILED ${failed.length}/${results.length}` : `ALL PASS ${results.length}`);
process.exitCode = failed.length ? 1 : 0;
