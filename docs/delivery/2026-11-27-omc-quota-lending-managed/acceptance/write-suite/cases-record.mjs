// Record-keeping and eligibility: M-54, M-57, M-58, M-59 (and the loop row of M-53).
import { withEnv, waitFor, PASSWORD } from './env.mjs';
import { patches, patchNames, poolBody, writeSequence } from './lib.mjs';
import { expectOnlyPriorityFields } from '../../../../../scripts/acceptance/lending-managed/assertions.mjs';

const POOL = 'codex:pro';
const LOOP_ENV = { OMCPA_LENDING_LOOP_INTERVAL: '5s', OMCPA_LENDING_POOL_INTERVAL: '1m' };

// Flow F (cases 9.1) on managedFlip: join with the up-front write, wait out the pool
// interval, move the fake clock past a's refill, take two readings, wait for the loop to write.
export async function flowF(env, t, { settleSeconds = 70 } = {}) {
  const pool = await env.pool(POOL);
  const joinBody = { cards: poolBody(pool).cards.map((card) => ({ pool_id: pool.id, ...card })) };
  const joined = await env.api('POST', env.paths.provider('codex'), joinBody);
  const joinedAt = Date.now();
  t.check('流程F1 加入托管（先配好 a 0→-10）200', joined.status === 200, joined.text.slice(0, 300));
  await waitFor(() => Date.now() - joinedAt >= settleSeconds * 1000, { timeoutMs: (settleSeconds + 10) * 1000, intervalMs: 1000, label: 'pool interval to pass' });
  const afterJoin = env.mark();
  await env.control.advanceClock(1.5 * 86_400_000 + 60_000);
  await env.refresh();
  await waitFor(() => Date.now() - joinedAt >= (settleSeconds + 16) * 1000, { timeoutMs: 40_000, intervalMs: 1000, label: 'three ticks after reading 1' });
  const quiet = patches(afterJoin()).length;
  t.eq('流程F4 第一次读数翻了之后 3 拍内没有 PATCH（等下一次读数确认）', quiet, 0);
  const state1 = (await env.api('GET', env.paths.managed)).json?.providers?.[0];
  await env.refresh();
  await waitFor(() => patches(afterJoin()).length >= 2, { timeoutMs: 60_000, intervalMs: 500, label: 'loop to write after reading 2' });
  return { afterJoin, state1, joined };
}

const eventsOf = async (env, action) => ((await env.api('GET', `${env.paths.audit}?limit=200`)).json?.events ?? []).filter((event) => (action ? event.action === action : true));

