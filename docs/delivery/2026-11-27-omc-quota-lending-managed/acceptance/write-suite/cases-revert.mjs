// Revert bar, managed guard, revert concurrency and the buttons after a half write: M-72 ... M-76.
import { withEnv, waitFor } from './env.mjs';
import { cjk, patches, poolBody, writeSequence } from './lib.mjs';
import { cardRows, confirmAndCapture, dialogButton, dialogState, openApply, openBrowser } from './browser.mjs';
import { flowF } from './cases-record.mjs';

const POOL = 'codex:pro';
const LOOP_ENV = { OMCPA_LENDING_LOOP_INTERVAL: '5s', OMCPA_LENDING_POOL_INTERVAL: '1m' };
const NAMES = { b: 'codex-demo-b.json', c: 'codex-demo-c.json', d: 'codex-demo-d.json' };
const lastLine = (value) => String(value ?? '').split(String.fromCharCode(10)).pop();
const rowOf = (text, name) => {
  const lines = String(text).split('\n').map((line) => line.trim());
  const at = lines.findIndex((line) => line === name);
  return at < 0 ? '' : lines.slice(at + 1, at + 3).join(' ');
};
const statusOf = (body) => Object.fromEntries((body?.cards ?? []).map((card) => [card.name.replace('codex-demo-', '').replace('.json', ''), card.status]));
const adjustmentsOf = async (env) => (await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? [];
const SINGLE_SAVE = '/api/v1/management/auth-files/fields';
const prioritiesOf = async (env, names) => {
  const all = await env.priorities();
  return names.map((name) => all[name]);
};

// Hold the shared write gate with the console's own single-card save (a note write: it cannot
// touch any priority). Wrapped on purpose: returning the bare promise would make the caller wait.
async function holdWriteGate(env, { name = 'codex-demo-b.json', delayMs = 9000 } = {}) {
  await env.control.addWriteRule({ fields: ['note'], delayMs });
  const since = env.mark();
  const single = env.api('PATCH', SINGLE_SAVE, { name, note: 's18-revert-busy' });
  await waitFor(() => patches(since()).length >= 1, { timeoutMs: 15_000, label: 'the single save to reach the fake CPA' });
  return { single };
}


// Flow F ending in failed state. The initial join consumes write #1; #2 and #3 refuse b.
// This creates no written automatic snapshot, so the older join batch remains revertible.
async function flowFFailed(env, t, { settleSeconds = 70 } = {}) {
  const pool = await env.pool(POOL);
  const joinBody = { cards: poolBody(pool).cards.map((card) => ({ pool_id: pool.id, ...card })) };
  const joined = await env.api('POST', env.paths.provider('codex'), joinBody);
  t.check('流程F（出错态）1 加入托管 200', joined.status === 200, joined.text.slice(0, 300));
  const joinedAt = Date.now();
  await waitFor(() => Date.now() - joinedAt >= settleSeconds * 1000, { timeoutMs: (settleSeconds + 10) * 1000, intervalMs: 1000, label: 'pool interval to pass' });
  await env.control.advanceClock(1.5 * 86_400_000 + 60_000);
  await env.refresh();
  await waitFor(() => Date.now() - joinedAt >= (settleSeconds + 16) * 1000, { timeoutMs: 40_000, intervalMs: 1000, label: 'three ticks after reading 1' });
  // #2 is the loop's first write (b), #3 its retry; write #1 was the join.
  await env.control.addWriteRule({ nth: 2, respond: { status: 422 } });
  await env.control.addWriteRule({ nth: 3, respond: { status: 422 } });
  const since = env.mark();
  await env.refresh();
  const state = await waitFor(async () => {
    const entry = ((await env.api('GET', env.paths.managed)).json?.providers ?? []).find((item) => item.provider === 'codex');
    return entry?.state === 'failed' ? entry : null;
  }, { timeoutMs: 120_000, intervalMs: 1000, label: 'the managed loop to fail' });
  t.note(`流程F（出错态）写日志: ${writeSequence(since()).join(' ')}；状态 ${state.state}/${state.reason_code}`);
  return state;
}

export const cases = [
  {
    id: 'M-73',
    title: '托管中不能撤回，暂停或退出之后可以',
    async run(t) {
      // a: manual batch, then join, then pause
      await withEnv({ fixture: 'managedProviders', name: 'm73-pause', enableSwitch: true }, async (env) => {
        const pool = (await env.pools()).find((entry) => entry.provider === 'commandcode');
        const applied = await env.api('POST', env.paths.apply, poolBody(pool));
        t.eq('a 先备一个手动批次（commandcode）', applied.json?.result, 'success');
        const joined = await env.api('POST', env.paths.provider('commandcode'), { cards: [] });
        t.check('a 加入托管：running / joined（没有要改的卡）', joined.status === 200 && joined.json?.managed?.state === 'running' && joined.json?.managed?.reason_code === 'joined', `${joined.status} ${joined.text.slice(0, 300)}`);
        const since = env.mark();
        const preview = await env.api('GET', env.paths.revert(applied.json.batch_id));
        t.check('a 托管中预览回 409 lending_managed_active，带 provider 与 state', preview.status === 409 && preview.json?.code === 'lending_managed_active' && preview.json?.provider === 'commandcode' && preview.json?.state === 'running', `${preview.status} ${preview.text}`);
        const execute = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        t.check('a 托管中执行回 409 lending_managed_active', execute.status === 409 && execute.json?.code === 'lending_managed_active', `${execute.status} ${execute.text}`);
        t.eq('a 托管中没有任何写', patches(since()).length, 0);
        const browser = await openBrowser(env);
        try {
          await browser.goLending();
          t.eq('a 托管中撤回条不显示', await browser.page.locator('[data-lending-revert-bar]').count(), 0);
          await browser.shot('M-73-managed-no-bar');
          const paused = await env.api('POST', env.paths.provider('commandcode', 'pause'));
          t.eq('a 点「暂停」200', paused.status, 200);
          await browser.page.reload();
          await browser.page.waitForLoadState('networkidle').catch(() => {});
          await browser.page.locator('[data-lending-revert-bar]').waitFor({ timeout: 20_000 });
          t.has('a 暂停后撤回条出现', (await browser.page.locator('[data-lending-revert-bar]').innerText()).replace(/\s+/g, ' '), '撤回');
          await browser.shot('M-73-paused-bar');
        } finally {
          await browser.close();
        }
        const again = await env.api('GET', env.paths.revert(applied.json.batch_id));
        t.check('a 暂停后预览 200', again.status === 200, `${again.status} ${again.text.slice(0, 200)}`);
        const done = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        t.eq('a 暂停后撤回成功', done.json?.result, 'success');
        t.eq('a 恢复成 0', (await env.priorities())['commandcode-demo-b.json'], 0);
      });
      // b: exit the managed hosting, then revert
      await withEnv({ fixture: 'managedProviders', name: 'm73-exit', enableSwitch: true }, async (env) => {
        const pool = (await env.pools()).find((entry) => entry.provider === 'commandcode');
        const applied = await env.api('POST', env.paths.apply, poolBody(pool));
        const joined = await env.api('POST', env.paths.provider('commandcode'), { cards: [] });
        t.check('b 前提：写入与加入托管', [applied.json?.result, joined.json?.managed?.state], ['success', 'running']);
        const exited = await env.api('DELETE', env.paths.provider('commandcode'));
        t.check('b 退出托管 200', [exited.status, exited.json?.managed?.state], [200, 'not_managed']);
        const preview = await env.api('GET', env.paths.revert(applied.json.batch_id));
        t.check('b 退出后预览 200（有效期内仍可撤回）', preview.status === 200, `${preview.status} ${preview.text.slice(0, 200)}`);
        const since = env.mark();
        const done = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        t.eq('b 退出后撤回成功并恢复', [done.json?.result, writeSequence(since()), (await env.priorities())['commandcode-demo-b.json']], ['success', ['commandcode-demo-b=0'], 0]);
      });
      t.note('用例写的是 claude 池；Claude 池没有建议（已知：C1），改用 managedProviders 里的 commandcode 池');
    },
  },
  {
    id: 'M-74',
    title: '撤回遇到写入繁忙与同池并发',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm74', enableSwitch: true }, async (env) => {
        const applied = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        t.eq('前提：写完三张', [applied.json?.result, applied.json?.counts?.applied], ['success', 3]);
        const { single } = await holdWriteGate(env);
        const busy = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        t.check('占着写锁时撤回执行回 503 write_busy，约 5 秒', busy.status === 503 && busy.json?.code === 'write_busy' && busy.ms >= 4500 && busy.ms <= 7000, `${busy.status} ${busy.text} ${busy.ms}ms`);
        t.eq('什么都没恢复（三张仍是写进去的数）', await prioritiesOf(env, ['codex-demo-d.json', 'codex-demo-c.json', 'codex-demo-b.json']), [-30, -20, -10]);
        const saved = await single;
        t.eq('占用写锁的单张保存最终成功', saved.status, 200);
        await env.control.addWriteRule({ delayMs: 1500, times: 0 });
        const since = env.mark();
        const first = env.api('POST', env.paths.revert(applied.json.batch_id), {});
        await waitFor(() => patches(since()).length >= 1, { timeoutMs: 20_000, label: 'the first revert to start writing' });
        const second = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        const firstDone = await first;
        t.check('并发第二个回 409 lending_batch_busy，带 active_batch_id', second.status === 409 && second.json?.code === 'lending_batch_busy' && Boolean(second.json?.active_batch_id), `${second.status} ${second.text}`);
        t.eq('active_batch_id 就是第一个撤回批次', second.json?.active_batch_id, firstDone.json?.batch_id);
        t.eq('第一个正常恢复', firstDone.json?.result, 'success');
        t.eq('没有重复写：三次恢复', writeSequence(since()).sort(), ['codex-demo-b=0', 'codex-demo-c=0', 'codex-demo-d=0']);
        t.eq('三张都回到 0', await prioritiesOf(env, ['codex-demo-d.json', 'codex-demo-c.json', 'codex-demo-b.json']), [0, 0, 0]);
      });
    },
  },
  {
    id: 'M-75',
    title: '撤回批次本身不能再撤回；同一批次再撤回不重复写',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm75', enableSwitch: true }, async (env) => {
        const applied = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        const reverted = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        t.eq('前提：写完并撤回一次', reverted.json?.result, 'success');
        const revertBatchId = reverted.json?.batch_id;
        t.check('撤回响应带 revert_of_batch_id 与新的批次号', reverted.json?.revert_of_batch_id === applied.json?.batch_id && Boolean(revertBatchId) && revertBatchId !== applied.json?.batch_id, reverted.text.slice(0, 300));
        const since = env.mark();
        const previewRevert = await env.api('GET', env.paths.revert(revertBatchId));
        t.check('对撤回批次预览回 409 revert_not_allowed', previewRevert.status === 409 && previewRevert.json?.code === 'revert_not_allowed', `${previewRevert.status} ${previewRevert.text}`);
        const executeRevert = await env.api('POST', env.paths.revert(revertBatchId), {});
        t.check('对撤回批次执行回 409 revert_not_allowed', executeRevert.status === 409 && executeRevert.json?.code === 'revert_not_allowed', `${executeRevert.status} ${executeRevert.text}`);
        const previewOld = await env.api('GET', env.paths.revert(applied.json.batch_id));
        t.check('对原批次再预览：200、三张 already_restored', previewOld.status === 200 && (previewOld.json?.cards ?? []).length === 3 && previewOld.json.cards.every((card) => card.status === 'already_restored'), `${previewOld.status} ${previewOld.text.slice(0, 300)}`);
        const executeOld = await env.api('POST', env.paths.revert(applied.json.batch_id), {});
        t.check('对原批次再执行：没有 PATCH、批次 nothing_written', patches(since()).length === 0 && executeOld.json?.result === 'nothing_written', `${executeOld.status} ${executeOld.json?.result} ${executeOld.text.slice(0, 200)}`);
        const missing = '00000000-0000-4000-8000-000000000000';
        const preview404 = await env.api('GET', env.paths.revert(missing));
        const execute404 = await env.api('POST', env.paths.revert(missing), {});
        t.check('不存在的批次：预览与执行都回 404 lending_batch_not_found', preview404.status === 404 && preview404.json?.code === 'lending_batch_not_found' && execute404.status === 404 && execute404.json?.code === 'lending_batch_not_found', `${preview404.status} ${preview404.text} / ${execute404.status} ${execute404.text}`);
      });
    },
  },
  {
    id: 'M-76',
    title: '写了一半之后的三个按钮',
    async run(t) {
      const halfRule = { nth: 3, respond: { status: 422 } };
      const openHalfResult = async (env, browser) => {
        await browser.goLending();
        await openApply(browser.page);
        await env.control.addWriteRule(halfRule);
        const result = await confirmAndCapture(browser.page);
        const halfStatus = statusOf(result.json);
        t.eq('前提：写了 d、c，b 被 422 拒绝', [result.json?.result, halfStatus.d, halfStatus.c, halfStatus.b], ['partial', 'applied', 'applied', 'refused']);
        t.eq('前提：结果页有「先放着」「撤回已写的」「重试失败的那张」', ['先放着', '撤回已写的', '重试失败的那张'].every((name) => result.dialog.buttons.includes(name)), true);
        return result;
      };
      await withEnv({ fixture: 'managedBatch', name: 'm76-a', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await openHalfResult(env, browser);
          // R-4 first: the page's own retry of b (old number 0 -> null in the body)
          const before = browser.requests.length;
          const uiRetry = await confirmAndCapture(page, { label: '重试失败的那张' });
          const sent = browser.requests.slice(before).filter((request) => request.method === 'POST' && request.url.includes('/lending/apply')).pop()?.body;
          t.note(`a 点「重试失败的那张」：请求体 ${sent}；回 HTTP ${uiRetry.status} ${JSON.stringify(uiRetry.json)}`);
          t.check('a 界面「重试失败的那张」请求成功（HTTP 200）', uiRetry.status === 200, `HTTP ${uiRetry.status}，请求体 ${sent}`, 'R-4');
          await browser.shot('M-76-retry-400');
          // the same retry through the API, with the number the page showed (0)
          const since = env.mark();
          const retry = await env.api('POST', env.paths.apply, { pool_id: POOL, cards: [{ auth_index: 'auth-lend-batch-b', name: NAMES.b, current_priority: 0, target_priority: -10 }] });
          t.check('a 接口重试 b：先读现值再写，result success', retry.json?.result === 'success' && statusOf(retry.json).b === 'applied', `${retry.status} ${retry.text.slice(0, 200)}`);
          t.eq('a 这次重试只有一次 PATCH（d、c、b 被拒那次之外）', writeSequence(since()), ['codex-demo-b=-10']);
          t.eq('a 写体只有 name+priority', patches(since()).every((entry) => entry.keys.join() === 'name,priority'), true);
          const adjusted = await adjustmentsOf(env);
          t.check('a 调节记录里 b 有一条失败、重试后有一条成功', adjusted.some((item) => item.name === NAMES.b && item.result === 'success') && adjusted.some((item) => item.name === NAMES.b && item.result !== 'success'), JSON.stringify(adjusted.map((item) => [item.name, item.result])));
          t.eq('a b 最终是 -10，d、c 仍是 -30、-20', [(await env.priorities())[NAMES.b], (await env.priorities())[NAMES.d], (await env.priorities())[NAMES.c]], [-10, -30, -20]);
          t.partial = 'a 的界面重试被 R-4 挡住：结果页文字（「写好了」、逐行「已生效」、「后面 N 张还没写」不再出现）未测；引擎行为（先读现值、只写 b、记录）已用接口验过';
        } finally {
          await browser.close();
        }
      });
      await withEnv({ fixture: 'managedBatch', name: 'm76-b', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await openHalfResult(env, browser);
          await dialogButton(page, '撤回已写的').click();
          await page.getByRole('dialog').getByRole('button', { name: /确\s*认\s*撤\s*回/ }).waitFor({ timeout: 20_000 });
          const sheet = (await dialogState(page)).text;
          t.note(`b 撤回确认单: ${sheet.replace(/\n/g, ' / ')}`);
          t.has('b 确认单列 d（−30 → 0）', rowOf(sheet, NAMES.d), '-30 → 0');
          t.has('b 确认单列 c（−20 → 0）', rowOf(sheet, NAMES.c), '-20 → 0');
          t.check('b 确认单里 b 标「这张这次没写」（契约 3.2 skipped_not_written），c、d 是恢复行', rowOf(sheet, NAMES.b).includes('这张这次没写'), sheet.split(String.fromCharCode(10)).join(' / ').slice(0, 300));
          t.observe('OBS-13', '用例 M-76 b 说「b 本来就没写，不在清单里」；实现把 b 也列进撤回确认单并标「这张这次没写」，与契约 3.2 的 skipped_not_written（「这一批没写这张」）一致，PRD 未要求隐藏；按契约视为正确，建议用例订正');
          const since = env.mark();
          const done = await confirmAndCapture(page, { label: '确认撤回', urlPart: '/revert', method: 'POST' });
          t.eq('b 撤回成功', done.json?.result, 'success');
          t.eq('b 写日志多两次恢复（d、c 回 0）', writeSequence(since()).sort(), ['codex-demo-c=0', 'codex-demo-d=0']);
          t.eq('b b 没被写', (await env.priorities())[NAMES.b], 0);
          t.eq('b 没有可恢复的卡后撤回条消失', await page.locator('[data-lending-revert-bar]').count(), 0);
        } finally {
          await browser.close();
        }
      });
      await withEnv({ fixture: 'managedBatch', name: 'm76-c', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await openHalfResult(env, browser);
          await dialogButton(page, '先放着').click();
          await page.getByRole('dialog').waitFor({ state: 'detached', timeout: 20_000 }).catch(() => {});
          const rows = Object.fromEntries((await cardRows(page)).map((row) => [row.name, row]));
          t.eq('c 页面按读回更新：d 现在 -30、c 现在 -20', [lastLine(rows[NAMES.d]?.now), lastLine(rows[NAMES.c]?.now)], ['-30', '-20']);
          t.eq('c b 仍有「去设置」', rows[NAMES.b]?.go, true);
          const bar = await page.locator('[data-lending-revert-bar]').innerText().catch(() => '');
          t.has('c 撤回条保留，指向这一次（2 张）', bar.replace(/\s+/g, ' '), '刚刚按推荐配置了 2 张 · 撤回');
          await browser.shot('M-76-after-leave');
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-72',
    title: '撤回条的位置、持久与指向',
    async run(t) {
      // A: manual batch on managedBatch
      await withEnv({ fixture: 'managedBatch', name: 'm72a', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          await openApply(page);
          const applied = await confirmAndCapture(page);
          t.eq('A 写完', applied.json?.result, 'success');
          const barInfo = () => page.evaluate(() => {
            const bar = document.querySelector('[data-lending-revert-bar]');
            if (!bar) return null;
            const prev = bar.previousElementSibling;
            return { text: bar.innerText.replace(/\s+/g, ' ').trim(), source: bar.getAttribute('data-lending-revert-source'), prev: prev ? prev.innerText.replace(/\s+/g, ' ').slice(0, 60) : null };
          });
          const bar = await barInfo();
          t.note(`A 撤回条: ${JSON.stringify(bar)}`);
          t.check('A 撤回条在池标题行的下一条（前一个兄弟是标题行）', /^codex · Pro/.test(bar?.prev ?? ''), JSON.stringify(bar));
          t.eq('A 手动批次写「刚刚按推荐配置了 3 张 · 撤回」', bar?.text, '刚刚按推荐配置了 3 张 · 撤回');
          t.eq('A 来源 manual', bar?.source, 'manual');
          await page.reload();
          await page.locator('[data-lending-revert-bar]').waitFor({ timeout: 20_000 });
          t.eq('A 刷新后撤回条仍在', (await barInfo())?.text, '刚刚按推荐配置了 3 张 · 撤回');
          await env.restartApp();
          await browser.goLending();
          const afterRestart = await barInfo();
          t.eq('A 重启应用后撤回条仍在（快照落库）', afterRestart?.text, '刚刚按推荐配置了 3 张 · 撤回');
          await browser.shot('M-72-after-restart');
          await page.locator('[data-lending-revert-bar]').getByRole('button').first().click();
          await page.getByRole('dialog').waitFor({ timeout: 20_000 });
          const sheet = (await dialogState(page)).text;
          t.has('A 撤回确认单列这次写的卡', sheet, NAMES.b);
          await dialogButton(page, '取消').click();
          t.eq('A 取消后撤回条仍在', await page.locator('[data-lending-revert-bar]').count(), 1);
          await page.locator('[data-lending-revert-bar]').getByRole('button').first().click();
          await page.getByRole('dialog').getByRole('button', { name: /确\s*认\s*撤\s*回/ }).waitFor({ timeout: 20_000 });
          const reverted = await confirmAndCapture(page, { label: '确认撤回', urlPart: '/revert', method: 'POST' });
          t.eq('A 撤回成功', reverted.json?.result, 'success');
          t.eq('A 整批撤回后撤回条消失', await page.locator('[data-lending-revert-bar]').count(), 0);
          await page.getByRole('dialog').locator('button').filter({ hasText: cjk('关闭') }).first().click();
          await openApply(page);
          const second = await confirmAndCapture(page);
          t.eq('A 再按推荐配置写一次', second.json?.result, 'success');
          t.eq('A 撤回条重新出现，指向最新一次', (await barInfo())?.text, '刚刚按推荐配置了 3 张 · 撤回');
          await dialogButton(page, '完成').click();
          await page.locator('[data-lending-revert-bar]').getByRole('button').first().click();
          await page.getByRole('dialog').waitFor({ timeout: 20_000 });
          const latestSheet = (await dialogState(page)).text;
          t.check('A 点撤回读确认单：卡是这次写的（d −30 → 0、c −20 → 0、b −10 → 0）', rowOf(latestSheet, NAMES.d).includes('-30 → 0') && rowOf(latestSheet, NAMES.c).includes('-20 → 0') && rowOf(latestSheet, NAMES.b).includes('-10 → 0'), latestSheet.replace(/\n/g, ' / ').slice(0, 300));
          await dialogButton(page, '取消').click();
          await env.control.setPriority(NAMES.d, -5);
          await env.control.setPriority(NAMES.c, -5);
          await env.control.setPriority(NAMES.b, -5);
          await page.reload();
          await page.waitForLoadState('networkidle').catch(() => {});
          t.eq('A 现值都已被改、没有一张还能恢复时撤回条不显示', await page.locator('[data-lending-revert-bar]').count(), 0);
          await browser.shot('M-72-all-changed');
        } finally {
          await browser.close();
        }
      });
      // B: managedFlip, an automatic batch through flow F
      await withEnv({ fixture: 'managedFlip', name: 'm72b', enableSwitch: true, env: LOOP_ENV }, async (env) => {
        await flowF(env, t);
        const managedPool = await env.pool(POOL);
        t.eq('B 托管中 revert_available 为 false、没有 revert_batch_id', [managedPool.revert_available, Boolean(managedPool.revert_batch_id)], [false, false]);
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          t.eq('B 托管中撤回条不显示', await page.locator('[data-lending-revert-bar]').count(), 0);
          const paused = await env.api('POST', env.paths.provider('codex', 'pause'));
          t.check('B 点「暂停」200', paused.status === 200, `${paused.status} ${paused.text.slice(0, 200)}`);
          await page.reload();
          await page.locator('[data-lending-revert-bar]').waitFor({ timeout: 20_000 });
          const barText = () => page.evaluate(() => {
            const bar = document.querySelector('[data-lending-revert-bar]');
            return bar ? { text: bar.innerText.replace(/\s+/g, ' ').trim(), source: bar.getAttribute('data-lending-revert-source') } : null;
          });
          const pausedBar = await barText();
          t.eq('B 暂停后显示「最近一次调节 · 撤回」，来源 auto', [pausedBar?.text, pausedBar?.source], ['最近一次调节 · 撤回', 'auto']);
          const pausedPool = await env.pool(POOL);
          t.check('B 暂停后 revert_batch_id 与到期时刻有值', Boolean(pausedPool.revert_batch_id) && Number.isInteger(pausedPool.revert_expires_at_ms), JSON.stringify({ revert_batch_id: pausedPool.revert_batch_id, expires: pausedPool.revert_expires_at_ms }));
          const preview = await env.api('GET', env.paths.revert(pausedPool.revert_batch_id));
          t.check('B 撤回条指向的批次预览 200 且有可恢复的卡', preview.status === 200 && (preview.json?.cards ?? []).some((card) => card.status === 'restore'), preview.text.slice(0, 300));
          const exited = await env.api('DELETE', env.paths.provider('codex'));
          t.check('B 退出托管 200', [exited.status, exited.json?.managed?.state], [200, 'not_managed']);
          await page.reload();
          await page.locator('[data-lending-revert-bar]').waitFor({ timeout: 20_000 });
          t.eq('B 退出托管后仍显示「最近一次调节 · 撤回」', (await barText())?.text, '最近一次调节 · 撤回');
          await browser.shot('M-72-auto-bar');
        } finally {
          await browser.close();
        }
      });
      // B continued: the failed state (M-101 recipe); the status bar and the revert bar point at the same batch
      await withEnv({ fixture: 'managedFlip', name: 'm72b-failed', enableSwitch: true, env: LOOP_ENV }, async (env) => {
        const state = await flowFFailed(env, t);
        t.eq('B（出错态）状态 failed / write_failed', [state.state, state.reason_code], ['failed', 'write_failed']);
        const failedPool = await env.pool(POOL);
        t.check('B（出错态）revert_batch_id 有值', Boolean(failedPool.revert_batch_id), JSON.stringify({ revert_batch_id: failedPool.revert_batch_id }));
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const statusText = (await page.locator('[data-lending-managed-bar]').innerText().catch(() => '')).replace(/\s+/g, ' ');
          t.note(`B（出错态）状态条: ${statusText.slice(0, 200)}`);
          t.has('B（出错态）状态条写「已暂停」与「出错」', statusText, '已暂停');
          t.has('B（出错态）状态条写「出错」', statusText, '出错');
          t.eq('B（出错态）撤回条显示', await page.locator('[data-lending-revert-bar]').count(), 1);
          await page.locator('[data-lending-revert-bar]').getByRole('button').first().click();
          await page.getByRole('dialog').waitFor({ timeout: 20_000 });
          const fromBar = (await dialogState(page)).text;
          await dialogButton(page, '取消').click();
          await page.locator('[data-lending-managed-action="revert"]').click();
          await page.getByRole('dialog').waitFor({ timeout: 20_000 });
          const fromStatus = (await dialogState(page)).text;
          await dialogButton(page, '取消').click();
          t.eq('B（出错态）状态条「撤回上次调节」与撤回条的确认单一致（同一批次）', fromStatus, fromBar);
          t.note(`出错样本的 b 两次都被拒，循环没有已写卡，因此撤回入口仍指向先配好的 a，不是批次选择缺陷；确认单：${fromBar.split(String.fromCharCode(10)).join(' / ').slice(0, 160)}`);
          const preview = await env.api('GET', env.paths.revert(failedPool.revert_batch_id));
          t.check('B（出错态）revert_batch_id 指向的预览 200', preview.status === 200, preview.text.slice(0, 200));
          await browser.shot('M-72-failed-bar');
        } finally {
          await browser.close();
        }
      });
    },
  },
];
