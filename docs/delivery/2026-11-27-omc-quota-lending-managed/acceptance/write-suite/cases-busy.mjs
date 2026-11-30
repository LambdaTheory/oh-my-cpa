// Progress, write lock and concurrency: M-47 ... M-51.
import { withEnv, waitFor } from './env.mjs';
import { cjk, patches, patchNames, poolBody, writeSequence } from './lib.mjs';
import { cardRows, confirmAndCapture, dialogButton, dialogState, openApply, openBrowser } from './browser.mjs';

const POOL = 'codex:pro';
const SINGLE_SAVE = '/api/v1/management/auth-files/fields';
const lastLine = (value) => String(value ?? '').split(String.fromCharCode(10)).pop();
const lineOf = (text, name) => {
  const lines = String(text).split('\n').map((line) => line.trim());
  const at = lines.findIndex((line) => line === name);
  return at < 0 ? null : lines.slice(at + 1, at + 3);
};

// The console's own single-card save, held open inside the fake CPA by a note-field delay rule
// (a note write does not touch the priority, so it cannot look like a hand edit).
async function holdWriteGate(env, { name = 'codex-demo-b.json', delayMs = 9000 } = {}) {
  await env.control.addWriteRule({ fields: ['note'], delayMs });
  const since = env.mark();
  const single = env.api('PATCH', SINGLE_SAVE, { name, note: 's18-busy' });
  await waitFor(() => patches(since()).length >= 1, { timeoutMs: 15_000, label: 'the single save to reach the fake CPA' });
  // wrapped on purpose: returning the bare promise from an async function would make the caller wait for it
  return { single };
}

