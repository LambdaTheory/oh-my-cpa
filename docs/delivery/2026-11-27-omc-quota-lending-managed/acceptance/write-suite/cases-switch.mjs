// Master switch, two layers (cases section 3, the seven that are not about managed loops):
// M-18, M-19, M-21, M-23, M-24, M-25, M-26.
import { withEnv, waitFor } from './env.mjs';
import { cjk, patches, poolBody } from './lib.mjs';
import { normalise, openBrowser, openSettingsGroup, readSettingsGroup } from './browser.mjs';

const POOL = 'codex:pro';
const LOOP_ENV = { OMCPA_LENDING_LOOP_INTERVAL: '5s', OMCPA_LENDING_POOL_INTERVAL: '1m' };
const OFF = { enabled: false, enabled_source: 'web', web_enabled: false, notification_level: 'all' };

async function lendingFacts(page) {
  return page.evaluate(() => ({
    apply: document.querySelectorAll('[data-lending-apply]').length,
    join: document.querySelectorAll('[data-lending-managed-join]').length,
    revertBar: document.querySelectorAll('[data-lending-revert-bar]').length,
    pauseAll: document.querySelectorAll('[data-lending-managed-pause-all]').length,
    managedBar: document.querySelectorAll('[data-lending-managed-bar]').length,
    go: document.querySelectorAll('[data-lending-go]').length,
    disclosure: document.querySelectorAll('[data-lending-disclosure-toggle]').length,
    text: (document.querySelector('[data-lending-view]')?.innerText ?? '').replace(/\s+/g, ' '),
  }));
}

const joinBodyFor = (pool) => ({ cards: poolBody(pool).cards.map((card) => ({ pool_id: pool.id, ...card })) });

async function managedOf(env, provider = 'codex') {
  return ((await env.api('GET', env.paths.managed)).json?.providers ?? []).find((entry) => entry.provider === provider);
}

