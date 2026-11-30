// Section 8 of cases.md: join managed mode, configure-first, status bar, pause /
// resume / exit. Real application + fake CPA; the dialog and bar are read through
// the real page (Edge headless).

import * as L from './lib.mjs';
import * as B from './browser.mjs';
import { A, BN, joinFlip, waitSince, firstReading, expectQuiet, waitForWrites, brief, readBar } from './common.mjs';

const writeKeys = (w) => Object.keys(w).sort().join();
const moves = (adjustment) => (adjustment?.cards ?? []).map((card) => `${card.name} ${card.old_priority}->${card.new_priority}`);

async function openJoinDialog(page, poolId = 'codex:pro') {
  await page.locator(`[data-lending-pool="${poolId}"] [data-lending-managed-join]`).first().click();
  const dialog = page.locator('[data-lending-managed-join-dialog] [role="dialog"]').first();
  await dialog.waitFor({ timeout: 15_000 });
  return dialog;
}

export const cases = [
  {
    id: 'M-77',
    lane: 0,
    layer: '浏览器（真应用 + 假 CPA）',
    title: '加入托管的确认单',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm77-providers', fixture: 'managedProviders' });
      const edge = await ctx.edge();
      let opened = await B.openPage(edge, sc);
      try {
        const dialog = await openJoinDialog(opened.page);
        const text = B.flat(await dialog.innerText());
        rec.note(`dialog (zh): ${text}`);
        rec.check('title asks to hand the provider to OMC', /^把 \S+ 的凭证交给 OMC 托管？/.test(text), text.slice(0, 80));
        rec.check('says it covers every pool under the provider', /包括 \S+ 下所有的池。/.test(text), text);
        rec.check('three columns present', ['OMC 会做', 'OMC 不会做', '随时能做'].every((s) => text.includes(s)), text);
        rec.check('会做: reads quota, adjusts to the page number only when order changes, one number, records', /隔一阵看一次额度/.test(text) && /先后变了，才把优先级调成页面上的推荐数字/.test(text) && /只改优先级这一个数，每次都留记录/.test(text), text);
        rec.check('不会做: weight / scheduling / enablement, pauses on a hand edit, idle on weak readings', /不改权重、调度策略、启停和别的设置/.test(text) && /有人手动改过某张卡，它就暂停，不抢/.test(text) && /读数不全、过期、只剩一张能比时，什么都不动/.test(text), text);
        rec.check('随时能做: pause or leave', /暂停，或退出托管/.test(text), text);
        const pausedFirst = /暂停之后撤回最近一次调节/.test(text);
        rec.check('随时能做 words the revert as "after pausing" (PRD 6.4: 暂停之后撤回最近一次调节)', pausedFirst, `actual wording: ${(text.match(/随时能做[^加]*/) ?? [''])[0]}`);
        rec.check('configure-first row lists only the card that needs a change (b 0 → -10)', /加入时先配好现在要改的/.test(text) && /codex-demo-b\.json 现在 0 → 设成 -10/.test(text) && !/codex-demo-a\.json 现在/.test(text), text);
        const buttons = await dialog.locator('button').evaluateAll((nodes) => nodes.map((n) => n.innerText.replace(/\s+/g, ' ').trim()).filter(Boolean));
        const flatButtons = buttons.map((label) => label.replace(/\s+/g, ''));
        rec.check('buttons 取消 and 加入托管 (antd shows two-character labels with a thin space)', flatButtons.includes('取消') && flatButtons.includes('加入托管'), JSON.stringify(buttons));
        await B.shoot(opened.page, 'M-77', 'join-dialog-codex');
        await dialog.getByRole('button', { name: /取\s*消/ }).click();
        await opened.page.locator('[data-lending-managed-join-dialog] [role="dialog"]').first().waitFor({ state: 'hidden', timeout: 10_000 });
        rec.equal('cancel: no PATCH reached the gateway', await L.patchCount(sc), 0);
        rec.equal('cancel: nothing is managed', (await L.getManaged(sc)).providers, []);
      } finally {
        await opened.close();
      }
      await sc.stop();

      const keep = await ctx.scene({ name: 'm77-herokeep', fixture: 'revHeroKeep' });
      opened = await B.openPage(edge, keep);
      try {
        const dialog = await openJoinDialog(opened.page);
        const text = B.flat(await dialog.innerText());
        rec.check('no card to configure: says it only adjusts when the order changes', /加入后只在先后变了才调/.test(text), text.slice(0, 400));
        await B.shoot(opened.page, 'M-77', 'join-dialog-nothing-to-configure');
        await dialog.getByRole('button', { name: /取\s*消/ }).click();
        rec.equal('herokeep: cancel leaves no write and no managed provider', [await L.patchCount(keep), (await L.getManaged(keep)).providers], [0, []]);
      } finally {
        await opened.close();
      }
    },
  },

  {
    id: 'M-78',
    lane: 0,
    layer: '真应用 + 假 CPA',
    title: '先配好全部成功，才开启托管',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm78-providers', fixture: 'managedProviders' });
      await sc.ctl.resetWriteCounters();
      rec.equal('before confirming nothing was written', await L.patchCount(sc), 0);
      const joined = await L.joinProvider(sc, 'codex');
      rec.check('join answers 200', joined.status === 200, `${joined.status} ${joined.text.slice(0, 200)}`);
      const writes = await L.writeLog(sc);
      rec.equal('exactly one PATCH: codex-demo-b -10 with only name and priority', writes.map((w) => [w.name, w.priority, writeKeys(w)]), [[BN, -10, 'name,priority']]);
      const apply = joined.body?.applies?.[0];
      rec.check('applies[] has one pool entry with result success and card applied', joined.body?.applies?.length === 1 && apply?.result === 'success' && apply.cards?.[0]?.status === 'applied', JSON.stringify(apply?.counts));
      const managed = await L.getManaged(sc);
      const codex = managed.providers?.find((p) => p.provider === 'codex');
      rec.check('codex is managed: running with reason joined', codex?.state === 'running' && codex.reason_code === 'joined', brief(codex));
      rec.equal('claude and commandcode stay unmanaged', managed.providers?.map((p) => p.provider), ['codex']);
      const adj = (await L.getAdjustments(sc)).body.items ?? [];
      rec.equal('one adjustment row: manual, write, success, cx-b ... -> -10', adj.map((i) => [i.source, i.action, i.result, i.name, i.new_priority]), [['manual', 'write', 'success', BN, -10]]);
      rec.note(`adjustment row: ${JSON.stringify(adj[0])}`);
      const audit = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.join');
      rec.check('audit has one lending.managed.join row naming the provider', audit.length === 1 && audit[0].target_id === 'codex', JSON.stringify(audit.map((e) => [e.target_id, e.result, e.details])));
      const carriesWho = audit[0] && (audit[0].details?.source || audit[0].details?.reason_code || audit[0].details?.reason);
      rec.check('join audit row carries source and reason (case text; PRD AC-38 does not require it)', Boolean(carriesWho), `details=${JSON.stringify(audit[0]?.details)}`);
      const lending = await L.getLending(sc);
      const pool = lending.pools.find((p) => p.provider === 'codex');
      rec.check('lending data: codex pool carries managed_state running', pool?.managed_state === 'running', pool?.managed_state);
    },
  },

  {
    id: 'M-79',
    lane: 0,
    layer: '真应用 + 假 CPA',
    title: '先配好没有全部成功：不开启托管，已写的保留（a 写了一半 / b 第一张就拒 / c 两个池）',
    async run(ctx, rec) {
      // a. second write refused: d written, c refused, b not attempted
      let sc = await ctx.scene({ name: 'm79a-batch', fixture: 'managedBatch' });
      await sc.ctl.resetWriteCounters();
      await sc.ctl.addWriteRule({ nth: 2, respond: { status: 422 } });
      let joined = await L.joinProvider(sc, 'codex');
      rec.check('a: join answers 200 (per-card failure is not an HTTP error)', joined.status === 200, `${joined.status}`);
      const apply = joined.body?.applies?.[0];
      rec.note(`a: result=${apply?.result} counts=${JSON.stringify(apply?.counts)} cards=${JSON.stringify((apply?.cards ?? []).map((c) => [c.name, c.status]))}`);
      rec.equal('a: writes in order d then c (b never attempted)', (await L.writeLog(sc)).map((w) => [w.name, w.priority]), [['codex-demo-d.json', -30], ['codex-demo-c.json', -20]]);
      rec.equal('a: managed state stays not_managed (no provider listed)', (await L.getManaged(sc)).providers, []);
      let prios = await L.priorities(sc);
      rec.equal('a: d keeps -30, c and b untouched', [prios['codex-demo-d.json'], prios['codex-demo-c.json'], prios['codex-demo-b.json']], [-30, 0, 0]);
      const statusByName = Object.fromEntries((apply?.cards ?? []).map((c) => [c.name, c.status]));
      rec.equal('a: d applied, c refused, b not attempted (cards[] is listed in request order, not write order)', [statusByName['codex-demo-d.json'], statusByName['codex-demo-c.json'], statusByName['codex-demo-b.json']], ['applied', 'refused', 'not_attempted']);
      rec.check('a: the written card can be reverted', apply?.revert?.available === true, JSON.stringify(apply?.revert));
      const lendingA = await L.getLending(sc);
      const poolA = lendingA.pools[0];
      rec.check('a: page data still offers join (provider not managed) and a revert batch', poolA.managed_state === 'not_managed' && poolA.revert_available === true, `${poolA.managed_state} revert=${poolA.revert_available}`);
      const cardsLeft = L.joinCardsOf(lendingA, 'codex').map((c) => c.name).sort();
      rec.equal('a: re-join list shows only the cards still to change (b, c)', cardsLeft, ['codex-demo-b.json', 'codex-demo-c.json']);
      joined = await L.joinProvider(sc, 'codex');
      rec.check('a: second join succeeds and opens managed mode', joined.status === 200 && joined.body?.managed?.state === 'running', `${joined.status} ${brief(joined.body?.managed)}`);
      prios = await L.priorities(sc);
      rec.equal('a: final b -10, c -20, d -30', [prios['codex-demo-b.json'], prios['codex-demo-c.json'], prios['codex-demo-d.json']], [-10, -20, -30]);
      await sc.stop();

      // b. first write refused
      sc = await ctx.scene({ name: 'm79b-batch', fixture: 'managedBatch' });
      await sc.ctl.resetWriteCounters();
      await sc.ctl.addWriteRule({ nth: 1, respond: { status: 422 } });
      joined = await L.joinProvider(sc, 'codex');
      const applyB = joined.body?.applies?.[0];
      rec.note(`b: result=${applyB?.result} counts=${JSON.stringify(applyB?.counts)}`);
      rec.equal('b: one PATCH attempted (the first card), nothing after it', (await L.writeLog(sc)).length, 1);
      rec.equal('b: not managed, nothing changed', [(await L.getManaged(sc)).providers, Object.values(await L.priorities(sc)).every((v) => v === 0)], [[], true]);
      rec.check('b: no revert offered (nothing was written)', !applyB?.revert?.available, JSON.stringify(applyB?.revert));
      await sc.stop();

      // c. two pools: the first pool fails, the second is not touched
      sc = await ctx.scene({ name: 'm79c-twopools', fixture: 'revTwoPools' });
      await sc.ctl.resetWriteCounters();
      await sc.ctl.addWriteRule({ nth: 1, respond: { status: 422 } });
      joined = await L.joinProvider(sc, 'codex');
      rec.equal('c: exactly one PATCH; the second pool got none', (await L.writeLog(sc)).length, 1);
      rec.equal('c: not managed and no status bar for either pool', (await L.getManaged(sc)).providers, []);
      rec.check('c: response lists only the pool that was tried', (joined.body?.applies ?? []).length === 1, `applies=${(joined.body?.applies ?? []).length}`);
    },
  },

  {
    id: 'M-80',
    lane: 0,
    layer: '真应用 + 假 CPA',
    title: '没有要改的卡时加入托管',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm80-herokeep', fixture: 'revHeroKeep' });
      await sc.ctl.resetWriteCounters();
      const joined = await L.joinProvider(sc, 'codex');
      rec.check('join answers 200', joined.status === 200, `${joined.status} ${joined.text.slice(0, 200)}`);
      rec.equal('no card to configure: no PATCH', await L.patchCount(sc), 0);
      const state = (await L.getManaged(sc)).providers?.find((p) => p.provider === 'codex');
      rec.check('managed running with reason joined (a provider with advice is running, not idle)', state?.state === 'running' && state.reason_code === 'joined', brief(state));
      rec.check('no "last adjustment" yet, next_earliest present', state?.last_adjustment == null && state?.next_earliest_ms != null, JSON.stringify({ last: state?.last_adjustment, next: state?.next_earliest_ms }));
      await L.sleep(11_000);
      const settled = await L.managedOf(sc);
      rec.check('after two ticks it is still running (not idle)', settled?.state === 'running', brief(settled));
      const cards = (await L.getLending(sc)).pools[0].cards;
      const second = cards[1].name;
      await sc.ctl.setPriority(second, 3);
      await expectQuiet(sc, rec, 0, 4, 'after a hand edit with nothing to write');
      const after = await L.managedOf(sc);
      rec.check('hand edit with no pending adjustment keeps it running (checked only before a write, M-105 e)', after?.state === 'running', brief(after));
      const { bar } = await readBar(ctx, sc, { shot: { id: 'M-80', name: 'status-bar-no-last-adjustment' } });
      rec.note(`status bar (zh): ${bar?.text}`);
      rec.check('bar is 托管中 without a 最近一次 item', bar?.state === 'running' && !/最近一次/.test(bar.text) && /下次最早/.test(bar.text), bar?.text);
    },
  },

  {
    id: 'M-81',
    lane: 2,
    layer: '浏览器（真应用 + 假 CPA）',
    title: '状态条一：托管中',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm81-flip', fixture: 'managedFlip', poolInterval: '1h' });
      const pref = await sc.api('PUT', '/preferences/omc_quota_auto_refresh', { interval_minutes: 30, refresh_on_reset: false });
      rec.check('reading interval preference set to 30 minutes', pref.status === 200, `${pref.status}`);
      const { tJoin } = await joinFlip(sc, rec);
      const state = await L.managedOf(sc);
      const expected = tJoin + 60 * 60_000;
      rec.check('next_earliest is about join + 1 h (pool interval 1 h beats now + 30 min)', Math.abs((state?.next_earliest_ms ?? 0) - expected) < 90_000, `diff=${Math.round(((state?.next_earliest_ms ?? 0) - expected) / 1000)}s`);
      const { bar } = await readBar(ctx, sc, { shot: { id: 'M-81', name: 'status-bar-running' } });
      rec.note(`status bar (zh): ${bar?.text} | buttons ${JSON.stringify(bar?.buttons.map((b) => b.text))}`);
      rec.check('state label 托管中', bar?.state === 'running' && /托管中/.test(bar.text), bar?.text);
      rec.check('最近一次 names the time and the move on codex-demo-a.json to -10', /最近一次：\d\d\/\d\d \d\d:\d\d，codex-demo-a\.json \S+ → -10/.test(bar?.text ?? ''), bar?.text);
      rec.check('the old number reads 0 (the cases write "0 → -10")', /codex-demo-a\.json 0 → -10/.test(bar?.text ?? ''), `old number as shown: ${(bar?.text.match(/codex-demo-a\.json (\S+) → -10/) ?? [])[1]}`);
      rec.check('下次最早 {time} 之后', /下次最早 \d\d\/\d\d \d\d:\d\d 之后/.test(bar?.text ?? ''), bar?.text);
      rec.check('actions 记录 / 暂停 / 退出托管', ['records', 'pause', 'exit'].every((a) => bar?.buttons.some((b) => b.action === a)), JSON.stringify(bar?.buttons));
      rec.check('no repeat like "OMC 不再动任何卡"', !/不再动任何|什么都不动/.test(bar?.text ?? ''), bar?.text);
    },
  },

  {
    id: 'M-87',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器',
    title: '暂停',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm87-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      await sc.ctl.resetWriteCounters();
      const paused = await L.pauseProvider(sc, 'codex');
      rec.check('pause answers 200', paused.status === 200, `${paused.status}`);
      const state = await L.managedOf(sc);
      rec.check('state paused, reason operator_paused', state?.state === 'paused' && state.reason_code === 'operator_paused', brief(state));
      const audit = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.pause');
      rec.check('one lending.managed.pause audit row with source manual and the reason code', audit.length === 1 && audit[0].details?.source === 'manual' && audit[0].details?.reason_code === 'operator_paused' && audit[0].target_id === 'codex', JSON.stringify(audit.map((e) => [e.target_id, e.details])));
      await firstReading(sc, rec);
      const w1 = await L.patchCount(sc);
      await L.refreshAll(sc);
      await expectQuiet(sc, rec, w1, 5, 'paused, advice confirmed by two readings');
      const prios = await L.priorities(sc);
      rec.equal('numbers untouched: a -10, b 0', [prios[A], prios[BN]], [-10, 0]);
      const adj = (await L.getAdjustments(sc)).body.items ?? [];
      rec.equal('adjustment list shows writes only (just the join row)', adj.length, 1);
      const lending = await L.getLending(sc);
      const pool = lending.pools[0];
      rec.check('page data: provider is paused, join/apply controls can come back (needs-change cards exist)', pool.managed_state === 'paused' && pool.cards.some((c) => c.needs_change), `${pool.managed_state} needs=${pool.cards.filter((c) => c.needs_change).length}`);
      const edge = await ctx.edge();
      const opened = await B.openPage(edge, sc);
      try {
        await opened.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
        const bar = await B.statusBar(opened.page, 'codex');
        const applyButtons = await opened.page.locator('[data-lending-apply]').count();
        rec.note(`bar (zh): ${bar?.text}; apply buttons ${applyButtons}; buttons ${JSON.stringify(bar?.buttons.map((b) => b.text))}`);
        rec.check('bar 已暂停 · 点了暂停 with 继续托管 and 退出托管', bar?.state === 'paused' && /点了暂停/.test(bar.text) && bar.buttons.some((b) => b.action === 'resume' && !b.disabled) && bar.buttons.some((b) => b.action === 'exit'), bar?.text);
        rec.check('按推荐配置 is back while paused (M-32)', applyButtons >= 1, `count=${applyButtons}`);
        await opened.page.locator('[data-lending-managed-action="records"]').first().click();
        await opened.page.locator('[data-lending-managed-records]').first().waitFor({ timeout: 15_000 }).catch(() => {});
        const records = await B.textOf(opened.page, '[data-lending-managed-records]');
        rec.check('record fold lists writes only: no pause line', records != null && !/暂停|点了暂停/.test(records), records);
        await B.shoot(opened.page, 'M-87', 'status-bar-paused');
      } finally {
        await opened.close();
      }
    },
  },
];