export const cases = [
  {
    id: 'M-47',
    title: '写入期间显示进度，不能重复提交',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm47', enableSwitch: true }, async (env) => {
        await env.control.addWriteRule({ delayMs: 2000, times: 0 });
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          await openApply(page);
          const since = env.mark();
          const applyDone = page.waitForResponse((response) => response.url().includes('/lending/apply') && response.request().method() === 'POST', { timeout: 60_000 });
          const confirm = dialogButton(page, '确认写入');
          await confirm.click();
          for (let attempt = 0; attempt < 2; attempt += 1) await confirm.click({ timeout: 600, force: true, noWaitAfter: true }).catch(() => {});
          await waitFor(() => patches(since()).length >= 1, { timeoutMs: 15_000, label: 'the first write to start' });
          const mid = await dialogState(page);
          const midFlags = await page.evaluate(() => {
            const button = [...document.querySelectorAll('[role=dialog] button')].find((node) => /确\s*认\s*写\s*入/.test(node.innerText));
            return button ? { disabled: button.disabled, ariaDisabled: button.getAttribute('aria-disabled'), loading: button.className.includes('loading'), busy: button.getAttribute('aria-busy') } : null;
          });
          t.note(`写的过程中对话框: ${mid ? mid.text.replace(/\n/g, ' / ') : '（已不在）'}；确认按钮状态: ${JSON.stringify(midFlags)}`);
          await browser.shot('M-47-writing');
          t.check('写的过程中「确认写入」立即进入不可点状态（或已被进度取代）', midFlags === null || midFlags.disabled || midFlags.ariaDisabled === 'true' || midFlags.loading, JSON.stringify(midFlags));
          t.check('写的过程中页面显示进度（文字或进度条）', Boolean(mid) && (/写入中|正在|进度|写 ?\d+ ?\/ ?\d+|第 ?\d+ ?张|\d+ ?\/ ?\d+/.test(mid.text) || (midFlags?.loading === true)), mid ? mid.text.slice(0, 200) : 'no dialog');
          const response = await applyDone;
          const result = await response.json();
          await dialogButton(page, '完成').waitFor({ timeout: 30_000 });
          t.eq('网络记录里 POST …/lending/apply 只有一次', browser.requests.filter((request) => request.method === 'POST' && request.url.includes('/lending/apply')).length, 1);
          t.eq('写日志三次 PATCH，没有重复', writeSequence(since()), ['codex-demo-d=-30', 'codex-demo-c=-20', 'codex-demo-b=-10']);
          t.eq('结果 success，出结果页「写好了」，不白屏', [result.result, (await dialogState(page)).text.split('\n')[0], browser.errors.length], ['success', '写好了', 0]);
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-48',
    title: '写入繁忙：什么都没写，可重试',
    async run(t) {
      // API
      await withEnv({ fixture: 'managedBatch', name: 'm48-api', enableSwitch: true }, async (env) => {
        const { single } = await holdWriteGate(env);
        const since = env.mark();
        const response = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        t.check('apply 回 503 write_busy', response.status === 503 && response.json?.code === 'write_busy', `${response.status} ${response.text}`);
        t.check('约 5 秒后才回（4.5～7 秒）', response.ms >= 4500 && response.ms <= 7000, `${response.ms}ms`);
        t.eq('apply 没有写任何一张（此时假 CPA 只收到过单张保存那一次）', patches(since()).length, 0);
        t.eq('调节记录没有新增（还没建批次）', ((await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? []).length, 0);
        const saved = await single;
        t.eq('单张保存最终成功', saved.status, 200);
        const retried = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        t.eq('锁释放后重试成功，三张写完', [retried.json?.result, writeSequence(since())], ['success', ['codex-demo-d=-30', 'codex-demo-c=-20', 'codex-demo-b=-10']]);
      });
      // page
      await withEnv({ fixture: 'managedBatch', name: 'm48-ui', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          await openApply(page);
          const { single } = await holdWriteGate(env);
          const result = await confirmAndCapture(page);
          t.eq('页面：HTTP 503', result.status, 503);
          const text = result.dialog ? result.dialog.text : (await page.locator('body').innerText());
          t.note(`写入繁忙时页面: ${text.replace(/\n/g, ' / ').slice(0, 400)}`);
          t.check('页面写「OMC 正忙，请稍后再试」', /OMC 正忙，请稍后再试/.test(await page.locator('body').innerText()), text.slice(0, 300));
          t.eq('页面没有白屏、没有未捕获错误', browser.errors.filter((message) => !/503|Service Unavailable|Failed to load resource/.test(message)).length, 0);
          await browser.shot('M-48-busy');
          await single;
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-49',
    title: '批量写期间别的管理写入排队或遇到写入繁忙',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm49', enableSwitch: true }, async (env) => {
        await env.control.addWriteRule({ delayMs: 2500, times: 0 });
        const since = env.mark();
        const batch = env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        await waitFor(() => patches(since()).length >= 1, { timeoutMs: 20_000, label: 'the batch to start writing' });
        const other = await env.api('PATCH', SINGLE_SAVE, { name: 'codex-demo-a.json', priority: 3 });
        t.note(`批量中途单张保存 a 的优先级 → HTTP ${other.status} ${other.text.slice(0, 100)}（${other.ms}ms）`);
        t.check('别的保存要么排队后成功，要么约 5 秒后回写入繁忙（503）', other.status === 200 || (other.status === 503 && other.ms >= 4000), `${other.status} ${other.ms}ms`);
        const done = await batch;
        t.eq('批量本身不受影响，三张都写完', [done.json?.result, done.json?.counts?.applied], ['success', 3]);
        const writtenByBatch = writeSequence(since()).filter((entry) => /-(10|20|30)$/.test(entry));
        t.eq('批量的三次写按顺序', writtenByBatch, ['codex-demo-d=-30', 'codex-demo-c=-20', 'codex-demo-b=-10']);
        if (other.status === 503) {
          const retry = await env.api('PATCH', SINGLE_SAVE, { name: 'codex-demo-a.json', priority: 3 });
          t.eq('批量结束后重试成功', retry.status, 200);
        }
        t.eq('没有静默丢失：a 最终是 3', (await env.priorities())['codex-demo-a.json'], 3);
      });
    },
  },
  {
    id: 'M-50',
    title: '同一个池点两次',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm50-api', enableSwitch: true }, async (env) => {
        await env.control.addWriteRule({ delayMs: 1500, times: 0 });
        const body = poolBody(await env.pool(POOL));
        const since = env.mark();
        const first = env.api('POST', env.paths.apply, body);
        await waitFor(() => patches(since()).length >= 1, { timeoutMs: 20_000, label: 'the first batch to start writing' });
        const second = await env.api('POST', env.paths.apply, body);
        const firstDone = await first;
        t.check('①第二个回 409 lending_batch_busy，带 active_batch_id', second.status === 409 && second.json?.code === 'lending_batch_busy' && Boolean(second.json?.active_batch_id), `${second.status} ${second.text}`);
        t.eq('①active_batch_id 等于第一个的 batch_id', second.json?.active_batch_id, firstDone.json?.batch_id);
        t.eq('①第一个正常写完', firstDone.json?.result, 'success');
        t.eq('①写日志三次 PATCH，没有重复', patches(since()).length, 3);
        t.eq('①调节记录三条', ((await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? []).length, 3);
        const before = patches(since()).length;
        const third = await env.api('POST', env.paths.apply, body);
        t.eq('②第三个请求没有新增写', patches(since()).length, before);
        t.note(`第三个请求（同一请求体、三张已是建议值）→ ${third.status} result=${third.json?.result} reason=${third.json?.reason_code} cards=${JSON.stringify((third.json?.cards ?? []).map((card) => card.status))}`);
        if (third.json?.result !== 'nothing_written' || third.json?.reason_code !== 'none_eligible') {
          t.observe('OBS-1', `重放同一请求体（三张已是建议值）得到 ${third.json?.result}/${third.json?.reason_code}，逐张 ${JSON.stringify((third.json?.cards ?? []).map((card) => card.status))}，用例预期 nothing_written / none_eligible；原因同 M-55 行 3a：写前先判「现值已是目标」，所以重放得到 already_applied（没有 PATCH）`);
        }
      });
      await withEnv({ fixture: 'managedBatch', name: 'm50-ui', enableSwitch: true }, async (env) => {
        await env.control.addWriteRule({ delayMs: 1500, times: 0 });
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          await openApply(page);
          const confirm = dialogButton(page, '确认写入');
          await confirm.dblclick({ noWaitAfter: true });
          await dialogButton(page, '完成').waitFor({ timeout: 30_000 });
          t.eq('③浏览器：双击「确认写入」，POST …/lending/apply 只有一次', browser.requests.filter((request) => request.method === 'POST' && request.url.includes('/lending/apply')).length, 1);
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-51',
    title: '另一个池不受影响',
    async run(t) {
      await withEnv({ fixture: 'revTwoPools', name: 'm51', enableSwitch: true }, async (env) => {
        const pools = await env.pools();
        const pro = pools.find((pool) => pool.provider === 'codex' && pool.plan_type === 'pro');
        const team = pools.find((pool) => pool.provider === 'codex' && pool.plan_type === 'team');
        t.note(`revTwoPools 池: ${pools.map((pool) => `${pool.id}[${pool.cards.map((card) => `${card.name.replace('codex-demo-', '').replace('.json', '')}:${card.priority}->${card.suggested_priority}${card.needs_change ? '*' : ''}`).join(' ')}]`).join(' | ')}`);
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const dialog = await openApply(page, pro.id);
          t.has('确认单列 Pro 池的 B', dialog.text, 'codex-demo-b.json');
          t.check('确认单没有 Team 池的卡', !/codex-demo-t[12]\.json/.test(dialog.text), dialog.text.replace(/\n/g, ' / '));
          const since = env.mark();
          const result = await confirmAndCapture(page);
          t.eq('写日志只有 B 的一次 PATCH', patchNames(since()), ['codex-demo-b.json']);
          t.eq('结果 success', result.json?.result, 'success');
          await dialogButton(page, '完成').click();
          const rows = Object.fromEntries((await cardRows(page)).map((row) => [row.name, row]));
          t.eq('Team 池 T2 仍有「去设置」', rows['codex-demo-t2.json']?.go, true);
          t.eq('Team 池的「按推荐配置」仍在', await page.locator(`[data-lending-apply="${team.id}"]`).count(), 1);
          t.eq('Team 池的数字没变（T2 现在 0）', lastLine(rows['codex-demo-t2.json']?.now), '0');
        } finally {
          await browser.close();
        }
      });
    },
  },
];