export const cases = [
  {
    id: 'M-18',
    title: '上线默认关：全新库里没有两个按钮',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm18' }, async (env) => {
        const settings = await env.api('GET', env.paths.settings);
        t.eq('①settings 返回默认值', settings.json, OFF);
        t.eq('①拆借数据 write_enabled 为 false', (await env.lending()).write_enabled, false);

        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const facts = await lendingFacts(page);
          t.eq('②拆借页没有「按推荐配置」「加入托管」、撤回条、页头「全部暂停」、状态条', [facts.apply, facts.join, facts.revertBar, facts.pauseAll, facts.managedBar], [0, 0, 0, 0, 0]);
          t.eq('②「去设置」照常（3 张要改）', facts.go, 3);
          t.eq('②「看依据」照常', facts.disclosure, 1);
          t.check('②页面上没有「请到设置里打开开关」一类的提示文字', !/打开|开关|设置里|OMC 设置/.test(facts.text), facts.text.slice(0, 400));
          await browser.shot('M-18-lending-off');
          await page.goto(`${env.appBase}/oauth-management?page_size=48`, { waitUntil: 'domcontentloaded' });
          const entry = page.locator('[data-lending-entry="change"]');
          await entry.waitFor({ timeout: 30_000 });
          t.has('②入口照常写「额度拆借 · 3 张要改」', normalise(await entry.innerText()), '额度拆借 · 3 张要改');

          await openSettingsGroup(page, env);
          const group = await readSettingsGroup(page);
          t.eq('⑤设置页开关是「关」', group.switch.checked, false);
          t.has('⑤开关下一句说明写「会修改凭证的优先级这一个数」', group.text, '会修改凭证的优先级这一个数');
          t.eq('⑤通知级别默认「每次调节都发」', group.radios.filter((radio) => radio.checked).map((radio) => radio.label), ['每次调节都发']);
          await browser.shot('M-18-settings-off');
        } finally {
          await browser.close();
        }

        const pool = await env.pool(POOL);
        const since = env.mark();
        const applied = await env.api('POST', env.paths.apply, poolBody(pool));
        t.check('③apply 回 409 lending_disabled', applied.status === 409 && applied.json?.code === 'lending_disabled', `${applied.status} ${applied.text}`);
        t.eq('③不建批次：调节记录为空', (await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? null, []);
        t.eq('④写日志里没有任何 PATCH', patches(since()).length, 0);
      });
    },
  },
  {
    id: 'M-19',
    title: '开关关着：一切写入都被拒，只放行停下来与读取',
    async run(t) {
      await withEnv({ fixture: 'managedProviders', name: 'm19', enableSwitch: true }, async (env) => {
        const pools = await env.pools();
        const codex = pools.find((pool) => pool.provider === 'codex');
        const commandcode = pools.find((pool) => pool.provider === 'commandcode');
        const commandcodeBody = poolBody(commandcode);
        const batch = await env.api('POST', env.paths.apply, commandcodeBody);
        t.eq('备料：commandcode 手动批次（开着时写成）', batch.json?.result, 'success');
        const join = await env.api('POST', env.paths.provider('codex'), joinBodyFor(codex));
        t.eq('备料：codex 加入托管 200', join.status, 200);
        const off = await env.setSwitch(false);
        t.eq('备料：关开关 200', off.status, 200);

        const refused = [
          ['apply', () => env.api('POST', env.paths.apply, commandcodeBody)],
          ['撤回', () => env.api('POST', env.paths.revert(batch.json.batch_id), {})],
          ['加入托管 commandcode', () => env.api('POST', env.paths.provider('commandcode'), joinBodyFor(commandcode))],
          ['继续托管 codex', () => env.api('POST', env.paths.provider('codex', 'resume'), {})],
        ];
        for (const [label, call] of refused) {
          const since = env.mark();
          const response = await call();
          t.check(`${label} → 409 lending_disabled`, response.status === 409 && response.json?.code === 'lending_disabled', `${response.status} ${response.text}`);
          t.check(`${label} 1 秒内回（不等写锁）`, response.ms < 1000, `${response.ms}ms`);
          t.eq(`${label} 写日志没有新增 PATCH`, patches(since()).length, 0);
        }

        const open = [
          ['暂停 codex', () => env.api('POST', env.paths.provider('codex', 'pause'), {})],
          ['全部暂停', () => env.api('POST', env.paths.pauseAll, {})],
          ['读 managed', () => env.api('GET', env.paths.managed)],
          ['读 adjustments', () => env.api('GET', `${env.paths.adjustments}?limit=50`)],
          ['读 settings', () => env.api('GET', env.paths.settings)],
          ['读 /management/quota', () => env.api('GET', env.paths.quota)],
        ];
        for (const [label, call] of open) {
          const response = await call();
          t.eq(`${label} 照常 200`, response.status, 200);
        }
        t.eq('暂停与全部暂停之后 codex 是已暂停', (await managedOf(env))?.state, 'paused');
        const exit = await env.api('DELETE', env.paths.provider('codex'));
        t.eq('退出托管 200（关着也能退）', exit.status, 200);
        t.eq('退出之后 codex 是未托管（不在列表里）', await managedOf(env), undefined);
      });
    },
  },
  {
    id: 'M-21',
    title: '开关关着的页面：状态条、按钮、撤回条',
    async run(t) {
      await withEnv({ fixture: 'managedProviders', name: 'm21', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const block = page.locator('[data-lending-pool]').filter({ hasText: 'commandcode' }).first();
          // evidence for the known F-1: joining through the page
          await block.locator('[data-lending-managed-join]').click();
          await page.getByRole('dialog').waitFor();
          const joinResponse = page.waitForResponse((response) => /\/managed\/providers\/commandcode$/.test(response.url()) && response.request().method() === 'POST', { timeout: 20_000 });
          await page.getByRole('dialog').getByRole('button', { name: cjk('加入托管') }).click();
          const joined = await joinResponse;
          t.note(`经界面点「加入托管」（commandcode）：HTTP ${joined.status()}，请求体 ${(joined.request().postData() ?? '').slice(0, 200)}（已知：F-1，多带 configure_first；该用例的托管状态改用 API 加入）`);
          await page.keyboard.press('Escape');

          // a manual batch on commandcode through the page -> revert bar
          await browser.goLending();
          await block.locator('[data-lending-apply]').click();
          await page.getByRole('dialog').waitFor();
          const applyResponse = page.waitForResponse((response) => response.url().includes('/lending/apply') && response.request().method() === 'POST');
          await page.getByRole('dialog').getByRole('button', { name: cjk('确认写入') }).click();
          await applyResponse;
          await page.getByRole('dialog').getByRole('button', { name: cjk('完成') }).click();
          await page.locator('[data-lending-revert-bar]').waitFor({ timeout: 20_000 });
          t.eq('备料：开着时 commandcode 池出现撤回条', await page.locator('[data-lending-revert-bar]').count(), 1);
        } finally {
          await browser.close();
        }
        const codex = (await env.pools()).find((pool) => pool.provider === 'codex');
        t.eq('备料：codex 加入托管（API）200', (await env.api('POST', env.paths.provider('codex'), joinBodyFor(codex))).status, 200);
        t.eq('备料：关开关 200', (await env.setSwitch(false)).status, 200);

        for (const lang of ['en', 'zh']) {
          const browser2 = await openBrowser(env, { lang });
          try {
            const { page } = browser2;
            await browser2.goLending();
            const facts = await lendingFacts(page);
            t.eq(`[${lang}] 没有「按推荐配置」「加入托管」`, [facts.apply, facts.join], [0, 0]);
            t.eq(`[${lang}] 撤回条不显示`, facts.revertBar, 0);
            t.eq(`[${lang}] 页头「全部暂停」仍在（还有托管）`, facts.pauseAll, 1);
            t.check(`[${lang}] 「看依据」照常（这一步里两个池的卡都已配好，没有要改的卡，所以没有「去设置」；「去设置」照常见 M-18）`, facts.disclosure >= 1, JSON.stringify({ go: facts.go, disclosure: facts.disclosure }));
            const bar = page.locator('[data-lending-managed-bar]');
            t.eq(`[${lang}] 只有 codex 一个状态条`, await bar.count(), 1);
            const barText = normalise(await bar.innerText());
            t.note(`[${lang}] 状态条文字: ${barText.replace(/\n/g, ' / ')}`);
            if (lang === 'zh') {
              t.has('[zh] 状态条是「已暂停」', barText, '已暂停');
              t.has('[zh] 原因「总开关已关」', barText, '总开关已关');
            }
            const resume = bar.locator('button').filter({ hasText: lang === 'zh' ? cjk('继续托管') : /resume/i });
            t.eq(`[${lang}] 有「继续托管」按钮`, await resume.count(), 1);
            const state = await resume.evaluate((node) => ({ aria: node.getAttribute('aria-disabled'), disabled: node.disabled }));
            t.check(`[${lang}] 「继续托管」可见但置灰（aria-disabled 或 disabled）`, state.aria === 'true' || state.disabled, JSON.stringify(state));
            const before = browser2.requests.length;
            await resume.click({ force: true, timeout: 3000 }).catch(() => {});
            await page.waitForTimeout(700);
            t.eq(`[${lang}] 点「继续托管」没有任何写请求`, browser2.requests.slice(before).filter((request) => request.method !== 'GET').length, 0);
            const exitButton = bar.locator('button').filter({ hasText: lang === 'zh' ? cjk('退出托管') : /exit|leave|quit/i });
            t.eq(`[${lang}] 「退出托管」可点（未置灰）`, await exitButton.evaluate((node) => !(node.disabled || node.getAttribute('aria-disabled') === 'true')), true);
            await browser2.shot(`M-21-paused-${lang}`);
            if (lang === 'zh') {
              await exitButton.click();
              await page.getByRole('dialog').waitFor();
              const exitResponse = page.waitForResponse((response) => /\/managed\/providers\/codex$/.test(response.url()) && response.request().method() === 'DELETE', { timeout: 20_000 });
              const buttons = page.getByRole('dialog').locator('button');
              await buttons.last().click();
              const done = await exitResponse;
              t.eq('[zh] 确认单走完，退出成功（开关关着也能退出）', done.status(), 200);
              t.eq('[zh] 退出之后 codex 不再托管', await managedOf(env), undefined);
            }
          } finally {
            await browser2.close();
          }
        }
      });
    },
  },
  {
    id: 'M-23',
    title: '部署侧强关压过网页',
    async run(t) {
      await withEnv({ fixture: 'managedProviders', name: 'm23', enableSwitch: true, env: LOOP_ENV }, async (env) => {
        const codex = (await env.pools()).find((pool) => pool.provider === 'codex');
        const codexBody = joinBodyFor(codex);
        const commandcode = (await env.pools()).find((pool) => pool.provider === 'commandcode');
        const applyBody = poolBody(commandcode);
        t.eq('备料：网页开关已开、codex 加入托管', (await env.api('POST', env.paths.provider('codex'), codexBody)).status, 200);
        env.appEnvExtra.OMCPA_LENDING_ENABLED = 'false';
        await env.restartApp();

        const settings = await env.api('GET', env.paths.settings);
        t.eq('①settings：强关、网页保存的原始值仍是开', settings.json, { enabled: false, enabled_source: 'env_force_off', web_enabled: true, notification_level: 'all' });

        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await openSettingsGroup(page, env);
          const group = await readSettingsGroup(page);
          t.has('②总开关那一行写「已被部署设置关闭」', group.text, '已被部署设置关闭');
          t.eq('②两行都置灰：开关与通知级别', [group.switch.disabled, group.radios.every((radio) => radio.disabled)], [true, true]);
          t.eq('②网页开关显示的是真实状态（开）', group.switch.checked, true);
          t.eq('②「已被部署设置关闭」出现两次（两行各一）', (group.text.match(/已被部署设置关闭/g) ?? []).length, 2);
          await browser.shot('M-23-settings-forced-off');
        } finally {
          await browser.close();
        }

        const put1 = await env.api('PUT', env.paths.settings, { enabled: true });
        const put2 = await env.api('PUT', env.paths.settings, { notification_level: 'pause_failure' });
        t.check('③PUT enabled → 409 lending_env_forced', put1.status === 409 && put1.json?.code === 'lending_env_forced', `${put1.status} ${put1.text}`);
        t.check('③PUT notification_level → 409 lending_env_forced', put2.status === 409 && put2.json?.code === 'lending_env_forced', `${put2.status} ${put2.text}`);
        t.eq('③设置没变', (await env.api('GET', env.paths.settings)).json, { enabled: false, enabled_source: 'env_force_off', web_enabled: true, notification_level: 'all' });

        const paused = await waitFor(async () => (await managedOf(env))?.state === 'paused', { timeoutMs: 45_000, label: 'codex to be paused under the forced-off switch' }).then(() => true, () => false);
        const state = await managedOf(env);
        t.check('④codex 已暂停（强关下循环不写）', paused, JSON.stringify(state));
        t.eq('④原因码 master_switch_off', state?.reason_code, 'master_switch_off');

        const browser2 = await openBrowser(env);
        try {
          const { page } = browser2;
          await browser2.goLending();
          const facts = await lendingFacts(page);
          t.eq('④没有两个按钮、没有撤回条', [facts.apply, facts.join, facts.revertBar], [0, 0, 0]);
          const bar = page.locator('[data-lending-managed-bar]');
          const barText = normalise(await bar.innerText());
          t.check('④codex 状态条「已暂停」，原因「总开关已关」', barText.includes('已暂停') && barText.includes('总开关已关'), barText);
          const resume = bar.locator('button').filter({ hasText: cjk('继续托管') });
          const flags = await resume.evaluate((node) => ({ aria: node.getAttribute('aria-disabled'), disabled: node.disabled }));
          t.check('④「继续托管」不可点', flags.aria === 'true' || flags.disabled, JSON.stringify(flags));
          await browser2.shot('M-23-lending-forced-off');
        } finally {
          await browser2.close();
        }
        const since = env.mark();
        const applied = await env.api('POST', env.paths.apply, applyBody);
        t.check('⑤apply 回 409 lending_disabled', applied.status === 409 && applied.json?.code === 'lending_disabled', `${applied.status} ${applied.text}`);
        t.eq('⑤写日志没有 PATCH', patches(since()).length, 0);
      });
    },
  },
  {
    id: 'M-24',
    title: '部署侧没设值：听网页上的开关',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm24' }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          let facts = await lendingFacts(page);
          t.eq('起始（开关关）没有按钮', [facts.apply, facts.join], [0, 0]);
          const on = await env.api('PUT', env.paths.settings, { enabled: true });
          t.eq('PUT enabled:true → 200', on.status, 200);
          t.eq('打开后 settings', (await env.api('GET', env.paths.settings)).json, { enabled: true, enabled_source: 'web', web_enabled: true, notification_level: 'all' });
          t.eq('打开后拆借数据 write_enabled 为 true', (await env.lending()).write_enabled, true);
          await browser.goLending();
          facts = await lendingFacts(page);
          t.eq('刷新后「按推荐配置」「加入托管」各出现一个，且只在符合条件的池上', [facts.apply, facts.join], [1, 1]);
          await browser.shot('M-24-on');
          await env.restartApp();
          t.eq('重启应用后开关状态保持（开）', (await env.api('GET', env.paths.settings)).json?.enabled, true);
          const off = await env.api('PUT', env.paths.settings, { enabled: false });
          t.eq('PUT enabled:false → 200', off.status, 200);
          const browser2 = await openBrowser(env);
          try {
            await browser2.goLending();
            facts = await lendingFacts(browser2.page);
            t.eq('关掉后刷新，两个按钮消失', [facts.apply, facts.join], [0, 0]);
          } finally {
            await browser2.close();
          }
          await env.restartApp();
          t.eq('重启后关的状态保持', (await env.api('GET', env.paths.settings)).json?.enabled, false);
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-25',
    title: '部署侧强开：两个按钮出现，总开关那一行置灰',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm25', env: { OMCPA_LENDING_ENABLED: 'true' } }, async (env) => {
        t.eq('settings：强开、网页保存的原始值是关', (await env.api('GET', env.paths.settings)).json, { enabled: true, enabled_source: 'env_force_on', web_enabled: false, notification_level: 'all' });
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await openSettingsGroup(page, env);
          let group = await readSettingsGroup(page);
          t.has('总开关那一行写「已被部署设置开启」', group.text, '已被部署设置开启');
          t.eq('总开关置灰，网页开关显示它的真实状态（关）', [group.switch.disabled, group.switch.checked], [true, false]);
          t.eq('「托管的飞书通知」那一行仍可改', group.radios.every((radio) => !radio.disabled), true);
          await page.locator('[data-s18-lending-group] label').nth(1).click();
          await waitFor(async () => (await env.api('GET', env.paths.settings)).json?.notification_level === 'pause_failure', { timeoutMs: 15_000, label: 'notification level to save' });
          t.eq('改通知级别后 settings 一致', (await env.api('GET', env.paths.settings)).json?.notification_level, 'pause_failure');
          await openSettingsGroup(page, env);
          group = await readSettingsGroup(page);
          t.eq('刷新后保持「只在暂停或出错时发」', group.radios.filter((radio) => radio.checked).map((radio) => radio.label), ['只在暂停或出错时发']);
          await browser.shot('M-25-settings-forced-on');
          await browser.goLending();
          const facts = await lendingFacts(page);
          t.eq('拆借页符合条件的池出现两个按钮', [facts.apply, facts.join], [1, 1]);
        } finally {
          await browser.close();
        }
        const attempt = await env.api('PUT', env.paths.settings, { enabled: false });
        t.note(`强开下 PUT enabled:false → HTTP ${attempt.status} ${attempt.text.slice(0, 160)}`);
        t.eq('强开下即使 PUT enabled:false，生效的状态仍是开（部署侧压过网页）', (await env.api('GET', env.paths.settings)).json?.enabled, true);
        if (attempt.status === 200) t.observe('OBS-6', '部署侧强开时，对 PUT enabled:false 回 200 并保存网页值（生效状态仍是强开）；契约只规定强关时回 409 lending_env_forced，PRD 对强开只写「总开关那一行置灰」；界面上该行置灰，只有直接调接口才走得到');
      });
    },
  },
  {
    id: 'M-26',
    title: '设置页「额度拆借」分组',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm26' }, async (env) => {
        for (const lang of ['zh', 'en']) {
          const browser = await openBrowser(env, { lang });
          try {
            const { page } = browser;
            await openSettingsGroup(page, env);
            let group = await readSettingsGroup(page);
            t.note(`[${lang}] 分组文字: ${group.text}`);
            t.note(`[${lang}] 分组前一个标题: ${group.previousHeading}`);
            t.eq(`[${lang}] 两行：一个开关、两个单选`, [await page.locator('[data-s18-lending-group] [role=switch]').count(), group.radios.length], [1, 2]);
            t.eq(`[${lang}] 没有卡片（沿用页面版式）`, group.insideCard, false);
            t.eq(`[${lang}] 开关默认关、通知默认第一项`, [group.switch.checked, group.radios[0].checked], [false, true]);
            if (lang === 'zh') {
              t.eq('[zh] 分组标题「额度拆借」', group.heading, '额度拆借');
              t.has('[zh] 开关一行写「按推荐配置与加入托管」与一句说明', group.text, '打开后，额度拆借页才有这两个按钮；会修改凭证的优先级这一个数');
              t.eq('[zh] 通知两个选项', group.radios.map((radio) => radio.label), ['每次调节都发', '只在暂停或出错时发']);
              t.check('[zh] 分组排在「额度」分组之后', /额度/.test(String(group.previousHeading)), String(group.previousHeading));
            } else {
              t.check('[en] 分组文字没有中文（两行与说明都有英文）', group.text.length > 0 && !/[一-鿿]/.test(group.text), group.text);
            }
            // toggle through the page
            await page.locator('[data-s18-lending-group] [role=switch]').click();
            await waitFor(async () => (await env.api('GET', env.paths.settings)).json?.enabled === true, { timeoutMs: 15_000, label: 'switch to save' });
            t.eq(`[${lang}] 点开后 GET settings 一致`, (await env.api('GET', env.paths.settings)).json?.enabled, true);
            await openSettingsGroup(page, env);
            group = await readSettingsGroup(page);
            t.eq(`[${lang}] 刷新后开关保持开`, group.switch.checked, true);
            await page.locator('[data-s18-lending-group] label').nth(1).click();
            await waitFor(async () => (await env.api('GET', env.paths.settings)).json?.notification_level === 'pause_failure', { timeoutMs: 15_000, label: 'level to save' });
            await openSettingsGroup(page, env);
            group = await readSettingsGroup(page);
            t.eq(`[${lang}] 刷新后通知级别保持第二项`, group.radios.map((radio) => radio.checked), [false, true]);
            await browser.shot(`M-26-settings-${lang}`);
            // back to the defaults for the next language
            await page.locator('[data-s18-lending-group] [role=switch]').click();
            await page.locator('[data-s18-lending-group] label').nth(0).click();
            await waitFor(async () => { const s = (await env.api('GET', env.paths.settings)).json; return s?.enabled === false && s?.notification_level === 'all'; }, { timeoutMs: 15_000, label: 'defaults to be restored' });
          } finally {
            await browser.close();
          }
        }
      });
    },
  },
];
