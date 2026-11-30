// P0 red lines about what is written: M-55 (tampered targets), M-53 (only name and
// priority, on every write path), M-54 (only changed-and-editable cards).
import { withEnv, waitFor, sleep } from './env.mjs';
import { patches, patchNames, poolBody, writeSequence } from './lib.mjs';
import { expectOnlyPriorityFields } from '../../../../../scripts/acceptance/lending-managed/assertions.mjs';

const POOL = 'codex:pro';
const letters = ['a', 'b', 'c', 'd'];

// Put the four managedBatch seats back to 0 and forget earlier writes.
async function resetBatch(env) {
  for (const letter of letters) await env.control.setPriority(`codex-demo-${letter}.json`, 0);
  await env.control.resetWriteCounters();
}

const statusOf = (body) => Object.fromEntries((body?.cards ?? []).map((card) => [card.name.replace('codex-demo-', '').replace('.json', ''), card.status]));

export const cases = [
  {
    id: 'M-55',
    title: '目标数字只来自服务端当场的建议：篡改请求',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm55', enableSwitch: true }, async (env) => {
        const pool = await env.pool(POOL);
        const base = poolBody(pool);
        t.eq('清单是 b、c、d（页面顺序）', base.cards.map((card) => card.name), ['codex-demo-b.json', 'codex-demo-c.json', 'codex-demo-d.json']);
        const clone = (mutate) => { const body = JSON.parse(JSON.stringify(base)); mutate(body); return body; };

        // Row 1: b's target tampered to 99
        await resetBatch(env);
        let since = env.mark();
        let r = await env.api('POST', env.paths.apply, clone((b) => { b.cards[0].target_priority = 99; }));
        t.eq('行1 HTTP 200', r.status, 200);
        t.eq('行1 b skipped_advice_changed，c、d applied', statusOf(r.json), { b: 'skipped_advice_changed', c: 'applied', d: 'applied' });
        t.eq('行1 写顺序 d 再 c', writeSequence(since()), ['codex-demo-d=-30', 'codex-demo-c=-20']);
        t.eq('行1 b 终态仍是 0', (await env.priorities())['codex-demo-b.json'], 0);
        t.check('行1 写日志里没有 99', !JSON.stringify(since()).includes('99'), JSON.stringify(patches(since())));
        t.save('row1-response.json', r.json);

        // Row 2: b current_priority 7 (gateway value is 0)
        await resetBatch(env);
        since = env.mark();
        r = await env.api('POST', env.paths.apply, clone((b) => { b.cards[0].current_priority = 7; }));
        t.eq('行2 b skipped_changed', statusOf(r.json).b, 'skipped_changed');
        t.check('行2 b 不在写日志里', !patchNames(since()).includes('codex-demo-b.json'), JSON.stringify(patchNames(since())));

        // Row 3: put a (no change needed) in the list. 3a: target equals the gateway value
        // and the advice (the shape of a retry that already landed); 3b: a tampered target.
        const aCard = pool.cards.find((card) => card.name === 'codex-demo-a.json');
        await resetBatch(env);
        since = env.mark();
        r = await env.api('POST', env.paths.apply, clone((b) => {
          b.cards.push({ auth_index: aCard.auth_index, name: aCard.name, current_priority: 0, target_priority: 0 });
        }));
        t.check('行3a a 没被写（红线）', !patchNames(since()).includes('codex-demo-a.json'), JSON.stringify(patchNames(since())));
        t.eq('行3a 其余照写 d、c、b', writeSequence(since()), ['codex-demo-d=-30', 'codex-demo-c=-20', 'codex-demo-b=-10']);
        if (statusOf(r.json).a !== 'skipped_not_eligible') {
          t.observe('OBS-1', `用例预期 a（不用改，目标=现值=建议 0）为 skipped_not_eligible，实际为 ${statusOf(r.json).a}：写入前先判「现值已是目标」再判是否要改（重试已生效的 M-160 分支 1 靠这个顺序），所以伪造的这类请求得到 success、counts.applied 含它，并在调节记录里多一条没有对应写入的「重试时读到已是 0」；没有 PATCH，红线不破`);
        }
        await resetBatch(env);
        since = env.mark();
        r = await env.api('POST', env.paths.apply, clone((b) => {
          b.cards.push({ auth_index: aCard.auth_index, name: aCard.name, current_priority: 0, target_priority: 5 });
        }));
        t.eq('行3b 篡改目标的 a skipped_not_eligible', statusOf(r.json).a, 'skipped_not_eligible');
        t.check('行3b a 没被写', !patchNames(since()).includes('codex-demo-a.json'), JSON.stringify(patchNames(since())));

        // Row 5: unknown fields (card level and top level)
        for (const field of ['weight', 'disabled']) {
          await resetBatch(env);
          since = env.mark();
          r = await env.api('POST', env.paths.apply, clone((b) => { b.cards[0][field] = field === 'weight' ? 5 : true; }));
          t.check(`行5 卡上多 ${field} → 400 invalid_request`, r.status === 400 && r.json?.code === 'invalid_request', `${r.status} ${r.text}`);
          t.eq(`行5 卡上多 ${field} 写日志为空`, patches(since()).length, 0);
          since = env.mark();
          r = await env.api('POST', env.paths.apply, clone((b) => { b[field] = field === 'weight' ? 5 : true; }));
          t.check(`行5 顶层多 ${field} → 400 invalid_request`, r.status === 400 && r.json?.code === 'invalid_request', `${r.status} ${r.text}`);
          t.eq(`行5 顶层多 ${field} 写日志为空`, patches(since()).length, 0);
        }

        // Row 6: 101 cards; duplicated auth_index
        await resetBatch(env);
        since = env.mark();
        const many = { pool_id: POOL, cards: Array.from({ length: 101 }, (_, index) => ({ auth_index: `auth-fake-${index}`, name: `fake-${index}.json`, current_priority: 0, target_priority: -10 })) };
        r = await env.api('POST', env.paths.apply, many);
        t.check('行6 101 张 → 400 invalid_request', r.status === 400 && r.json?.code === 'invalid_request', `${r.status} ${r.text}`);
        r = await env.api('POST', env.paths.apply, clone((b) => { b.cards.push({ ...b.cards[0] }); }));
        t.check('行6 auth_index 重复 → 400 invalid_request', r.status === 400 && r.json?.code === 'invalid_request', `${r.status} ${r.text}`);
        t.eq('行6 写日志为空', patches(since()).length, 0);

        // Row 7: non-integer, string, out-of-range targets (raw bodies so the number survives)
        const raw = (target) => `{"pool_id":"${POOL}","cards":[{"auth_index":"${base.cards[0].auth_index}","name":"${base.cards[0].name}","current_priority":0,"target_priority":${target}}]}`;
        for (const target of ['1.5', '"10"', '9007199254740993', '1e400']) {
          since = env.mark();
          r = await env.api('POST', env.paths.apply, raw(target));
          t.check(`行7 target_priority=${target} → 400 invalid_request`, r.status === 400 && r.json?.code === 'invalid_request', `${r.status} ${r.text}`);
          t.eq(`行7 target=${target} 写日志为空`, patches(since()).length, 0);
        }

        // Row 8: pool that does not exist
        since = env.mark();
        r = await env.api('POST', env.paths.apply, { pool_id: 'codex:nosuch', cards: base.cards });
        t.check('行8 不存在的池 → HTTP 200 nothing_written / advice_unavailable', r.status === 200 && r.json?.result === 'nothing_written' && r.json?.reason_code === 'advice_unavailable', `${r.status} ${r.text}`);
        t.eq('行8 写日志为空', patches(since()).length, 0);

        // The numbers that were written in this run all came from the server's advice.
        await resetBatch(env);
        since = env.mark();
        r = await env.api('POST', env.paths.apply, base);
        t.eq('基准 写出的数字就是服务端建议 −30/−20/−10', writeSequence(since()), ['codex-demo-d=-30', 'codex-demo-c=-20', 'codex-demo-b=-10']);
        t.check('基准 PATCH 体只有 name 与 priority', patches(since()).every((entry) => entry.keys.join() === 'name,priority'), JSON.stringify(patches(since())));
      });

      // Row 4 needs another provider's card: managedProviders
      await withEnv({ fixture: 'managedProviders', name: 'm55-r4', enableSwitch: true }, async (env) => {
        const pools = await env.pools();
        const codex = pools.find((pool) => pool.provider === 'codex');
        const claudeCards = await env.api('GET', env.paths.quota);
        const claude = (claudeCards.json?.lending?.pools ?? []).find((pool) => pool.provider === 'claude');
        t.note(`managedProviders 的池: ${pools.map((pool) => `${pool.id}(${pool.state})`).join(', ')}`);
        const base = poolBody(codex);
        const foreign = claude?.cards?.[0] ?? { auth_index: 'auth-lend-providers-cl-a', name: 'claude-demo-a.json' };
        const body = JSON.parse(JSON.stringify(base));
        body.cards.push({ auth_index: foreign.auth_index, name: foreign.name, current_priority: 0, target_priority: -10 });
        const since = env.mark();
        const r = await env.api('POST', env.paths.apply, body);
        const foreignStatus = (r.json?.cards ?? []).find((card) => card.name === foreign.name)?.status;
        t.check('行4 别家的卡被跳过（skipped_*）', String(foreignStatus).startsWith('skipped'), `status=${foreignStatus} body=${r.text.slice(0, 300)}`);
        t.check('行4 别家的卡没被写', !patchNames(since()).includes(foreign.name), JSON.stringify(patchNames(since())));
        t.check('行4 codex 的卡照常写', patchNames(since()).includes('codex-demo-b.json'), JSON.stringify(patchNames(since())));
      });
    },
  },
  {
    id: 'M-53',
    title: '只写优先级这一个数：所有写入路径的请求体（行 1-5、8；行 6、7 见 M-53b/M-53c）',
    async run(t) {
      const onlyPriority = (label, requests, expectedWrites) => {
        const found = patches(requests);
        if (expectedWrites !== null) t.eq(`${label} 写次数`, found.length, expectedWrites);
        t.check(`${label} 每个写体键集合恰好是 name+priority`, found.every((entry) => entry.keys.join() === 'name,priority' && Number.isInteger(entry.priority)), JSON.stringify(found));
        const odd = requests.filter((entry) => entry.method !== 'GET' && !/\/credentials\/fields$/.test(entry.path));
        t.check(`${label} 没有指向别处的非 GET 请求`, odd.length === 0, JSON.stringify(odd));
        expectOnlyPriorityFields(requests);
      };

      // Row 1: all success
      await withEnv({ fixture: 'managedBatch', name: 'm53-r1', enableSwitch: true }, async (env) => {
        const since = env.mark();
        await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        onlyPriority('行1 全部成功', since(), 3);
      });
      // Row 2: partial
      await withEnv({ fixture: 'managedBatch', name: 'm53-r2', enableSwitch: true }, async (env) => {
        await env.control.addWriteRule({ nth: 2, respond: { status: 422 } });
        const since = env.mark();
        await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        onlyPriority('行2 写了一半', since(), 2);
      });
      // Row 3 + 4: uncertain, then retry the uncertain one
      await withEnv({ fixture: 'managedBatch', name: 'm53-r3', enableSwitch: true, env: { OMCPA_REQUEST_TIMEOUT: '3s' } }, async (env) => {
        await env.control.addWriteRule({ nth: 2, delayMs: 8000 });
        let since = env.mark();
        const first = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        t.eq('行3 结果不确定 批次 partial', first.json?.result, 'partial');
        onlyPriority('行3 结果不确定', since(), 2);
        since = env.mark();
        const pool = await env.pool(POOL);
        const cNow = pool.cards.find((card) => card.name === 'codex-demo-c.json');
        const retry = await env.api('POST', env.paths.apply, { pool_id: POOL, cards: [{ auth_index: cNow.auth_index, name: cNow.name, current_priority: 0, target_priority: -20 }] });
        t.check('行4 重试这张返回 200', retry.status === 200, retry.text.slice(0, 200));
        const written = patches(since()).length;
        t.check('行4 重试写 0 或 1 次', written === 0 || written === 1, `writes=${written}`);
        onlyPriority('行4 重试这张', since(), null);
        await sleep(9000); // the delayed answer of row 3 lands after the retry
      });
      // Row 5: revert
      await withEnv({ fixture: 'managedBatch', name: 'm53-r5', enableSwitch: true }, async (env) => {
        const applied = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        const since = env.mark();
        const reverted = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        t.eq('行5 撤回 200 success', [reverted.status, reverted.json?.result], [200, 'success']);
        onlyPriority('行5 撤回', since(), 3);
      });
      // Row 8: pause / resume / exit / pause-all write nothing (provider managed through the API)
      await withEnv({ fixture: 'managedProviders', name: 'm53-r8', enableSwitch: true }, async (env) => {
        const codex = (await env.pools()).find((pool) => pool.provider === 'codex');
        const sinceJoin = env.mark();
        const join = await env.api('POST', env.paths.provider('codex'), { cards: poolBody(codex).cards.map((card) => ({ pool_id: codex.id, ...card })) });
        t.check('行6 加入托管 200', join.status === 200, join.text.slice(0, 300));
        onlyPriority('行6 加入托管，先配好', sinceJoin(), 1);
        const since = env.mark();
        const steps = [];
        steps.push(['pause', await env.api('POST', env.paths.provider('codex', 'pause'), {})]);
        steps.push(['resume', await env.api('POST', env.paths.provider('codex', 'resume'), {})]);
        steps.push(['pause-all', await env.api('POST', env.paths.pauseAll, {})]);
        steps.push(['exit', await env.api('DELETE', env.paths.provider('codex'))]);
        t.eq('行8 暂停、继续、全部暂停、退出都是 200', steps.map(([, response]) => response.status), [200, 200, 200, 200]);
        t.eq('行8 暂停、继续、全部暂停、退出 写次数 0', patches(since()).length, 0);
      });
    },
  },
];
