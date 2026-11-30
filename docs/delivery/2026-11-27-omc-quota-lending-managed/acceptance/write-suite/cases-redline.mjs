// M-52 (read-only boundary) and M-61 (unchanged pre-existing state).
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { ROOT, withEnv, sleep } from './env.mjs';
import { patches, poolBody, writeSequence } from './lib.mjs';
import { confirmAndCapture, dialogButton, openApply, openBrowser } from './browser.mjs';

const POOL = 'codex:pro';
const Q = '/api/v1/management/quota';
const overview = '[data-lending-view="page"]';
const credsSnapshot = async (env) => (await env.client.credentials()).map(({ name, priority, weight, disabled }) => ({ name, priority, weight, disabled }));
const forbiddenControls = /切换路由|消耗重置权益|权重|调度策略|启停|禁用|\bapply\b|one.?click|\bsave\b|\bweight\b|\bdisable\b|routing strategy|switch routing|redeem/i;
const writeCalls = (browser) => browser.requests.filter((request) => /^(POST|PUT|PATCH|DELETE)$/.test(request.method) && !request.url.endsWith('/api/auth/login')).map((request) => `${request.method} ${new URL(request.url).pathname}`);

async function openFromOAuth(env, page) {
  await page.goto(`${env.appBase}/oauth-management?page_size=48`, { waitUntil: 'domcontentloaded' });
  await page.locator('[data-lending-entry]').first().click();
  await page.locator('[data-lending-pool]').first().waitFor();
}

async function openDetail(env, page) {
  const go = page.locator('[data-lending-go="page"]').first();
  const href = new URL(await go.getAttribute('href'), env.origin);
  if (href.origin !== env.origin || !href.pathname.endsWith('/oauth-management') || !href.searchParams.has('open')) throw new Error(`Unexpected card detail link: ${href.pathname}`);
  await go.click();
  await page.waitForURL((url) => url.origin === href.origin && url.pathname === href.pathname);
  // "Go to settings" opens the credential's configuration tab; its lending detail is on Quota.
  await page.getByRole('tab', { name: '配额', exact: true }).click({ timeout: 10_000 });
  await page.locator('[data-lending-view="detail"]:visible').first().waitFor({ timeout: 10_000 });
}

async function cancel(page) {
  await dialogButton(page, '取消').click();
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
}

async function controlsOf(locator) {
  return locator.evaluateAll((nodes) => nodes.filter((el) => el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden').map((el) => ({
    tag: el.tagName,
    text: (el.innerText ?? '').replace(/\s+/g, ' ').trim(),
    label: el.getAttribute('aria-label') ?? [...(el.labels ?? [])].map((label) => label.textContent.trim()).join(' '),
    title: el.getAttribute('title') ?? '',
  })));
}

// Count and fingerprint rows from this run's own SQLite, with a read-only connection,
// so the evidence doesn't dump full records and any changed existing row also shows up.
function storedRows(env) {
  const db = new DatabaseSync(path.join(env.dir, 'oh-my-cpa.db'), { readOnly: true });
  try {
    db.exec('PRAGMA query_only = ON; BEGIN');
    const tables = ['quota_observations', 'feishu_notifications', 'quota_lending_write_batches', 'quota_lending_write_snapshots', 'quota_lending_adjustments', 'quota_lending_managed_providers', 'quota_lending_priority_baseline'];
    return Object.fromEntries(tables.map((table) => {
      const rows = db.prepare(`SELECT * FROM ${table} ORDER BY rowid`).all();
      return [table, { count: rows.length, sha256: createHash('sha256').update(JSON.stringify(rows)).digest('hex') }];
    }));
  } finally {
    db.close();
  }
}