export const cases = [
  {
    id: 'M-53-r7',
    title: 'M-53 行 7：托管循环自动调节的写体',
    async run(t) {
      await withEnv({ fixture: 'managedFlip', name: 'm53-r7', enableSwitch: true, env: LOOP_ENV }, async (env) => {
        const { afterJoin } = await flowF(env, t);
        const found = patches(afterJoin());
        t.eq('循环写了 2 次', found.length, 2);
        t.check('每个写体键集合恰好是 name+priority，值是整数', found.every((entry) => entry.keys.join() === 'name,priority' && Number.isInteger(entry.priority)), JSON.stringify(found));
        t.eq('写入顺序 b(-10) 在前、a(0) 在后', writeSequence(afterJoin()), ['codex-demo-b=-10', 'codex-demo-a=0']);
        expectOnlyPriorityFields(afterJoin());
        const odd = afterJoin().filter((entry) => entry.method !== 'GET' && !/\/credentials\/fields$/.test(entry.path) && !/\/requests\/api-call$/.test(entry.path));
        t.check('没有指向别处的非 GET 请求', odd.length === 0, JSON.stringify(odd));
        const priorities = await env.priorities();
        t.eq('终态 a 0、b -10', [priorities['codex-demo-a.json'], priorities['codex-demo-b.json']], [0, -10]);
      });
    },
  },
  {
    id: 'M-54',
    title: '只写「要改」且「能改」的卡',
    async run(t) {
      // revHidden: A, B take part (B changes); C is low on remaining, D lacks a refill time
      await withEnv({ fixture: 'revHidden', name: 'm54-hidden', enableSwitch: true }, async (env) => {
        const pools = await env.pools();
        const pro = pools.find((pool) => pool.provider === 'codex' && pool.plan_type === 'pro');
        t.note(`revHidden 池: ${pools.map((pool) => `${pool.id}[${pool.cards.map((c) => `${c.name.replace('codex-demo-', '').replace('.json', '')}:${c.priority}->${c.suggested_priority}${c.needs_change ? '*' : ''}`).join(' ')}]`).join(' | ')}`);
        const body = poolBody(pro);
        t.eq('清单只有 B', body.cards.map((card) => card.name), ['codex-demo-b.json']);
        const before = await env.priorities();
        let since = env.mark();
        const r = await env.api('POST', env.paths.apply, body);
        t.eq('apply 200 success', [r.status, r.json?.result], [200, 'success']);
        t.eq('写日志只有 B 一次 PATCH', patchNames(since()), ['codex-demo-b.json']);
        const after = await env.priorities();
        for (const name of ['codex-demo-a.json', 'codex-demo-c.json', 'codex-demo-d.json']) t.eq(`${name} 数字不变`, after[name], before[name]);
        t.eq('C 仍是 99、D 仍是 -5', [after['codex-demo-c.json'], after['codex-demo-d.json']], [99, -5]);
        // forged: A, C, D with targets that differ from their current numbers
        since = env.mark();
        const forged = await env.api('POST', env.paths.apply, {
          pool_id: pro.id,
          cards: [
            { auth_index: 'auth-lend-hidden-a', name: 'codex-demo-a.json', current_priority: 0, target_priority: 5 },
            { auth_index: 'auth-lend-hidden-c', name: 'codex-demo-c.json', current_priority: 99, target_priority: 50 },
            { auth_index: 'auth-lend-hidden-d', name: 'codex-demo-d.json', current_priority: -5, target_priority: 0 },
          ],
        });
        t.check('伪造的 A、C、D 都被跳过', (forged.json?.cards ?? []).every((card) => String(card.status).startsWith('skipped')), forged.text.slice(0, 400));
        t.eq('伪造请求 写日志为空', patches(since()).length, 0);
      });

      // managedRuntimeOnly: v is runtime-only (changes, cannot be edited)
      await withEnv({ fixture: 'managedRuntimeOnly', name: 'm54-runtime', enableSwitch: true }, async (env) => {
        const pool = await env.pool(POOL);
        const v = pool.cards.find((card) => card.name === 'codex-runtime-demo.json');
        t.check('v 要改而不能改（needs_change 真、can_edit_priority 假）', v?.needs_change === true && v?.can_edit_priority === false, JSON.stringify(v));
        const body = poolBody(pool);
        t.eq('清单只有 b', body.cards.map((card) => card.name), ['codex-demo-b.json']);
        let since = env.mark();
        await env.api('POST', env.paths.apply, body);
        t.eq('写日志只有 b', patchNames(since()), ['codex-demo-b.json']);
        t.check('没有任何指向 v 的请求（含被拒的）', !JSON.stringify(since()).includes('codex-runtime-demo'), '');
        since = env.mark();
        const forged = await env.api('POST', env.paths.apply, { pool_id: POOL, cards: [{ auth_index: v.auth_index, name: v.name, current_priority: 0, target_priority: v.suggested_priority }] });
        t.eq('伪造 v skipped_not_eligible', (forged.json?.cards ?? [])[0]?.status, 'skipped_not_eligible');
        t.eq('伪造 v 写日志为空', patches(since()).length, 0);
      });

      // revHeroKeep: already ranked, no card to change
      await withEnv({ fixture: 'revHeroKeep', name: 'm54-keep', enableSwitch: true }, async (env) => {
        const pool = await env.pool(POOL);
        t.eq('页面清单为空（没有要改的卡）', poolBody(pool).cards.length, 0);
        t.check('页面上没有「按推荐配置」按钮条件（needs_change_count=0）', pool.needs_change_count === 0, String(pool.needs_change_count));
        const a = pool.cards.find((card) => card.name === 'codex-demo-a.json');
        const b = pool.cards.find((card) => card.name === 'codex-demo-b.json');
        const since = env.mark();
        const forged = await env.api('POST', env.paths.apply, {
          pool_id: POOL,
          cards: [
            { auth_index: a.auth_index, name: a.name, current_priority: a.priority, target_priority: a.suggested_priority + 5 },
            { auth_index: b.auth_index, name: b.name, current_priority: b.priority, target_priority: b.suggested_priority - 5 },
          ],
        });
        t.check('伪造 A、B（改了目标）都 skipped_not_eligible', (forged.json?.cards ?? []).every((card) => card.status === 'skipped_not_eligible'), forged.text.slice(0, 400));
        t.eq('伪造请求 写日志为空', patches(since()).length, 0);
        const same = await env.api('POST', env.paths.apply, {
          pool_id: POOL,
          cards: [{ auth_index: a.auth_index, name: a.name, current_priority: a.priority, target_priority: a.suggested_priority }],
        });
        t.eq('目标=现值=建议的伪造请求 也没有 PATCH', patches(since()).length, 0);
        if (same.json?.cards?.[0]?.status !== 'skipped_not_eligible') t.observe('OBS-1', `revHeroKeep 上目标=现值=建议的伪造请求得到 ${same.json?.cards?.[0]?.status}，同 M-55 行 3a`);
      });
      t.note('单测层引用（待跑）：internal/lending TestApplyEligibilityGatesSkipTheCard（现在读不到、不能改的卡不进写入清单）');
    },
  },
  {
    id: 'M-57',
    title: '先记后写的时序：PATCH 还在途中，记录已经存在',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm57', enableSwitch: true }, async (env) => {
        await env.control.addWriteRule({ nth: 1, delayMs: 4000 });
        const since = env.mark();
        const body = poolBody(await env.pool(POOL));
        const inflight = env.api('POST', env.paths.apply, body);
        await waitFor(() => patches(since()).length >= 1, { timeoutMs: 20_000, label: '第一次 PATCH 到达假 CPA' });
        const mid = await eventsOf(env, 'lending.priority_write');
        const midD = mid.filter((event) => event.target_id === 'codex-demo-d.json');
        t.check('途中审计里已有 d 的写事件，result 为 attempt', midD.length >= 1 && midD.some((event) => event.result === 'attempt'), JSON.stringify(midD.map((event) => [event.target_id, event.result])));
        t.check('d 的事件带 old_priority 与 new_priority', midD.some((event) => 'old_priority' in (event.details ?? {}) && event.details?.new_priority === -30), JSON.stringify(midD[0]?.details));
        t.check('此刻 b、c 还没有任何写事件', !mid.some((event) => ['codex-demo-b.json', 'codex-demo-c.json'].includes(event.target_id)), JSON.stringify(mid.map((event) => event.target_id)));
        const adjMid = (await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? [];
        t.note(`途中调节记录: ${JSON.stringify(adjMid.map((item) => [item.name, item.result]))}`);
        t.check('途中调节记录里 d 已有一行且不是失败', adjMid.some((item) => item.name === 'codex-demo-d.json' && item.result !== 'failure'), JSON.stringify(adjMid.map((item) => [item.name, item.result])));
        const done = await inflight;
        t.eq('整批成功', done.json?.result, 'success');
        const end = await eventsOf(env, 'lending.priority_write');
        const dEnd = end.filter((event) => event.target_id === 'codex-demo-d.json').map((event) => event.result);
        t.check('结束后 d 的事件补上 success', dEnd.includes('success'), JSON.stringify(dEnd));
        if (dEnd.length === 1) t.observe('OBS-2', '每张卡的审计写事件只有一行（attempt 原地改成 success），用例 M-59 写的是「attempt 与 success 各一条」；PRD AC-37 只要求「操作审计里能查到每次写入，含新旧值」，不强制两行');
      });
    },
  },
  {
    id: 'M-58',
    title: '每次写每张卡一条新旧值记录',
    async run(t) {
      const adj = async (env, query = 'limit=50') => (await env.api('GET', `${env.paths.adjustments}?${query}`)).json;
      // A: full write then revert
      await withEnv({ fixture: 'managedBatch', name: 'm58-a', enableSwitch: true }, async (env) => {
        const applied = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        const page = await adj(env);
        const items = page.items ?? [];
        t.eq('A 共 6 条（写 3 + 撤回 3）', items.length, 6);
        const writes = items.filter((item) => item.action === 'write');
        const reverts = items.filter((item) => item.action === 'revert');
        t.eq('A 写 3 条、撤回 3 条', [writes.length, reverts.length], [3, 3]);
        t.check('A 同一批次共用 batch_id，撤回另有批次', new Set(writes.map((item) => item.batch_id)).size === 1 && new Set(reverts.map((item) => item.batch_id)).size === 1 && writes[0].batch_id !== reverts[0].batch_id, '');
        t.check('A 每条含必需字段', items.every((item) => ['occurred_at_ms', 'source', 'action', 'pool_id', 'provider', 'auth_index', 'name', 'display_name', 'reason', 'result', 'batch_id'].every((key) => key in item)), JSON.stringify(items[0]));
        t.check('A 来源 manual，结果 success', items.every((item) => item.source === 'manual' && item.result === 'success'), JSON.stringify(items.map((item) => [item.source, item.result])));
        t.eq('A 写的新值 d −30、c −20、b −10（记录按时间从新到旧列出，取写的那三条的新值集合）', writes.map((item) => `${item.name}:${item.new_priority}`).sort(), ['codex-demo-b.json:-10', 'codex-demo-c.json:-20', 'codex-demo-d.json:-30']);
        t.check('A 写的旧值是「没设」（null 或 0）', writes.every((item) => item.old_priority === null || item.old_priority === 0), JSON.stringify(writes.map((item) => item.old_priority)));
        t.eq('A 撤回的新值都是 0（没设与 0 等价，撤回写 0）', reverts.map((item) => item.new_priority), [0, 0, 0]);
        t.eq('A 撤回的旧值是写进去的数', reverts.map((item) => item.old_priority).sort((x, y) => x - y), [-30, -20, -10]);
        t.eq('A 原因：按推荐配置 / 撤回', [new Set(writes.map((item) => item.reason)).size === 1 ? writes[0].reason : 'mixed', reverts[0].reason], ['按推荐配置', '撤回']);
        t.check('A 最近的在最前', items.every((item, index) => index === 0 || items[index - 1].occurred_at_ms >= item.occurred_at_ms), JSON.stringify(items.map((item) => item.occurred_at_ms)));
        t.check('A 没有操作人字段', !JSON.stringify(items).match(/"(operator|user|actor)[a-z_]*"/i), '');
        // pagination: two pages of 4 glue together without gaps or repeats
        const p1 = await adj(env, 'limit=4');
        const p2 = await adj(env, `limit=4&cursor=${encodeURIComponent(p1.next_cursor)}`);
        const ids = [...(p1.items ?? []), ...(p2.items ?? [])].map((item) => item.id);
        t.eq('分页两页拼起来不重不漏', ids.sort((x, y) => x - y), items.map((item) => item.id).sort((x, y) => x - y));
        t.check('source 过滤只剩 manual、不含 auto', (await adj(env, 'source=auto')).items?.length === 0, '');
        t.save('A-adjustments.json', items);
      });
      // B: partial
      await withEnv({ fixture: 'managedBatch', name: 'm58-b', enableSwitch: true }, async (env) => {
        await env.control.addWriteRule({ nth: 2, respond: { status: 422 } });
        await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        const items = (await adj(env)).items ?? [];
        const byName = Object.fromEntries(items.map((item) => [item.name, item]));
        t.eq('B d 一条 success', byName['codex-demo-d.json']?.result, 'success');
        t.eq('B c 一条 failure', byName['codex-demo-c.json']?.result, 'failure');
        t.check('B c 的 error_code 表示 CPA 明确拒绝', ['refused', 'cpa_rejected'].includes(byName['codex-demo-c.json']?.error_code), String(byName['codex-demo-c.json']?.error_code));
        if (byName['codex-demo-c.json']?.error_code !== 'refused') t.observe('OBS-3', `调节记录与审计里 CPA 明确拒绝的 error_code 是 ${byName['codex-demo-c.json']?.error_code}（引擎自己的名字，契约 5.2 已写明这几个名字不出现在状态条与通知里），用例 M-58 写的是 refused；PRD 只要求结果分「没写进去」，不涉及代码名`);
        t.check('B b 没有记录（没轮到）', !byName['codex-demo-b.json'], JSON.stringify(items.map((item) => item.name)));
      });
      // C: hero (B is "not set")
      await withEnv({ fixture: 'hero', name: 'm58-c', enableSwitch: true }, async (env) => {
        const pool = await env.pool(POOL);
        const b = pool.cards.find((card) => card.name === 'codex-demo-b.json');
        t.note(`hero B 现在 priority=${b.priority} known=${b.priority_known} default=${b.priority_is_default}`);
        const nullTry = await env.api('POST', env.paths.apply, { pool_id: POOL, cards: [{ auth_index: b.auth_index, name: b.name, current_priority: null, target_priority: -10 }] });
        if (nullTry.status === 400) t.observe('OBS-4', '契约 2.1 写 current_priority 可以是 null（页面显示「没设」），实际 HTTP 400 invalid_request；页面发的是显示的数字 0，所以没有用户影响');
        const applied = await env.api('POST', env.paths.apply, { pool_id: POOL, cards: [{ auth_index: b.auth_index, name: b.name, current_priority: b.priority, target_priority: -10 }] });
        t.eq('C 按页面发的 current_priority:0（没设按 0）可以写', [applied.status, applied.json?.cards?.[0]?.status], [200, 'applied']);
        const reverted = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        t.eq('C 撤回成功', reverted.json?.result, 'success');
        const items = (await adj(env)).items ?? [];
        const write = items.find((item) => item.action === 'write');
        const revert = items.find((item) => item.action === 'revert');
        t.check('C 写：旧值没设（null 或 0），新值 −10', (write?.old_priority === null || write?.old_priority === 0) && write?.new_priority === -10, JSON.stringify(write));
        t.eq('C 撤回：旧 −10、新 0', [revert?.old_priority, revert?.new_priority], [-10, 0]);
        t.eq('C 假 CPA 上 B 的数字回到 0', (await env.priorities())['codex-demo-b.json'] ?? 0, 0);
        t.eq('C 撤回的 PATCH 写的是 0', writeSequence(env.fakeCpa.requests).slice(-1), ['codex-demo-b=0']);
      });
    },
  },
  {
    id: 'M-59',
    title: '操作审计里能查到新旧值，且不含密钥',
    async run(t) {
      const leaks = [];
      const scan = (label, text) => {
        for (const needle of [/FAKE-SECRET-[A-Za-z0-9_-]+/, new RegExp(PASSWORD.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))]) {
          const hit = String(text).match(needle);
          if (hit) leaks.push(`${label}: ${hit[0].slice(0, 6)}******`);
        }
      };
      let loopEvents = [];
      // manual write + revert with fake secrets in the card files
      await withEnv({ fixture: 'managedBatch', name: 'm59-a', enableSwitch: true, secret: true }, async (env) => {
        const applied = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        const reverted = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        const events = (await env.api('GET', `${env.paths.audit}?limit=200`)).json?.events ?? [];
        const names = [...new Set(events.map((event) => event.action))];
        t.check('事件名含 lending.priority_write / priority_revert / batch', ['lending.priority_write', 'lending.priority_revert', 'lending.batch'].every((name) => names.includes(name)), names.join(','));
        const writes = events.filter((event) => event.action === 'lending.priority_write');
        t.check('写事件 target_id 是 CPA 文件名，details 含约定字段', writes.length >= 3 && writes.every((event) => /\.json$/.test(event.target_id) && ['batch_id', 'pool_id', 'provider', 'source', 'action', 'display_name', 'old_priority', 'new_priority', 'reason', 'error_code'].every((key) => key in event.details)), JSON.stringify(writes[0]));
        t.check('手动事件带请求号与掩码来源地址，source=manual', writes.every((event) => event.request_id && /ip=\d+\.\d+\.\d+\.0\/24/.test(event.source_summary) && event.details.source === 'manual'), JSON.stringify(writes[0]));
        t.check('新旧值查得到（d：没设→-30）', writes.some((event) => event.target_id === 'codex-demo-d.json' && event.details.new_priority === -30 && (event.details.old_priority === null || event.details.old_priority === 0)), '');
        t.check('撤回事件 reason 为「撤回」，新值 0', events.filter((event) => event.action === 'lending.priority_revert').every((event) => event.details.reason === '撤回' && event.details.new_priority === 0), JSON.stringify(events.find((event) => event.action === 'lending.priority_revert')));
        for (const [label, route] of [['events', `${env.paths.audit}?limit=200`], ['export', '/api/v1/management/audit/export'], ['adjustments', `${env.paths.adjustments}?limit=200`], ['quota', env.paths.quota], ['applyResponse', null]]) {
          scan(label, route ? (await env.api('GET', route)).text : applied.text + reverted.text);
        }
        scan('cookie', (await env.api('GET', env.paths.audit)).text.replaceAll(env.cookie.split('=')[1] ?? '\u0000', 'COOKIE-LEAK-MARK').includes('COOKIE-LEAK-MARK') ? 'FAKE-SECRET-cookie-found' : '');
      });
      // automatic write, plus join / pause / resume / exit events
      await withEnv({ fixture: 'managedFlip', name: 'm59-b', enableSwitch: true, secret: true, env: LOOP_ENV }, async (env) => {
        await flowF(env, t);
        await env.api('POST', env.paths.provider('codex', 'pause'), {});
        await env.api('POST', env.paths.provider('codex', 'resume'), {});
        await env.api('POST', env.paths.pauseAll, {});
        await env.api('DELETE', env.paths.provider('codex'));
        const events = (await env.api('GET', `${env.paths.audit}?limit=200`)).json?.events ?? [];
        loopEvents = events;
        const names = [...new Set(events.map((event) => event.action))];
        t.check('托管事件都记在审计里（join / pause / resume / exit / pause_all）', ['lending.managed.join', 'lending.managed.pause', 'lending.managed.resume', 'lending.managed.exit'].every((name) => names.includes(name)), names.join(','));
        const autoWrites = events.filter((event) => event.action === 'lending.priority_write' && event.details?.source === 'auto');
        t.check('托管循环的写事件 source=auto，且没有请求号与来源地址', autoWrites.length >= 2 && autoWrites.every((event) => !event.request_id && !event.source_summary), JSON.stringify(autoWrites[0]));
        const managedOps = events.filter((event) => ['lending.managed.pause', 'lending.managed.resume', 'lending.managed.exit', 'lending.managed.pause_all'].includes(event.action));
        const joinEvent = events.find((event) => event.action === 'lending.managed.join');
        if (joinEvent && !(joinEvent.details?.source && joinEvent.details?.reason_code)) t.observe('OBS-7', `lending.managed.join 事件的 details 只有 ${JSON.stringify(joinEvent.details)}，没有 source 与 reason_code；PRD AC-42/44/45 只要求暂停、继续、退出、全部暂停的审计含来源、原因、供应商，用例 M-59 与契约 9 把 join 也算在内`);
        t.check('托管事件含来源、原因码、供应商（供应商在 target_id）', managedOps.length > 0 && managedOps.every((event) => event.details?.source && event.details?.reason_code && event.target_id === 'codex'), JSON.stringify(managedOps.find((event) => event.action === 'lending.managed.pause')));
        if (managedOps.some((event) => event.details?.source === 'manual' && !event.request_id)) t.observe('OBS-5', '手动点的暂停、继续、退出（HTTP 触发）写进审计的事件 request_id 与 source_summary 为空，契约 9 写「HTTP 触发时带 request_id / source_summary」；PRD AC-42/44 只要求含来源（自动/手动）、原因、供应商，三项都在');
        for (const [label, route] of [['events', `${env.paths.audit}?limit=200`], ['export', '/api/v1/management/audit/export'], ['adjustments', `${env.paths.adjustments}?limit=200`], ['managed', env.paths.managed]]) scan(`loop-${label}`, (await env.api('GET', route)).text);
      });
      t.check('全部响应里搜不到假密钥串、管理密钥、cookie', leaks.length === 0, leaks.join(' | '));
      t.save('loop-audit-actions.json', [...new Set(loopEvents.map((event) => event.action))]);
    },
  },
];
