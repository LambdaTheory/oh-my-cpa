// Result "uncertain" and what hangs on it: M-158 ... M-162 (OMCPA_REQUEST_TIMEOUT=3s everywhere).
//
// Two recipes per situation:
//  - literal: exactly the case's write rule (delayMs / status 500 only). The engine reads the card back
//    right after a failed PATCH and calls it "refused" when the old number is still there (R-1).
//  - variant: the same write rule plus a read rule that hides the card from the next reads, so the readback
//    cannot decide and the card really is uncertain. This exercises the page, retry, revert and join rules.
import { withEnv, waitFor, sleep } from './env.mjs';
import { patches, patchNames, poolBody, writeSequence } from './lib.mjs';
import { confirmAndCapture, dialogButton, dialogState, openApply, openBrowser } from './browser.mjs';

const POOL = 'codex:pro';
const ENV3 = { OMCPA_REQUEST_TIMEOUT: '3s' };
const NAMES = { b: 'codex-demo-b.json', c: 'codex-demo-c.json', d: 'codex-demo-d.json' };
const rowOf = (text, name) => {
  const lines = String(text).split('\n').map((line) => line.trim());
  const at = lines.findIndex((line) => line === name);
  return at < 0 ? '' : lines.slice(at + 1, at + 3).join(' ');
};
const titleOf = (dialog) => dialog?.text.split('\n')[0] ?? '';
const hasButtons = (dialog, wanted) => wanted.every((name) => dialog?.buttons.includes(name));
const statusOf = (body) => Object.fromEntries((body?.cards ?? []).map((card) => [card.name.replace('codex-demo-', '').replace('.json', ''), card.status]));
const adjustmentsOf = async (env) => (await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? [];
const joinBody = (pool) => ({ cards: poolBody(pool).cards.map((card) => ({ pool_id: pool.id, ...card })) });
const managedState = async (env) => ((await env.api('GET', env.paths.managed)).json?.providers ?? []).find((entry) => entry.provider === 'codex')?.state ?? 'not_managed';

// Recipes ({ writes, reads }) that make card `which` (b, c or d) uncertain.
const RECIPES = {
  // timed out, the fake CPA applied it later; the readback cannot see the card
  landed: (which, nth) => ({ writes: [{ nth, delayMs: 8000 }], reads: [{ after: 'write', nth: 1, times: 3, omit: [NAMES[which]] }] }),
  // 5xx, never applied; the readback cannot see the card
  untouched: (which, nth) => ({ writes: [{ nth, respond: { status: 500 } }], reads: [{ after: 'write', nth: 1, times: 2, omit: [NAMES[which]] }] }),
};
async function install(env, recipe) {
  for (const rule of recipe.writes) await env.control.addWriteRule(rule);
  for (const rule of recipe.reads) await env.control.addReadRule(rule);
}

async function pageApply(env, browser, recipe) {
  await browser.goLending();
  await openApply(browser.page);
  if (recipe) await install(env, recipe);
  const since = env.mark();
  const result = await confirmAndCapture(browser.page);
  return { result, since };
}

export const cases = [
  {
    id: 'M-158',
    title: '结果五：结果不确定',
    async run(t) {
      // literal recipes
      for (const [label, rule, expectTitle, rest] of [
        ['a 第 1 张超时', { nth: 1, delayMs: 8000 }, '第 1 张结果不确定', { c: true, b: true, patchCount: 1 }],
        ['b 第 2 张超时', { nth: 2, delayMs: 8000 }, '写了 1 张，第 2 张结果不确定', { b: true, patchCount: 2 }],
        ['c 第 3 张回 500', { nth: 3, respond: { status: 500 } }, '写了 2 张，第 3 张结果不确定', { patchCount: 3 }],
      ]) {
        await withEnv({ fixture: 'managedBatch', name: `m158-lit-${rule.nth}`, enableSwitch: true, env: ENV3 }, async (env) => {
          await env.control.addWriteRule(rule);
          const browser = await openBrowser(env);
          try {
            const { result, since } = await pageApply(env, browser);
            const text = result.dialog.text;
            t.note(`[literal ${label}] 页面: ${text.replace(/\n/g, ' / ').slice(0, 330)}；批次 ${result.json?.result}/${result.json?.reason_code}；逐张 ${JSON.stringify(statusOf(result.json))}`);
            t.check(`[literal ${label}] 标题「${expectTitle}」`, titleOf(result.dialog) === expectTitle, `got「${titleOf(result.dialog)}」`, 'R-1');
            t.check(`[literal ${label}] 没写进去的那行不写成「没写进去」「CPA 没有接受」`, !/CPA 没有接受|没写进去/.test(text) || /结果不确定/.test(text), text.slice(0, 200), 'R-1');
            t.check(`[literal ${label}] 出现「没读到现在的数字，请到卡详情核对」`, text.includes('没读到现在的数字，请到卡详情核对'), '', 'R-1');
            t.check(`[literal ${label}] 按钮含「重试这张」`, result.dialog.buttons.includes('重试这张'), JSON.stringify(result.dialog.buttons), 'R-1');
            t.eq(`[literal ${label}] 后面的卡不写（写日志张数）`, patches(since()).length, rest.patchCount);
            await sleep(rule.delayMs ? 9000 : 100);
            const adj = await adjustmentsOf(env);
            t.check(`[literal ${label}] 调节记录里该卡结果是 uncertain`, adj.some((item) => item.result === 'uncertain'), JSON.stringify(adj.map((item) => [item.name, item.result, item.error_code])), 'R-1');
            if (rule.delayMs) t.note(`[literal ${label}] 9 秒后假 CPA 里 ${rule.nth === 1 ? 'd' : 'c'} = ${(await env.priorities())[rule.nth === 1 ? NAMES.d : NAMES.c]}`);
          } finally {
            await browser.close();
          }
        });
      }
      // variants: the readback cannot see the card, so the card is really uncertain
      for (const [label, which, nth, recipe, expectTitle, applied] of [
        ['a′ 第 1 张（d）', 'd', 1, 'landed', '第 1 张结果不确定', 0],
        ['b′ 第 2 张（c）', 'c', 2, 'landed', '写了 1 张，第 2 张结果不确定', 1],
      ]) {
        await withEnv({ fixture: 'managedBatch', name: `m158-var-${nth}`, enableSwitch: true, env: ENV3 }, async (env) => {
          const browser = await openBrowser(env);
          try {
            const { result, since } = await pageApply(env, browser, RECIPES[recipe](which, nth));
            const text = result.dialog.text;
            t.note(`[variant ${label}] 页面: ${text.replace(/\n/g, ' / ').slice(0, 360)}`);
            t.eq(`[variant ${label}] 标题`, titleOf(result.dialog), expectTitle);
            t.has(`[variant ${label}] 那一行「结果不确定」`, rowOf(text, NAMES[which]), '结果不确定');
            t.has(`[variant ${label}] 那一行「没读到现在的数字，请到卡详情核对」`, rowOf(text, NAMES[which]), '没读到现在的数字，请到卡详情核对');
            t.check(`[variant ${label}] 那一行不写成「没写进去」`, !/没写进去/.test(rowOf(text, NAMES[which])), rowOf(text, NAMES[which]));
            t.check(`[variant ${label}] 后面的卡写「前面一张结果不确定，后面的不写」`, which === 'd' ? text.split('前面一张结果不确定，后面的不写').length - 1 === 2 : text.includes('前面一张结果不确定，后面的不写'), text);
            t.check(`[variant ${label}] 没有讲现在先后的那句话`, !/先后|一样大|轮流|排到前面/.test(text), text);
            t.eq(`[variant ${label}] 按钮「撤回已写的」「重试这张」「先放着」`, hasButtons(result.dialog, ['撤回已写的', '重试这张', '先放着']), true, 'R-3');
            t.check(`[variant ${label}] 没有「重试」「关闭」`, !result.dialog.buttons.includes('重试') && !result.dialog.buttons.includes('关闭'), JSON.stringify(result.dialog.buttons));
            t.eq(`[variant ${label}] 后面的卡不写（写日志张数）`, patches(since()).length, applied + 1);
            await sleep(500);
            const adj = await adjustmentsOf(env);
            t.check(`[variant ${label}] 调节记录里该卡 uncertain（不是 success 也不是 failure）`, adj.some((item) => item.name === NAMES[which] && item.result === 'uncertain'), JSON.stringify(adj.map((item) => [item.name, item.result])));
            await browser.shot(`M-158-variant-${nth}`);
          } finally {
            await browser.close();
          }
        });
      }
    },
  },
  {
    id: 'M-159',
    title: '哪些情形算「结果不确定」，哪些算「没写进去」',
    async run(t) {
      const rows = [];
      const run = async (label, expectation, writes = [], reads = []) => withEnv({ fixture: 'managedBatch', name: 'm159', enableSwitch: true, env: ENV3 }, async (env) => {
        for (const rule of writes) await env.control.addWriteRule(rule);
        for (const rule of reads) await env.control.addReadRule(rule);
        const since = env.mark();
        const response = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        const first = (response.json?.cards ?? []).find((card) => card.name === NAMES.d);
        const actual = first?.status ?? 'n/a';
        const adj = await adjustmentsOf(env);
        rows.push({ label, expectation, actual, batch: `${response.json?.result}/${response.json?.reason_code ?? ''}`, record: adj.find((item) => item.name === NAMES.d)?.result ?? '', patches: patches(since()).length });
        return { actual, batch: response.json, patchCount: patches(since()).length };
      });
      const unknownRows = [
        ['PATCH 超时，假 CPA 其实已改（delayMs 8000）', [{ nth: 1, delayMs: 8000 }], []],
        ['PATCH 超时，假 CPA 没改（hang）', [{ nth: 1, hang: true }], []],
        ['CPA 回 500', [{ nth: 1, respond: { status: 500 } }], []],
        ['CPA 回 502', [{ nth: 1, respond: { status: 502 } }], []],
        ['CPA 回 503', [{ nth: 1, respond: { status: 503 } }], []],
        ['连接中途断开，已应用', [{ nth: 1, drop: { apply: true } }], []],
        ['连接中途断开，没应用', [{ nth: 1, drop: { apply: false } }], []],
        ['PATCH 成功，写之后第 1 次读取回 500', [], [{ after: 'write', nth: 1, respond: { status: 500 } }]],
        ['PATCH 成功，写之后前两次读取缺这张卡', [], [{ after: 'write', nth: 1, times: 2, omit: [NAMES.d] }]],
      ];
      for (const [label, writes, reads] of unknownRows) {
        const out = await run(label, 'unknown', writes, reads);
        const known = /超时|500|502|503|断开，没应用|断开，已应用|读取回 500/.test(label) && !/读取回 500.*读到/.test(label) ? 'R-1' : '';
        t.check(`${label} → 结果不确定（unknown）`, out.actual === 'unknown', `实际 ${out.actual}（批次 ${out.batch?.result}/${out.batch?.reason_code}）`, known);
        if (/断开，已应用/.test(label) && out.actual !== 'unknown') t.observe('OBS-12', `连接中途断开且假 CPA 已应用时，引擎读回见到新数字，记成 ${out.actual}（已生效），不是用例写的结果不确定；只有读回也读不到时才是 unknown。写之后第 1 次读取回 500 的行同理：引擎会再读一次，读到就记已生效。结论为真时写「已生效」没有错，但与 PRD 把「连接中途断开」「读回读不到」一律归入不确定的字面不同`);
        if (/读取回 500/.test(label) && out.actual !== 'unknown') t.observe('OBS-12', '写之后只失败一次的读回，引擎再读一次就读到了，记已生效；失败两次才是 unknown');
      }
      for (const [label, rule, wanted] of [
        ['CPA 明确拒绝 422', { nth: 1, respond: { status: 422 } }, 'refused'],
        ['CPA 明确拒绝 400', { nth: 1, respond: { status: 400 } }, 'refused'],
        ['CPA 明确拒绝 409', { nth: 1, respond: { status: 409 } }, 'refused'],
        ['读回来还是旧数字（skipApply）', { nth: 1, skipApply: true }, 'readback_mismatch'],
      ]) {
        const out = await run(label, wanted, [rule]);
        t.eq(`${label} → ${wanted}（没写进去，一张都没成）`, [out.actual, out.batch?.result], [wanted, 'nothing_written']);
      }
      t.save('classification-table.json', rows);
      t.note(`分类表: ${JSON.stringify(rows.map((row) => [row.label, row.actual, row.record]))}`);
      t.note('写入繁忙与连不上 CPA 两行：见 M-48、M-64（页面类别「一张都没成」，原因 OMC 正忙 / 拆借建议读不到）');
    },
  },
  {
    id: 'M-160',
    title: '重试这张：先读现值，三种结果',
    async run(t) {
      // the literal premise: the second card is uncertain after a bare 8-second delay
      await withEnv({ fixture: 'managedBatch', name: 'm160-literal', enableSwitch: true, env: ENV3 }, async (env) => {
        await env.control.addWriteRule({ nth: 2, delayMs: 8000 });
        const response = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        t.check('用例前提：第二张（c）超时之后结果不确定（unknown）', statusOf(response.json).c === 'unknown', `实际 c = ${statusOf(response.json).c}`, 'R-1');
      });
      // R-4: the page builds the retry body from the result card's old_priority, which is null for a card with
      // no explicit priority (the default state); the backend answers 400 for an explicit null.
      await withEnv({ fixture: 'managedBatch', name: 'm160-r4', enableSwitch: true, env: ENV3 }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { result } = await pageApply(env, browser, RECIPES.untouched('c', 2));
          t.eq('[R-4] 前提：c 结果不确定', statusOf(result.json).c, 'unknown');
          const before = browser.requests.length;
          const retry = await confirmAndCapture(browser.page, { label: '重试这张' });
          const sent = browser.requests.slice(before).filter((request) => request.method === 'POST' && request.url.includes('/lending/apply')).pop();
          t.note(`[R-4] 没设优先级的卡点「重试这张」：请求体 ${sent?.body}；回 HTTP ${retry.status} ${JSON.stringify(retry.json)}；页面 ${retry.dialog?.text.replace(/\n/g, ' / ').slice(0, 200)}`);
          t.check('[R-4] 没设优先级的卡：界面「重试这张」请求成功（HTTP 200）', retry.status === 200, `HTTP ${retry.status}，请求体 ${sent?.body}`, 'R-4');
          t.note('契约允许显式 current_priority:null；这里失败点是服务端回 400，不要求前端必须改发整数。');
          await browser.shot('M-160-r4-retry-400');
        } finally {
          await browser.close();
        }
      });
      // The three branches of the retry rule, through the API with the request the page should send: the card's
      // "now" on the confirm sheet (0) and this batch's target (-20). The page's own retry cannot be used for the
      // rule itself because of R-4 (recorded above); the page-level result text is therefore not tested here.
      const branches = [
        ['分支 1 现值已是本批要设的数', 'landed', async (env) => { await waitFor(async () => (await env.priorities())[NAMES.c] === -20, { timeoutMs: 15_000, label: 'the late write to land' }); }, (since) => patches(since()).length === 0, 'already_applied'],
        ['分支 2 现值仍是清单上的「现在」', 'untouched', async () => {}, (since) => writeSequence(since()).join() === 'codex-demo-c=-20', 'applied'],
        ['分支 3 两者都不是', 'untouched', async (env) => { await env.control.setPriority(NAMES.c, -5); }, (since) => patches(since()).length === 0, 'skipped_changed'],
      ];
      for (const [label, recipe, beforeRetry, expectWrites, wantStatus] of branches) {
        await withEnv({ fixture: 'managedBatch', name: 'm160', enableSwitch: true, env: ENV3 }, async (env) => {
          const pool = await env.pool(POOL);
          const cCard = poolBody(pool).cards.find((card) => card.name === NAMES.c);
          await install(env, RECIPES[recipe]('c', 2));
          const first = await env.api('POST', env.paths.apply, poolBody(pool));
          t.eq(`[${label}] 前提：c 结果不确定`, statusOf(first.json).c, 'unknown');
          await beforeRetry(env);
          await env.control.resetWriteCounters();
          const since = env.mark();
          const retry = await env.api('POST', env.paths.apply, { pool_id: POOL, cards: [{ ...cCard, current_priority: 0, target_priority: -20 }] });
          const card = (retry.json?.cards ?? []).find((entry) => entry.name === NAMES.c);
          t.note(`[${label}] 重试 → ${retry.status} ${retry.json?.result}；c ${JSON.stringify([card?.status, card?.message])}；请求序列 ${since().filter((entry) => /\/credentials(\/fields)?$/.test(entry.path)).map((entry) => (entry.method === 'PATCH' ? 'W' : 'R')).join('')}`);
          const sequence = since().filter((entry) => /\/credentials(\/fields)?$/.test(entry.path)).map((entry) => (entry.method === 'PATCH' ? 'W' : 'R')).join('');
          t.check(`[${label}] 重试前先读现值（第一个凭证请求是列表读取）`, sequence.startsWith('R'), sequence);
          t.check(`[${label}] 写日志符合分支`, expectWrites(since), JSON.stringify(writeSequence(since())));
          t.check(`[${label}] 写体只有 name+priority`, patches(since()).every((entry) => entry.keys.join() === 'name,priority'), '');
          t.eq(`[${label}] c 的状态`, card?.status, wantStatus);
          const adj = (await adjustmentsOf(env)).filter((item) => item.name === NAMES.c);
          if (label.includes('分支 1')) t.check(`[${label}] 记录补一条 success（重试时读到已是 -20），不新增 PATCH`, adj.some((item) => item.result === 'success' && /重试时读到已是 -20/.test(item.reason)), JSON.stringify(adj.map((item) => [item.result, item.reason])));
          if (label.includes('分支 2')) t.check(`[${label}] 超时那次记 uncertain，重试写出新的 success`, adj.map((item) => item.result).sort().join() === 'success,uncertain', JSON.stringify(adj.map((item) => item.result)));
          if (label.includes('分支 3')) t.check(`[${label}] 没有新增写记录（仍只有超时那次 uncertain）`, adj.map((item) => item.result).join() === 'uncertain', JSON.stringify(adj.map((item) => item.result)));
          t.eq(`[${label}] b 没有被顺手写（仍是 0），仍是要改的卡`, [(await env.priorities())[NAMES.b], (await env.pool(POOL)).cards.find((entry) => entry.name === NAMES.b)?.needs_change], [0, true]);
        });
      }
      t.partial = '页面层的重试结果页文字（「这一张已生效，后面 1 张还没写」、c 那一行的写法、页面保留「去设置」与「按推荐配置」）没测：界面「重试这张」被 R-4 挡住，等 R-4 修好后增量复测补；三个分支的引擎行为（先读现值、写不写、记录）已用接口验过';
      t.note(t.partial);
    },
  },
  {
    id: 'M-161',
    title: '撤回对结果不确定的卡：先读现值',
    async run(t) {
      const subs = [
        ['a c 其实已改', 'c', 'landed', async (env) => { await waitFor(async () => (await env.priorities())[NAMES.c] === -20, { timeoutMs: 15_000, label: 'late write' }); }, { sheet: '-20 → 0', writes: ['codex-demo-c=0', 'codex-demo-d=0'], c: 0 }],
        ['b c 没改', 'c', 'untouched', async () => {}, { sheet: '现在已经是写之前的数字，不动它', writes: ['codex-demo-d=0'], c: 0 }],
        ['c c 被别人改成 -5', 'c', 'untouched', async (env) => { await env.control.setPriority(NAMES.c, -5); }, { sheet: '写入之后被改成了 -5，不动它', writes: ['codex-demo-d=0'], c: -5 }],
        ['d 第一张就不确定且其实已改', 'd', 'landed', async (env) => { await waitFor(async () => (await env.client.credentials()).find((file) => file.name === NAMES.d)?.priority === -30, { timeoutMs: 15_000, label: 'late write of d' }); }, { sheet: '-30 → 0', writes: ['codex-demo-d=0'], c: 0 }],
        ['e 第一张不确定且没改', 'd', 'untouched', async () => {}, { sheet: '现在已经是写之前的数字，不动它', writes: [], c: 0 }],
      ];
      for (const [label, which, recipe, beforeRevert, expected] of subs) {
        await withEnv({ fixture: 'managedBatch', name: 'm161', enableSwitch: true, env: ENV3 }, async (env) => {
          const browser = await openBrowser(env);
          try {
            const { page } = browser;
            const nth = which === 'd' ? 1 : 2;
            const { result } = await pageApply(env, browser, RECIPES[recipe](which, nth));
            t.eq(`[${label}] 前提：${which} 结果不确定`, statusOf(result.json)[which], 'unknown');
            await sleep(500);
            await beforeRevert(env);
            const hasRevertButton = result.dialog.buttons.includes('撤回已写的');
            t.check(`[${label}] 「撤回已写的」在（K = 0 时也在）`, hasRevertButton, JSON.stringify(result.dialog.buttons), 'R-3');
            await env.control.resetWriteCounters();
            if (!hasRevertButton) {
              // the page gives no way in: check the same rule through the revert API for this batch
              const preview = await env.api('GET', env.paths.revert(result.json.batch_id));
              const card = (preview.json?.cards ?? []).find((entry) => entry.name === NAMES[which]);
              t.note(`[${label}] 没有按钮；API 预览 ${preview.status} ${JSON.stringify(preview.json?.cards?.map((entry) => [entry.name, entry.status, entry.current_priority, entry.restore_priority, entry.message]))}`);
              const wantStatus = expected.sheet.includes('→ 0') ? 'restore' : expected.sheet.includes('现在已经是') ? 'already_restored' : 'skipped_changed';
              t.eq(`[${label}] 预览里那张不确定的卡按现值判：${wantStatus}`, card?.status, wantStatus);
              const since = env.mark();
              const done = await env.api('POST', env.paths.revert(result.json.batch_id), {});
              t.eq(`[${label}] 执行后写日志（走 API）`, writeSequence(since()).sort(), [...expected.writes].sort());
              t.note(`[${label}] 执行结果 ${done.status} ${done.json?.result}`);
              return;
            }
            const preview = waitFor(async () => true);
            await dialogButton(page, '撤回已写的').click();
            await page.getByRole('dialog').getByRole('button', { name: /确\s*认\s*撤\s*回/ }).waitFor({ timeout: 20_000 });
            const sheet = (await dialogState(page)).text;
            t.note(`[${label}] 撤回确认单: ${sheet.replace(/\n/g, ' / ')}`);
            t.has(`[${label}] 确认单里那张不确定的卡`, rowOf(sheet, NAMES[which]), expected.sheet);
            await preview;
            const since = env.mark();
            await confirmAndCapture(page, { label: '确认撤回', urlPart: '/revert', method: 'POST' });
            t.eq(`[${label}] 执行后写日志`, writeSequence(since()).sort(), [...expected.writes].sort());
            const priorities = await env.priorities();
            t.eq(`[${label}] 不确定那张卡的终态`, priorities[NAMES[which]], which === 'c' ? expected.c : 0);
            if (which === 'c') t.eq(`[${label}] d 恢复成 0`, priorities[NAMES.d], 0);
          } finally {
            await browser.close();
          }
        });
      }
    },
  },
  {
    id: 'M-162',
    title: '加入托管的先配好：结果页同样按五类，没有全部成功不开启',
    async run(t) {
      const attempt = async (name, setup, check, { env: appEnv = ENV3 } = {}) => withEnv({ fixture: 'managedBatch', name: `m162-${name}`, enableSwitch: true, env: appEnv }, async (env) => {
        const pool = await env.pool(POOL);
        const body = joinBody(pool);
        await setup(env);
        const response = await env.api('POST', env.paths.provider('codex'), body);
        const apply = response.json?.applies?.[0];
        const state = await managedState(env);
        await check({ env, response, apply, state, pool });
      });
      await attempt('a', async () => {}, async ({ response, apply, state }) => {
        t.eq('a 全部成功：200、applies[0].result success', [response.status, apply?.result], [200, 'success']);
        t.eq('a 开启：托管中（running），原因 joined', [state, response.json?.managed?.reason_code], ['running', 'joined']);
      });
      await attempt('b', async (env) => { await env.control.addWriteRule({ nth: 2, respond: { status: 422 } }); }, async ({ apply, state, env }) => {
        t.eq('b 写了一半：applies[0].result partial，不开启（托管仍是未托管）', [apply?.result, state], ['partial', 'not_managed']);
        t.check('b 已写的保留、可撤回', (await env.pool(POOL)).revert_available === true, '');
      });
      await attempt('c-literal', async (env) => { await env.control.addWriteRule({ nth: 2, delayMs: 8000 }); }, async ({ apply, state }) => {
        t.check('c 结果不确定（字面造法）：第二张 unknown', (apply?.cards ?? []).find((card) => card.name === NAMES.c)?.status === 'unknown', `实际 ${JSON.stringify(statusOf(apply))}`, 'R-1');
        t.eq('c 不开启', state, 'not_managed');
      });
      await attempt('c-variant', async (env) => { await install(env, RECIPES.landed('c', 2)); }, async ({ apply, state }) => {
        t.eq('c′ 结果不确定（读回读不到的变体）：第二张 unknown', statusOf(apply).c, 'unknown');
        t.eq('c′ 不开启', state, 'not_managed');
      });
      await attempt('d-literal', async (env) => { await env.control.addWriteRule({ nth: 1, respond: { status: 500 } }); }, async ({ apply, state }) => {
        t.check('d 第一张就不确定（字面造法）：unknown', (apply?.cards ?? []).find((card) => card.name === NAMES.d)?.status === 'unknown', `实际 ${JSON.stringify(statusOf(apply))}`, 'R-1');
        t.eq('d 不开启', state, 'not_managed');
      });
      await attempt('e', async (env) => { await env.control.addWriteRule({ nth: 1, respond: { status: 422 } }); }, async ({ apply, state }) => {
        t.eq('e 一张都没成：nothing_written，不开启', [apply?.result, state], ['nothing_written', 'not_managed']);
      });
      await attempt('f', async (env) => { await env.control.setPriority(NAMES.c, -5); }, async ({ apply, state, env }) => {
        t.eq('f 写前核对跳过 c：其余照常（c skipped_changed）', statusOf(apply).c, 'skipped_changed');
        t.eq('f 不开启（请求里的每一张卡都已生效才算全部成功）', state, 'not_managed');
        const pool = await env.pool(POOL);
        const retry = await env.api('POST', env.paths.apply, { pool_id: POOL, cards: poolBody(pool).cards.filter((card) => card.name === NAMES.c) });
        t.eq('f 单张重试成功之后也不会静默开启托管', [retry.json?.result, await managedState(env)], ['success', 'not_managed']);
      });
      await attempt('g', async (env) => { await env.control.setPriority(NAMES.c, 5); }, async ({ apply, state }) => {
        t.check('g 建议变了：没有一张写成，c 跳过、b/d 建议变了', apply?.result === 'nothing_written' && statusOf(apply).b === 'skipped_advice_changed', JSON.stringify(statusOf(apply)));
        t.eq('g 不开启', state, 'not_managed');
      });
      t.partial = '子场景里「经界面点加入托管」：被 F-1 阻塞（界面请求体多带 configure_first，真后端回 400），改用 API 加入；结果页的按钮与逐行文字（界面）因此未测';
      t.note(t.partial);
    },
  },
];