export const cases = [
  {
    id: 'M-52',
    title: 'AC-12 已被取代：新的红线是什么',
    async run(t) {
      await withEnv({ fixture: 'managedProviders', name: 'm52', enableSwitch: true }, async (env) => {
        const before = await credsSnapshot(env);
        const since = env.mark();
        const browser = await openBrowser(env);
        const inputs = 'button, a, input, select, textarea, [role="button"], [role="link"], [role="switch"]';
        const controls = {};
        const traffic = [];
        try {
          const { page } = browser;
          await openFromOAuth(env, page);
          const folds = page.locator(`${overview} [data-lending-disclosure-toggle], ${overview} [data-lending-unpooled-group-toggle]`);
          for (const fold of await folds.all()) {
            await fold.click();
            await fold.click();
          }
          await openApply(page, POOL);
          controls.apply = await controlsOf(page.getByRole('dialog').locator(inputs));
          await cancel(page);
          await page.locator(`[data-lending-pool="${POOL}"] [data-lending-managed-join]`).click();
          await dialogButton(page, '取消').waitFor();
          controls.join = await controlsOf(page.getByRole('dialog').locator(inputs));
          await cancel(page);
          await openDetail(env, page);
          await browser.goLending();
          controls.zh = await controlsOf(page.locator(overview).locator(inputs));
          await page.setViewportSize({ width: 390, height: 844 });
          await browser.shot('M-52-zh-narrow');
          await sleep(90_000); // case requires one 90s observation window, not a synchronization delay
          traffic.push(...writeCalls(browser));
        } finally {
          await browser.close();
        }
        const english = await openBrowser(env, { lang: 'en', theme: 'omc-dark' });
        try {
          await english.goLending();
          controls.en = await controlsOf(english.page.locator(overview).locator(inputs));
          await english.shot('M-52-en-dark');
          traffic.push(...writeCalls(english));
        } finally {
          await english.close();
        }
        t.save('controls.json', controls);
        const forbidden = Object.values(controls).flat().filter(({ text, label, title }) => forbiddenControls.test(`${text} ${label} ${title}`));
        t.eq('两种语言的拆借控件、确认单不含禁止的操作', forbidden, []);
        t.eq('浏览、取消、详情、不保存、窄屏和 90 秒停留均未发写请求', traffic, []);
        const card = (await env.pool(POOL)).cards[0];
        const probes = [];
        for (const method of ['POST', 'PUT', 'PATCH', 'DELETE']) {
          for (const route of [Q, `${Q}/${card.auth_index}`]) probes.push({ method, route, status: (await env.api(method, route, {})).status });
        }
        t.save('method-matrix.json', probes);
        t.check('概览、详情路由上的四种写方法均回 404 或 405', probes.every(({ status }) => [404, 405].includes(status)), JSON.stringify(probes));
        const source = fs.readFileSync(path.join(ROOT, 'internal/api/handler.go'), 'utf8');
        const routes = [...source.matchAll(/\.([A-Z][a-z]+)\("\/management\/quota\/lending\/([^"\n]+)"/g)]
          .filter(([, method]) => method !== 'Get').map(([, method, route]) => `${method.toUpperCase()} ${route}`).sort();
        t.eq('路由注册的写路径集合与契约一致', routes, [
          'POST apply', 'POST batches/{batchID}/revert', 'PUT settings', 'POST managed/pause-all',
          'POST managed/providers/{provider}', 'DELETE managed/providers/{provider}',
          'POST managed/providers/{provider}/pause', 'POST managed/providers/{provider}/resume',
        ].sort());
        t.eq('全程无假 CPA 写请求（包括非优先级的路径）', since().filter((entry) => /^(PUT|PATCH|DELETE)$/.test(entry.method) || entry.method === 'POST' && !entry.path.endsWith('/requests/api-call')).map(({ method, path: route }) => `${method} ${route}`), []);
        t.eq('各卡优先级、权重、禁用值不变', await credsSnapshot(env), before);
      });
    },
  },
  {
    id: 'M-61',
    title: 'AC-17 改写：既有的不变，新增的只在动手之后出现',
    async run(t) {
      await withEnv({ fixture: 'managedProviders', name: 'm61', enableSwitch: true }, async (env) => {
        const a = (await env.pool(POOL)).cards.find((card) => card.name === 'codex-demo-a.json');
        const observations = [];
        async function sample() {
          const audit = await env.api('GET', `${env.paths.audit}?limit=100`);
          const detail = await env.api('GET', `${Q}/${a.auth_index}`);
          const forecast = await env.api('GET', '/api/v1/management/dashboard/predictions');
          if ([audit, detail, forecast].some((entry) => entry.status !== 200 || !entry.json)) throw new Error('audit, detail or forecast read failed');
          const { lending, ...state } = detail.json;
          const { generated_at_ms, duration_ms, ...prediction } = forecast.json;
          const row = { audit: audit.json.events, db: storedRows(env), state, prediction };
          observations.push(row);
          return row;
        }
        const delta = (before, after) => after.audit.filter((row) => !before.audit.some((old) => old.id === row.id)).map((row) => row.action);
        const checkExisting = (phase, baseline, after) => {
          t.eq(`${phase} 额度观测、已有通知：条数与内容指纹均不变`, [after.db.quota_observations, after.db.feishu_notifications], [baseline.db.quota_observations, baseline.db.feishu_notifications]);
          t.eq(`${phase} 单卡原有字段不变`, after.state, baseline.state);
          t.eq(`${phase} 预测输出不变（去生成时间和耗时）`, after.prediction, baseline.prediction);
        };
        const baseline = await sample();
        const since = env.mark();
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await openFromOAuth(env, page);
          const evidence = page.locator('[data-lending-disclosure-toggle="evidence"]').first();
          await evidence.click();
          await page.locator('[data-lending-disclosure-body="evidence"]').first().waitFor();
          await openApply(page, POOL);
          await cancel(page);
          await openDetail(env, page);
          await browser.shot('M-61-detail-no-save');
          await browser.goLending();
          const browse = await sample();
          const viewActions = delta(baseline, browse);
          t.check('① 只看之后仅旧有登录与详情读取审计，无写入审计', viewActions.includes('auth_file.fields_read') && viewActions.every((action) => ['auth.login', 'auth_file.fields_read'].includes(action)), JSON.stringify(viewActions));
          t.eq('① 只看不写、不逐卡刷新、不发 POST quota/refresh', [writeCalls(browser), patches(since()).length, browse.db], [[], 0, baseline.db]);
          checkExisting('① 浏览', baseline, browse);
          await openApply(page, POOL);
          const applied = await confirmAndCapture(page);
          t.eq('② 手动配置 codex 成功', applied.json?.result, 'success');
          await dialogButton(page, '完成').click();
          const written = await sample();
          const writeActions = delta(browse, written);
          t.check('② 只新增 lending 审计事件，批次、快照、调节记录各新增 1', writeActions.length > 0 && writeActions.every((action) => action.startsWith('lending.')) && ['quota_lending_write_batches', 'quota_lending_write_snapshots', 'quota_lending_adjustments'].every((table) => written.db[table].count === browse.db[table].count + 1), JSON.stringify({ writeActions, db: written.db }));
          checkExisting('② 手动写', baseline, written);
          const commandcode = (await env.pools()).find((pool) => pool.provider === 'commandcode');
          const join = await env.api('POST', env.paths.provider('commandcode'), { cards: poolBody(commandcode).cards.map((card) => ({ pool_id: commandcode.id, ...card })) });
          t.eq('③ 接口加入 commandcode，先配好一张再开启（已知 C1，以 commandcode 替代 claude）', [join.status, join.json?.managed?.state, join.json?.applies?.[0]?.counts?.applied], [200, 'running', 1]);
          const joined = await sample();
          const joinActions = delta(written, joined);
          t.check('③ 只新增 lending 审计、批次/快照/调节记录及托管设置/基线', joinActions.includes('lending.managed.join') && joinActions.every((action) => action.startsWith('lending.')) && ['quota_lending_write_batches', 'quota_lending_write_snapshots', 'quota_lending_adjustments', 'quota_lending_managed_providers', 'quota_lending_priority_baseline'].every((table) => joined.db[table].count > written.db[table].count), JSON.stringify({ joinActions, db: joined.db }));
          checkExisting('③ 加入时先配好', baseline, joined);
          t.eq('手动写与加入只改各一张的优先级', writeSequence(since()), ['codex-demo-b=-10', 'commandcode-demo-b=-10']);
          t.check('浏览器只发一次手动 apply、没有刷新请求', writeCalls(browser).length === 1 && writeCalls(browser)[0].endsWith('/lending/apply'), JSON.stringify(writeCalls(browser)));
          if (!baseline.prediction.providers?.some((provider) => provider.items?.some((item) => item.auth_index === a.auth_index))) {
            t.partial = '该夹具没有 codex-demo-a 的预测条目，也没有既有通知；只证明空预测、零通知不变。非空预测与已有通知的保持情况未测，按资源停点不再新开测试。';
            t.note(t.partial);
          }
          t.save('comparison.json', { viewActions, writeActions, joinActions, states: observations.map(({ db, prediction }) => ({ db, prediction })) });
        } finally {
          await browser.close();
        }
      });
    },
  },
];
