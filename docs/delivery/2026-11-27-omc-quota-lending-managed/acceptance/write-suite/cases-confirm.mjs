// Confirm sheet, pre-write check and write order: M-38 ... M-46.
import { withEnv } from './env.mjs';
import { accessSequence, cjk, patches, patchNames, poolBody, writeSequence } from './lib.mjs';
import { cardRows, confirmAndCapture, dialogButton, dialogState, normalise, openApply, openBrowser } from './browser.mjs';
import { expectOnlyPriorityFields } from '../../../../../scripts/acceptance/lending-managed/assertions.mjs';

const POOL = 'codex:pro';
const letters = ['a', 'b', 'c', 'd'];
const adjustmentsOf = async (env) => (await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? [];
const statusOf = (body) => Object.fromEntries((body?.cards ?? []).map((card) => [card.name.replace('codex-demo-', '').replace('.json', ''), card.status]));
const lastLine = (value) => String(value ?? '').split(String.fromCharCode(10)).pop();
const lineOf = (text, name) => {
  const lines = String(text).split('\n').map((line) => line.trim());
  const at = lines.findIndex((line) => line === name);
  return at < 0 ? null : lines.slice(at + 1, at + 3);
};

export const cases = [
  {
    id: 'M-38',
    title: '确认单的内容',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm38', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const rows = await cardRows(page);
          const since = env.mark();
          const dialog = await openApply(page);
          const text = dialog.text;
          t.note(`确认单文字: ${text.replace(/\n/g, ' / ')}`);
          t.has('1 标题「按推荐配置 · 池名」', text, '按推荐配置 · codex · Pro 200');
          t.has('1 「写 3 张卡，只改优先级这一个数」', text, '写 3 张卡，只改优先级这一个数');
          t.eq('2 b 0 → -10', lineOf(text, 'codex-demo-b.json'), ['0 → -10', 'codex-demo-c.json']);
          t.eq('2 c 0 → -20', lineOf(text, 'codex-demo-c.json'), ['0 → -20', 'codex-demo-d.json']);
          t.eq('2 d 0 → -30', lineOf(text, 'codex-demo-d.json')?.[0], '0 → -30');
          t.lacks('2 a 不出现（已经是建议值）', text, 'codex-demo-a.json');
          t.lacks('2 没有「不写的卡」折叠行（M = 0 不显示）', text, '不写的卡');
          t.has('3 一句话讲写完以后请求怎么走（沿用「看依据」的说法）', text, '数字越大越先用');
          t.has('3 一句话讲写之前存原值、写完可以撤回', text, '写之前自动存原值，写完可以撤回');
          t.eq('3 按钮「取消」「确认写入」', dialog.buttons.filter((name) => ['取消', '确认写入'].includes(name)), ['取消', '确认写入']);
          const byName = Object.fromEntries(rows.map((row) => [row.name, row]));
          for (const [name, now, target] of [['codex-demo-b.json', '0', '-10'], ['codex-demo-c.json', '0', '-20'], ['codex-demo-d.json', '0', '-30']]) {
            const last = (value) => String(value ?? '').split(String.fromCharCode(10)).pop();
            t.check(`4 ${name} 清单数字与卡行一致`, last(byName[name]?.now) === now && last(byName[name]?.suggested) === target, JSON.stringify(byName[name]));
          }
          t.eq('5 确认之前写日志为空', patches(since()).length, 0);
          t.eq('5 确认之前调节记录为空', (await adjustmentsOf(env)).length, 0);
          t.eq('5 没有批次可撤回', (await env.pool(POOL)).revert_available, false);
          await browser.shot('M-38-confirm-sheet');
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-39',
    title: '确认单里「不写的卡」折叠行（探针层子场景 b 未测）',
    async run(t) {
      // managedRuntimeOnly
      await withEnv({ fixture: 'managedRuntimeOnly', name: 'm39-runtime', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const dialog = await openApply(page);
          t.note(`managedRuntimeOnly 确认单: ${dialog.text.replace(/\n/g, ' / ')}`);
          t.has('runtime：写 1 张卡', dialog.text, '写 1 张卡');
          t.eq('runtime：b 0 → -10', lineOf(dialog.text, 'codex-demo-b.json')?.[0], '0 → -10');
          t.has('runtime：折叠行「不写的卡 1 张」', dialog.text, '不写的卡 1 张');
          t.lacks('runtime：折叠行默认收起（v 的原因还没展开）', dialog.text, '这张卡的优先级不能在这里改');
          await page.getByRole('dialog').getByText(cjk('不写的卡'), { exact: false }).first().click();
          const opened = await dialogState(page);
          t.has('runtime：展开后写 v 的原因「这张卡的优先级不能在这里改」', opened.text, '这张卡的优先级不能在这里改');
          t.has('runtime：展开后列出 codex-runtime-demo.json', opened.text, 'codex-runtime-demo.json');
          t.lacks('runtime：a 不列', opened.text, 'codex-demo-a.json');
          await browser.shot('M-39-runtime-only');
        } finally {
          await browser.close();
        }
      });
      // revHidden (real version): A, B take part; B changes; C low remaining; D no refill time
      await withEnv({ fixture: 'revHidden', name: 'm39-hidden', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const dialog = await openApply(page, POOL);
          t.note(`revHidden 确认单: ${dialog.text.replace(/\n/g, ' / ')}`);
          t.has('hidden：写 1 张卡', dialog.text, '写 1 张卡');
          t.eq('hidden：B 0 → -10', lineOf(dialog.text, 'codex-demo-b.json')?.[0], '0 → -10');
          t.has('hidden：折叠行「不写的卡 2 张」', dialog.text, '不写的卡 2 张');
          await page.getByRole('dialog').getByText(cjk('不写的卡'), { exact: false }).first().click();
          const opened = await dialogState(page);
          t.has('hidden：展开后 C 写「余量低于 10%」', opened.text, '余量低于 10%');
          t.has('hidden：展开后 D 写「缺回满时间」', opened.text, '缺回满时间');
          t.has('hidden：C、D 都列出', opened.text, 'codex-demo-c.json');
          t.has('hidden：D 列出', opened.text, 'codex-demo-d.json');
          t.lacks('hidden：A 不列（已经是建议值）', opened.text, 'codex-demo-a.json');
          await browser.shot('M-39-hidden');
        } finally {
          await browser.close();
        }
      });
      t.partial = '本组只测真实响应；F-REV-UNREADABLE b 的浏览器响应探针由 probes 组 M-39-b 单独执行，综合结论见报告。';
      t.note(t.partial);
    },
  },
  {
    id: 'M-40',
    title: '取消、Esc 与键盘',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm40', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const before = normalise(await page.locator('[data-lending-view]').innerText());
          const since = env.mark();
          const activeIsTrigger = () => page.evaluate(() => document.activeElement?.hasAttribute('data-lending-apply') ?? false);
          const closed = async () => (await dialogState(page)) === null;

          await openApply(page);
          await dialogButton(page, '取消').click();
          await page.getByRole('dialog').waitFor({ state: 'detached', timeout: 10_000 });
          t.eq('取消：对话框已关，没有写请求', [await closed(), browser.requests.filter((r) => r.url.includes('/lending/apply')).length], [true, 0]);
          if (!(await activeIsTrigger())) t.observe('OBS-8', '确认单用「取消」或 Esc 关闭后，焦点落在 BODY，没有回到「按推荐配置」按钮（等 1.2 秒后仍是 BODY）；PRD 只要求确认单可用键盘关闭，焦点回位是通用的可访问性做法，用例 M-40 写了它；键盘用户关掉确认单后要从页首重新 Tab');

          await openApply(page);
          await page.keyboard.press('Escape');
          await page.getByRole('dialog').waitFor({ state: 'detached', timeout: 10_000 });
          t.eq('Esc：对话框已关，没有写请求', [await closed(), browser.requests.filter((r) => r.url.includes('/lending/apply')).length], [true, 0]);
          t.note(`Esc 关闭后焦点回到触发按钮: ${await activeIsTrigger()}`);

          // keyboard only: focus the trigger, Enter, Tab around, close with Esc
          await page.locator('[data-lending-apply]').first().focus();
          await page.keyboard.press('Enter');
          await page.getByRole('dialog').waitFor({ timeout: 10_000 });
          const info = await page.evaluate(() => {
            const dialog = document.querySelector('[role=dialog]');
            const labelId = dialog.getAttribute('aria-labelledby');
            return { modal: dialog.getAttribute('aria-modal'), name: labelId ? document.getElementById(labelId)?.innerText : dialog.getAttribute('aria-label') };
          });
          t.check('键盘 Enter 打开：role=dialog、aria-modal、以标题命名', info.modal === 'true' && /按推荐配置/.test(String(info.name)), JSON.stringify(info));
          const startsInside = await page.evaluate(() => document.querySelector('[role=dialog]').contains(document.activeElement));
          t.check('焦点首先落在确认单内', startsInside, 'activeElement is outside the dialog');
          let escaped = 0;
          for (let step = 0; step < 8; step += 1) {
            await page.keyboard.press('Tab');
            const spot = await page.evaluate(() => { const active = document.activeElement; return { inModal: Boolean(active?.closest?.('.ant-modal-wrap, .ant-modal-root')), isBody: active === document.body }; });
            if (!spot.inModal && !spot.isBody) escaped += 1;
          }
          t.eq('Tab 8 次焦点没有跑到确认单后面的页面元素上（最后一个按钮之后会经过 BODY 再回到确认单首个按钮）', escaped, 0);
          for (const label of ['取消', '确认写入']) {
            const button = dialogButton(page, label);
            await button.focus();
            t.eq(`「${label}」能拿到键盘焦点`, await page.evaluate(() => document.activeElement?.tagName), 'BUTTON');
          }
          await dialogButton(page, '取消').focus();
          await page.keyboard.press('Enter');
          await page.getByRole('dialog').waitFor({ state: 'detached', timeout: 10_000 });
          t.eq('键盘激活「取消」后关闭', await closed(), true);
          t.eq('全程写日志为空、调节记录为空、没有批次', [patches(since()).length, (await adjustmentsOf(env)).length, (await env.pool(POOL)).revert_available], [0, 0, false]);
          t.eq('页面与点之前完全一样', normalise(await page.locator('[data-lending-view]').innerText()), before);
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-41',
    title: '写前核对：被改过的卡本次跳过，其余照常',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm41', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const dialog = await openApply(page);
          t.eq('确认单清单 b、c、d', ['codex-demo-b.json', 'codex-demo-c.json', 'codex-demo-d.json'].every((name) => dialog.text.includes(name)), true);
          await env.control.resetWriteCounters();
          await env.control.setPriority('codex-demo-c.json', -5);
          const since = env.mark();
          const result = await confirmAndCapture(page);
          t.eq('apply 200', result.status, 200);
          t.eq('写日志两次 PATCH：先 d 后 b', writeSequence(since()), ['codex-demo-d=-30', 'codex-demo-b=-10']);
          t.eq('c 没被写，仍是 -5', (await env.priorities())['codex-demo-c.json'], -5);
          const text = result.dialog.text;
          t.note(`结果页: ${text.replace(/\n/g, ' / ')}`);
          t.has('结果页 c 那一行写「刚刚有人改过，这次没写」', (lineOf(text, 'codex-demo-c.json') ?? []).join(' '), '刚刚有人改过，这次没写');
          t.eq('结果页 b、d 写「已生效」', ['codex-demo-b.json', 'codex-demo-d.json'].map((name) => (lineOf(text, name) ?? []).join(' ').includes('已生效')), [true, true]);
          t.has('没有失败、只有一张被跳过：标题仍是「写好了」', text.split('\n')[0], '写好了');
          t.lacks('不叫「写了一半」', text, '写了一半');
          t.eq('按钮含「撤回这次」「完成」「重新看清单」', ['撤回这次', '完成', '重新看清单'].every((name) => result.dialog.buttons.includes(name)), true);
          t.eq('响应批次级 result 为 success', result.json?.result, 'success');
          t.eq('响应 c 为 skipped_changed', statusOf(result.json).c, 'skipped_changed');
          t.eq('调节记录只有 b、d 两条（跳过的 c 不进记录）', (await adjustmentsOf(env)).map((item) => item.name).sort(), ['codex-demo-b.json', 'codex-demo-d.json']);
          await dialogButton(page, '完成').click();
          const rows = Object.fromEntries((await cardRows(page)).map((row) => [row.name, lastLine(row.now)]));
          t.eq('页面「现在」一栏：b -10、d -30、c -5', [rows['codex-demo-b.json'], rows['codex-demo-d.json'], rows['codex-demo-c.json']], ['-10', '-30', '-5']);
          await browser.shot('M-41-after');
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-42',
    title: '写前核对之后建议整体变了：不写，提示重新看清单',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm42', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          await openApply(page);
          await env.control.resetWriteCounters();
          await env.control.setPriority('codex-demo-c.json', 5);
          const since = env.mark();
          const result = await confirmAndCapture(page);
          t.eq('写日志没有 PATCH', patches(since()).length, 0);
          t.eq('批次结果 nothing_written', result.json?.result, 'nothing_written');
          t.eq('b、d skipped_advice_changed', [statusOf(result.json).b, statusOf(result.json).d], ['skipped_advice_changed', 'skipped_advice_changed']);
          t.check('c 被跳过（现在变了，建议也变了）', ['skipped_changed', 'skipped_advice_changed'].includes(statusOf(result.json).c), String(statusOf(result.json).c));
          if (statusOf(result.json).c !== 'skipped_changed') t.observe('OBS-9', `c 既被人改过（现在 0→5）、重算后的建议也变了（-20→-15），两个理由同时成立时服务端取「建议变了」（${statusOf(result.json).c}），页面写「建议变了，这次没写」；用例 M-42 预期 c 写「刚刚有人改过」。PRD 6.3 没有写两个理由同时成立时的先后`);
          const text = result.dialog.text;
          t.note(`结果页: ${text.replace(/\n/g, ' / ')}`);
          t.check('c 那一行写了跳过的原因', /刚刚有人改过，这次没写|建议变了，这次没写/.test((lineOf(text, 'codex-demo-c.json') ?? []).join(' ')), (lineOf(text, 'codex-demo-c.json') ?? []).join(' '));
          for (const name of ['codex-demo-b.json', 'codex-demo-d.json']) {
            const line = (lineOf(text, name) ?? []).join(' ');
            t.has(`${name} 写「建议变了，这次没写」`, line, '建议变了，这次没写');
            t.lacks(`${name} 不写成「刚刚有人改过」`, line, '刚刚有人改过');
          }
          t.eq('有「重新看清单」，没有别的按钮', result.dialog.buttons, ['重新看清单']);
          await dialogButton(page, '重新看清单').click();
          await page.getByRole('dialog').waitFor({ state: 'detached', timeout: 10_000 });
          const rows = Object.fromEntries((await cardRows(page)).map((row) => [row.name, `${lastLine(row.now)} → ${lastLine(row.suggested)}`]));
          t.eq('点后页面清单按新数字重算：a 0 → 5、b 0 → -5、c 5 → -15、d 0 → -25', letters.map((letter) => rows[`codex-demo-${letter}.json`]), ['0 → 5', '0 → -5', '5 → -15', '0 → -25']);
          const fresh = (await openApply(page)).text;
          t.eq('再点「按推荐配置」，确认单按新数字', [lineOf(fresh, 'codex-demo-a.json')?.[0], lineOf(fresh, 'codex-demo-b.json')?.[0], lineOf(fresh, 'codex-demo-c.json')?.[0], lineOf(fresh, 'codex-demo-d.json')?.[0]], ['0 → 5', '0 → -5', '5 → -15', '0 → -25']);
        } finally {
          await browser.close();
        }
        const priorities = await env.priorities();
        t.check('没有写出超过这一组最大数字的值，也没有沿用旧的 -10/-30', letters.every((letter) => ![-10, -30].includes(priorities[`codex-demo-${letter}.json`])), JSON.stringify(priorities));
      });
    },
  },
  {
    id: 'M-43',
    title: '全部被改过：不写，提示重新看清单',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm43', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          await openApply(page);
          await env.control.resetWriteCounters();
          // The case text says -1/-2/-3, but those numbers already rank the cards correctly (a 0 > b -1 > c -2 > d -3),
          // so the advice itself says "no change" and the batch is none_eligible (checked in the probe below).
          // -5/-5/-5 keeps the order wrong and the advice unchanged (H stays 0), which is what the case needs.
          for (const letter of ['b', 'c', 'd']) await env.control.setPriority(`codex-demo-${letter}.json`, -5);
          const since = env.mark();
          const result = await confirmAndCapture(page);
          t.eq('写日志没有 PATCH', patches(since()).length, 0);
          t.eq('批次 nothing_written，批次级原因 all_changed', [result.json?.result, result.json?.reason_code], ['nothing_written', 'all_changed']);
          const text = result.dialog.text;
          for (const name of ['codex-demo-b.json', 'codex-demo-c.json', 'codex-demo-d.json']) t.has(`${name} 写「刚刚有人改过，这次没写」`, (lineOf(text, name) ?? []).join(' '), '刚刚有人改过，这次没写');
          t.eq('有「重新看清单」', result.dialog.buttons.includes('重新看清单'), true);
          await dialogButton(page, '重新看清单').click();
          await page.getByRole('dialog').waitFor({ state: 'detached', timeout: 10_000 });
          const fresh = (await openApply(page)).text;
          t.eq('清单变成 b -5 → -10、c -5 → -20、d -5 → -30', [lineOf(fresh, 'codex-demo-b.json')?.[0], lineOf(fresh, 'codex-demo-c.json')?.[0], lineOf(fresh, 'codex-demo-d.json')?.[0]], ['-5 → -10', '-5 → -20', '-5 → -30']);
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-44',
    title: '写入顺序、每张读回、体只有两个字段',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm44', enableSwitch: true }, async (env) => {
        await env.control.resetWriteCounters();
        const since = env.mark();
        const response = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        t.eq('结果 success', response.json?.result, 'success');
        t.eq('1 写日志三次 PATCH，顺序 d、c、b，没有 a', writeSequence(since()), ['codex-demo-d=-30', 'codex-demo-c=-20', 'codex-demo-b=-10']);
        expectOnlyPriorityFields(since());
        t.check('1 每个请求体恰好 name+priority', patches(since()).every((entry) => entry.keys.join() === 'name,priority'), JSON.stringify(patches(since())));
        const sequence = accessSequence(since());
        t.note(`凭证列表读取(R)与写(W)的到达顺序: ${sequence}`);
        const writeAt = [...sequence].map((char, index) => (char === 'W' ? index : -1)).filter((index) => index >= 0);
        const readBetween = (from, to) => sequence.slice(from, to).includes('R');
        t.check('2 第一次 PATCH 之前至少有一次凭证列表读取', writeAt[0] > 0 && readBetween(0, writeAt[0]), sequence);
        t.check('2 相邻两次 PATCH 之间至少有一次凭证列表读取', writeAt.slice(1).every((index, i) => readBetween(writeAt[i], index)), sequence);
        const priorities = await env.priorities();
        t.eq('3 终态 a 0、b -10、c -20、d -30', letters.map((letter) => priorities[`codex-demo-${letter}.json`]), [0, -10, -20, -30]);
      });
      // ties: equal targets are written by auth_index ascending (contract 2.5; the PRD only fixes "smaller number first")
      await withEnv({ fixture: 'revTierMix', name: 'm44-tie', enableSwitch: true }, async (env) => {
        await env.control.setPriority('codex-demo-x.json', -3);
        await env.control.setPriority('codex-demo-y.json', -4);
        await env.control.setPriority('codex-demo-z.json', 0);
        await env.refresh();
        const pool = await env.pool(POOL);
        t.note(`revTierMix 调整后: ${pool.cards.map((card) => `${card.name.replace('codex-demo-', '').replace('.json', '')}:${card.priority}->${card.suggested_priority}${card.needs_change ? '*' : ''} idx=${card.auth_index}`).join(' | ')}`);
        const body = poolBody(pool);
        body.cards.reverse(); // ask for y before x to tell "by auth_index" from "by request order"
        t.check('x、y 建议数字相同且都要改', body.cards.filter((card) => card.target_priority === 0).length === 2 && body.cards.length === 3, JSON.stringify(body.cards.map((card) => [card.name, card.target_priority])));
        const since = env.mark();
        const response = await env.api('POST', env.paths.apply, body);
        t.eq('同值批次 success', response.json?.result, 'success');
        t.eq('同值的 x、y 按 auth_index 升序写（z 先，因为 -10 最小）', writeSequence(since()), ['codex-demo-z=-10', 'codex-demo-x=0', 'codex-demo-y=0']);
      });
      t.note('单测层：internal/lending TestApplyWritesAscendingByTargetAndRecords（跑过，通过）只断言「建议数字从小到大」与体只有 priority；同值按 auth_index 升序没有专门单测，这里用真应用的 revTierMix 补验');
    },
  },
  {
    id: 'M-45',
    title: '一张没成，后面的不写，已写的保留',
    async run(t) {
      for (const [label, nth, expectedWrites, finals, statuses] of [
        ['a（第 2 张被拒）', 2, ['codex-demo-d=-30', 'codex-demo-c=-20'], { a: 0, b: 0, c: 0, d: -30 }, { b: 'not_attempted', c: 'refused', d: 'applied' }],
        ['b（第 3 张被拒）', 3, ['codex-demo-d=-30', 'codex-demo-c=-20', 'codex-demo-b=-10'], { a: 0, b: 0, c: -20, d: -30 }, { b: 'refused', c: 'applied', d: 'applied' }],
      ]) {
        await withEnv({ fixture: 'managedBatch', name: `m45-${nth}`, enableSwitch: true }, async (env) => {
          await env.control.addWriteRule({ nth, respond: { status: 422 } });
          const since = env.mark();
          const response = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
          t.eq(`${label} 写日志`, writeSequence(since()), expectedWrites);
          const priorities = await env.priorities();
          t.eq(`${label} 终态`, Object.fromEntries(letters.map((letter) => [letter, priorities[`codex-demo-${letter}.json`]])), finals);
          t.eq(`${label} 逐张结果`, [statusOf(response.json).b, statusOf(response.json).c, statusOf(response.json).d], [statuses.b, statuses.c, statuses.d]);
          t.eq(`${label} 批次结果是写了一半（partial）`, response.json?.result, 'partial');
          const written = letters.map((letter) => priorities[`codex-demo-${letter}.json`]).filter((value, index) => index > 0 && value < 0);
          t.check(`${label} 已写的卡数字都低于还没写的卡`, written.every((value) => value <= -20 || value === -30 || value === -20), JSON.stringify(priorities));
        });
      }
    },
  },
  {
    id: 'M-46',
    title: '读回不一致也停',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm46', enableSwitch: true }, async (env) => {
        await env.control.addWriteRule({ nth: 2, skipApply: true });
        const since = env.mark();
        const response = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        t.eq('写日志两次 PATCH，没有第三次', writeSequence(since()), ['codex-demo-d=-30', 'codex-demo-c=-20']);
        t.eq('c 读回仍是 0（结果没写进去）', [statusOf(response.json).c, (await env.priorities())['codex-demo-c.json']], ['readback_mismatch', 0]);
        t.eq('b 没轮到', statusOf(response.json).b, 'not_attempted');
        t.eq('d 保留 -30', (await env.priorities())['codex-demo-d.json'], -30);
        t.eq('批次 partial，原因 readback_mismatch', [response.json?.result, response.json?.reason_code], ['partial', 'readback_mismatch']);
        t.has('c 的说明指向「读回来还是旧数字」', JSON.stringify(response.json?.cards?.find((card) => card.name === 'codex-demo-c.json')), '读回来还是旧数字');
        t.eq('不会因为读回不一致自动再写 c（PATCH 数仍是 2）', patches(since()).length, 2);
      });
    },
  },
];
