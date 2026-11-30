// Sections 8 and 9, the remaining status-bar and control cases: standby causes
// (M-93, M-82), refill-soon staleness (M-97), several pools (M-86), resume (M-88),
// exit and revert (M-89), the dialog's keyboard behaviour with the F-1
// reproduction (M-90) and the page's wording of every error code (M-84).

import * as L from './lib.mjs';
import * as B from './browser.mjs';
import { A, BN, joinFlip, waitSince, firstReading, expectQuiet, waitForWrites, brief, readBar } from './common.mjs';

const TICK = 5000;
const txt = (bar) => bar?.text ?? '';
const pairs = (writes) => writes.map((w) => [w.name, w.priority]);
const settleSoft = async (sc, states, timeout, label, provider = 'codex') => {
  try {
    return await L.waitUntil(async () => {
      const state = await L.managedOf(sc, provider);
      return states.includes(state?.state) ? state : null;
    }, { timeout, every: 500, label });
  } catch {
    return null;
  }
};
const auditRows = async (sc, pattern) => ((await L.getAudit(sc)).body.events ?? []).filter((e) => pattern.test(e.action));

function joinConfirmationCase(id, fixture, poolId, expectedPoolIds, cardNames, expectedBarCount = expectedPoolIds.length) {
  return {
    id, lane: 2,
    layer: '浏览器（真应用 + 假 CPA）',
    title: '从指定池在界面确认加入托管',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: `retest-${id.toLowerCase()}`, fixture });
      const opened = await B.openPage(await ctx.edge(), sc);
      try {
        const page = opened.page;
        const providerBars = page.locator('[data-lending-managed-bar][data-lending-managed-provider="codex"]');
        const pool = page.locator(`[data-lending-pool="${poolId}"]`);
        await pool.locator('[data-lending-managed-join]').click();
        const dialog = page.locator('[data-lending-managed-join-dialog] [role="dialog"]');
        await dialog.waitFor({ timeout: 15_000 });
        rec.equal('no writes or managed provider before confirmation', [await L.patchCount(sc), (await L.getManaged(sc)).providers], [0, []]);
        await B.shoot(page, id, 'retest-69bd063a-confirm');
        const [response] = await Promise.all([
          page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith('/lending/managed/providers/codex')),
          dialog.locator('[data-lending-managed-join-confirm]').click(),
        ]);
        const body = response.request().postDataJSON();
        rec.equal('the join body has only cards, not configure_first', Object.keys(body).sort(), ['cards']);
        const cards = body.cards ?? [];
        rec.equal('join includes the expected pools for configure-first', cards.map((card) => card.pool_id).sort(), [...expectedPoolIds].sort());
        rec.equal('each card has the strict join DTO fields', cards.map((card) => Object.keys(card).sort().join(',')), expectedPoolIds.map(() => 'auth_index,current_priority,name,pool_id,target_priority'));
        rec.equal('real join backend answers 200', response.status(), 200);
        rec.equal('only the expected cards reached the fake CPA', pairs(await L.writeLog(sc)).sort(), cardNames.map((name) => [name, -10]).sort());
        const provider = await L.managedOf(sc);
        rec.equal('API reports codex managed and running', provider?.state, 'running');
        await L.waitUntil(async () => (await providerBars.count()) === expectedBarCount, { timeout: 15_000, every: 300, label: 'managed bars after confirmation' });
        const states = await providerBars.evaluateAll((nodes) => nodes.map((node) => node.getAttribute('data-lending-managed-bar')));
        rec.check('all codex pools show running after confirming', states.every((state) => state === 'running'), JSON.stringify(states));
        await B.shoot(page, id, 'retest-69bd063a-joined');
      } finally { await opened.close(); }
    },
  };
}

export const cases = [
  joinConfirmationCase('M-77.ui_join', 'managedProviders', 'codex:pro', ['codex:pro'], [BN]),
  joinConfirmationCase('M-86.ui_join_both', 'revTwoPools', 'codex:team', ['codex:pro', 'codex:team'], [BN, 'codex-demo-t2.json']),
  // Clicking the no-advice Plus pool still joins the whole provider and configures the Pro card.
  joinConfirmationCase('M-86.ui_join', 'managedMixedWindow', 'codex:plus', ['codex:pro'], [BN], 2),
  {
    id: 'M-93',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器读状态条',
    title: '暂无建议、只剩一张能比：待命，什么都不动（同场景顺带 M-82 的两种待命成因）',
    async run(ctx, rec) {
      const m82 = ctx.sub('M-82.idle', 'M-82 状态条二：托管中 · 待命（暂无建议、只剩一张能比两种成因；读数过期见 M-97）', '真应用 + 假 CPA；浏览器');
      const bars = {};
      // Both standby shapes share the no_advice sentence: the two causes are not told apart
      // (PM: issue 8 is a known limitation, PRD 6.4 does not ask for separate sentences).
      for (const [fixture, reason] of [['windowMismatch', 'no_advice'], ['textOnly', 'no_advice']]) {
        const sc = await ctx.scene({ name: `m93-${fixture}`, fixture });
        try {
          const joined = await L.joinProvider(sc, 'codex', []);
          rec.check(`${fixture}: join answers 200`, joined.status === 200, `${joined.status} ${joined.text.slice(0, 160)}`);
          const idle = await settleSoft(sc, ['idle'], 40_000, `${fixture}: standby`);
          rec.check(`${fixture}: standing by (idle) because of ${reason}`, idle?.state === 'idle' && idle.reason_code === reason, `observed ${brief(idle ?? await L.managedOf(sc))}`);
          for (let i = 0; i < 3; i += 1) { await L.refreshAll(sc); await L.sleep(2 * TICK + 1000); }
          rec.equal(`${fixture}: three more readings, still no PATCH`, await L.patchCount(sc), 0);
          const after = await L.managedOf(sc);
          rec.check(`${fixture}: still idle, not paused and not failed`, after?.state === 'idle', brief(after));
          rec.equal(`${fixture}: no paused/failed audit event`, (await auditRows(sc, /^lending\.managed\.(pause|failed)/)).length, 0);
          const { bar } = await readBar(ctx, sc, { shot: { id: 'M-93', name: `bar-idle-${fixture}` } });
          bars[fixture] = txt(bar);
          rec.note(`${fixture}: status bar (zh) = ${txt(bar)} | ${JSON.stringify(bar?.buttons?.map((b) => b.text))}`);
          rec.check(`${fixture}: bar is 托管中 · 待命 with 记录 / 暂停 / 退出托管 and no 下次最早`, bar?.state === 'idle' && ['records', 'pause', 'exit'].every((a) => bar.buttons.some((b) => b.action === a)) && !/下次最早/.test(txt(bar)), txt(bar));
          m82.check(`${fixture}: bar says there is no usable advice right now`, /现在没有可用的建议/.test(txt(bar)), txt(bar));
        } catch (error) {
          rec.fail(`${fixture}: sub-scenario aborted`, error.message);
        } finally {
          await sc.stop();
        }
      }
      rec.note(`both standby shapes: windowMismatch bar = ${bars.windowMismatch} | textOnly bar = ${bars.textOnly} (共用 no_advice 的句子，PM 判定为已知限制，不判失败)`);
    },
  },

  {
    id: 'M-97',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器读状态条',
    title: '刚回满：读数过期时待命，新读数之后恢复（含 M-82 的读数过期成因）',
    async run(ctx, rec) {
      const m82 = ctx.sub('M-82.stale', 'M-82 状态条二：托管中 · 待命（读数过期成因，M-97 的场景）', '真应用 + 假 CPA；浏览器');
      const sc = await ctx.scene({ name: 'm97-refill', fixture: 'managedRefillSoon' });
      const { w0 } = await joinFlip(sc, rec);
      // Nothing is refreshed: wait until the application's own clock passes a's refill instant.
      const pool = await L.waitUntil(async () => {
        const lending = await L.getLending(sc);
        const p = lending.pools[0];
        return p && p.state !== 'advised' ? p : null;
      }, { timeout: 260_000, every: 3000, label: "a's reading to go stale (its refill instant passed)" }).catch(() => null);
      rec.check("① a's reading is treated as stale once its refill instant passed: the pool no longer advises", Boolean(pool), pool ? `pool state ${pool.state}` : 'still advised after 260 s');
      const idle = await settleSoft(sc, ['idle'], 30_000, 'standby after the refill instant');
      rec.check('① state is standing by (idle), not paused', idle?.state === 'idle', `observed ${brief(idle ?? await L.managedOf(sc))}`);
      rec.check('① reason is a no-usable-advice reason (reading_stale or pool_too_small), not awaiting_next_reading', ['reading_stale', 'pool_too_small', 'no_advice'].includes(idle?.reason_code), brief(idle));
      rec.equal('① no PATCH while stale', (await L.patchCount(sc)) - w0, 0);
      const stale = await readBar(ctx, sc, { shot: { id: 'M-97', name: 'bar-stale-idle' } });
      rec.note(`① bar (zh): ${txt(stale.bar)}`);
      m82.check('① bar is 托管中 · 待命 and has no 下次最早', stale.bar?.state === 'idle' && !/下次最早/.test(txt(stale.bar)), txt(stale.bar));
      // ② five minutes on, a new reading: a has refilled, the order flips, only recorded
      await sc.ctl.advanceClock(5 * L.MINUTE);
      await L.refreshAll(sc);
      await L.sleep(2 * TICK + 1000);
      const waiting = await L.managedOf(sc);
      rec.check('② after the first new reading it is running (waiting for confirmation), not standing by', waiting?.state === 'running', `observed ${brief(waiting)}`);
      rec.equal('② and still nothing written', (await L.patchCount(sc)) - w0, 0);
      // ③ the second reading confirms
      await L.refreshAll(sc);
      await waitForWrites(sc, w0 + 2, { timeout: 50_000, label: '③ the loop writes after the second reading' }).catch((error) => rec.fail('③ the loop writes', error.message));
      await L.sleep(2000);
      rec.equal('③ b -10 then a 0', pairs((await L.writeLog(sc)).slice(w0)), [[BN, -10], [A, 0]]);
      const end = await L.managedOf(sc);
      rec.check('③ back to running, no pause or error on the way', end?.state === 'running' && (await auditRows(sc, /^lending\.managed\.(pause|failed)/)).length === 0, `${brief(end)}`);
    },
  },

  {
    id: 'M-86',
    lane: 2,
    layer: '真应用 + 假 CPA；浏览器（加入走 API，界面确认部分见 M-90 的 F-1）；多池判定见后端单测',
    title: '同一供应商下的多个池：同一个状态；至少一个池有建议就是托管中',
    async run(ctx, rec) {
      const edge = await ctx.edge();
      // A. two pools of one provider
      let sc = await ctx.scene({ name: 'm86a-twopools', fixture: 'revTwoPools' });
      try {
        const joined = await L.joinProvider(sc, 'codex');
        rec.check('A: join (API) answers 200 and writes one card per pool', joined.status === 200 && (await L.patchCount(sc)) === 2, `${joined.status} writes=${await L.patchCount(sc)}`);
        const opened = await B.openPage(edge, sc);
        try {
          await opened.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
          const barTexts = () => B.allTextsOf(opened.page, '[data-lending-managed-bar]');
          const barStates = () => opened.page.locator('[data-lending-managed-bar]').evaluateAll((nodes) => nodes.map((n) => n.getAttribute('data-lending-managed-bar')));
          const texts = await barTexts();
          rec.check('A: two pools show two bars with identical content', texts.length === 2 && texts[0] === texts[1], JSON.stringify(texts));
          const headerTags = await opened.page.locator('[data-lending-pool] [data-lending-managed-tag]').count();
          rec.equal('A: no managed tag on the pool header rows', headerTags, 0);
          await B.shoot(opened.page, 'M-86', 'two-pools-running');
          const waitStates = async (expected, label) => L.waitUntil(async () => {
            const states = await barStates();
            return states.length === 2 && states.every((s) => s === expected) ? states : null;
          }, { timeout: 15_000, every: 300, label }).then(() => true, () => false);
          await opened.page.locator('[data-lending-managed-action="pause"]').first().click();
          rec.check('A: pausing on one pool pauses both bars', await waitStates('paused', 'both bars paused'), JSON.stringify(await barStates()));
          rec.equal('A: API agrees (one provider paused)', (await L.managedOf(sc))?.state, 'paused');
          await opened.page.locator('[data-lending-managed-action="resume"]').first().click();
          rec.check('A: resuming on one pool resumes both bars', await waitStates('running', 'both bars running'), JSON.stringify(await barStates()));
          await opened.page.locator('[data-lending-managed-action="exit"]').first().click();
          await opened.page.locator('[data-lending-managed-exit-confirm]').first().click();
          await L.waitUntil(async () => (await opened.page.locator('[data-lending-managed-bar]').count()) === 0, { timeout: 15_000, every: 300, label: 'bars gone after exit' }).catch(() => {});
          const joinButtons = await opened.page.locator('[data-lending-managed-join]').count();
          rec.check('A: after leaving, both pools offer 加入托管 again and no bar remains', (await opened.page.locator('[data-lending-managed-bar]').count()) === 0 && joinButtons === 2, `bars=${await opened.page.locator('[data-lending-managed-bar]').count()} join buttons=${joinButtons}`);
          rec.equal('A: API agrees (not managed)', (await L.getManaged(sc)).providers, []);
        } finally { await opened.close(); }
      } catch (error) {
        rec.fail('A: sub-scenario aborted', error.message);
      } finally { await sc.stop(); }

      // B. one pool with advice, one without: the provider stays running
      sc = await ctx.scene({ name: 'm86b-mixed', fixture: 'managedMixedWindow' });
      try {
        const joined = await L.joinProvider(sc, 'codex');
        rec.check('B: join (API) answers 200', joined.status === 200, `${joined.status}`);
        await L.sleep(3 * TICK + 2000);
        const state = await L.managedOf(sc);
        rec.check('B: provider is running, not standing by, although the Plus pool has no advice', state?.state === 'running', `observed ${brief(state)}`);
        const lending = await L.getLending(sc);
        rec.note(`B: pools ${JSON.stringify(lending.pools.map((p) => [p.id, p.state, p.managed_state]))}`);
        rec.check('B: every pool of the provider reports the same managed state', new Set(lending.pools.map((p) => p.managed_state)).size === 1, JSON.stringify(lending.pools.map((p) => p.managed_state)));
        const opened = await B.openPage(edge, sc);
        try {
          await opened.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
          const states = await opened.page.locator('[data-lending-managed-bar]').evaluateAll((nodes) => nodes.map((n) => n.getAttribute('data-lending-managed-bar')));
          rec.note(`B: bars shown: ${JSON.stringify(states)}`);
          rec.check('B: all bars shown say the same state (running)', states.length >= 1 && states.every((s) => s === 'running'), JSON.stringify(states));
          rec.check('B: BOTH pools show a bar (case: 两个池的状态条同一状态) - the no-advice Plus pool is rendered without one', states.length === lending.pools.length, `bars=${states.length} pools=${lending.pools.length}`);
          await B.shoot(opened.page, 'M-86', 'mixed-window-running');
        } finally { await opened.close(); }
      } catch (error) {
        rec.fail('B: sub-scenario aborted', error.message);
      } finally { await sc.stop(); }
      rec.note('the pool-combination rules (both advised / one advised / one read failed / none) are backend unit claims: TestOneUsablePoolKeepsTheProviderHosted, TestNoAdviceGoesIdleAndStaleNamesTheReading, TestAdviceReadFailureLeavesStateAlone, TestOnePoolLosingItsChangeDropsThatPoolsProposal');
    },
  },

  {
    id: 'M-88',
    lane: 1,
    layer: '真应用 + 假 CPA',
    title: '继续托管：从现在的数字重新算，仍要再确认一次',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm88-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      const paused = await L.pauseProvider(sc, 'codex');
      rec.check('pause answers 200', paused.status === 200, `${paused.status}`);
      await sc.ctl.setPriority(A, 5);
      await sc.ctl.resetWriteCounters();
      const wBefore = await L.patchCount(sc);
      const resumed = await L.resumeProvider(sc, 'codex');
      rec.check('resume answers 200', resumed.status === 200, `${resumed.status}`);
      const state = await L.managedOf(sc);
      rec.check('running again and not judged a hand edit (baseline re-based to a 5, b 0)', state?.state === 'running', brief(state));
      const audit = await auditRows(sc, /^lending\.managed\.resume$/);
      rec.check('one lending.managed.resume audit row', audit.length === 1, JSON.stringify(audit.map((e) => [e.target_id, e.details])));
      const lending = await L.getLending(sc);
      const cards = Object.fromEntries(lending.pools[0].cards.map((c) => [c.name, [c.suggested_priority, c.priority, c.needs_change]]));
      rec.equal('advice recomputed from the current numbers: H = 5, so b 0 → 5 and a 5 → -5', [cards[BN], cards[A]], [[5, 0, true], [-5, 5, true]]);
      await expectQuiet(sc, rec, wBefore, 3, 'right after resuming (needs another confirmation)');
      await L.refreshAll(sc);
      await waitForWrites(sc, wBefore + 2, { timeout: 50_000, label: 'the loop writes after a newer reading' }).catch((error) => rec.fail('the loop writes after the new reading', error.message));
      await L.sleep(2000);
      rec.equal('written in ascending order of the advice: a -5 first, b 5 second', pairs((await L.writeLog(sc)).slice(wBefore)), [[A, -5], [BN, 5]]);
      const prios = await L.priorities(sc);
      rec.equal('end state a -5, b 5', [prios[A], prios[BN]], [-5, 5]);
      rec.note(`w0=${w0}; the pre-pause plan (a -10, b 0) was not used`);
    },
  },

  {
    id: 'M-89',
    lane: 1,
    layer: '真应用 + 假 CPA；浏览器',
    title: '退出托管',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm89-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      await firstReading(sc, rec);
      await L.sleep(2 * TICK);
      await L.refreshAll(sc);
      await waitForWrites(sc, w0 + 2, { label: 'one automatic adjustment' });
      await L.sleep(2000);
      const lastBatch = (await L.managedOf(sc))?.last_adjustment?.batch_id;
      rec.check('an automatic batch exists before leaving', Boolean(lastBatch), String(lastBatch));
      const wBefore = await L.patchCount(sc);
      const edge = await ctx.edge();
      const opened = await B.openPage(edge, sc);
      try {
        await opened.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
        await opened.page.locator('[data-lending-managed-action="exit"]').first().click();
        const dialog = opened.page.locator('[data-lending-managed-exit-dialog] [role="dialog"]').first();
        await dialog.waitFor({ timeout: 10_000 });
        const dialogText = B.flat(await dialog.innerText());
        rec.note(`exit dialog (zh): ${dialogText}`);
        rec.check('exit dialog says the numbers already set stay and are not changed back', /退出后 OMC 不再自动调，已经设好的数字保持不变，不会改回去。/.test(dialogText), dialogText);
        await B.shoot(opened.page, 'M-89', 'exit-dialog');
        await opened.page.locator('[data-lending-managed-exit-confirm]').first().click();
        await L.waitUntil(async () => (await L.getManaged(sc)).providers.length === 0, { timeout: 15_000, every: 300, label: 'provider left' });
        rec.equal('leaving wrote nothing', (await L.patchCount(sc)) - wBefore, 0);
        const audit = await auditRows(sc, /^lending\.managed\.exit$/);
        rec.check('one lending.managed.exit audit row naming the provider', audit.length === 1 && audit[0].target_id === 'codex', JSON.stringify(audit.map((e) => [e.target_id, e.details])));
        await opened.page.reload({ waitUntil: 'domcontentloaded' });
        await opened.page.locator('[data-lending-pool]').first().waitFor({ timeout: 20_000 });
        rec.equal('the status bar is gone', await opened.page.locator('[data-lending-managed-bar]').count(), 0);
        rec.check('the pool offers 加入托管 again', (await opened.page.locator('[data-lending-managed-join]').count()) >= 1, 'no join button');
        const revertBar = await B.textOf(opened.page, '[data-lending-revert-bar]');
        rec.note(`revert bar after leaving (zh): ${revertBar}`);
        rec.check('the revert bar points at the last automatic batch and says 最近一次调节 · 撤回', revertBar != null && /最近一次调节/.test(revertBar) && /撤回/.test(revertBar), String(revertBar));
        await B.shoot(opened.page, 'M-89', 'after-exit');
      } finally { await opened.close(); }
      // a later advice change no longer writes
      await sc.ctl.advanceClock(1.6 * L.DAY);
      await L.refreshAll(sc);
      await L.sleep(2 * TICK + 1000);
      await L.refreshAll(sc);
      await expectQuiet(sc, rec, wBefore, 4, 'after leaving, advice changed twice');
      // revert is allowed again after leaving
      const preview = await L.api(sc, 'GET', `/management/quota/lending/batches/${lastBatch}/revert`);
      rec.check('revert preview answers 200', preview.status === 200, `${preview.status} ${preview.text.slice(0, 160)}`);
      const reverted = await L.api(sc, 'POST', `/management/quota/lending/batches/${lastBatch}/revert`, {});
      rec.check('revert of the last automatic batch answers 200', reverted.status === 200, `${reverted.status} ${reverted.text.slice(0, 200)}`);
      const prios = await L.priorities(sc);
      rec.note(`numbers after the revert: a ${prios[A]}, b ${prios[BN]}`);
    },
  },

  {
    id: 'M-90',
    lane: 2,
    layer: '浏览器（真应用 + 假 CPA）；F-1 修好之后：界面确认加入、双击、键盘激活',
    title: '加入托管确认单的取消与键盘（F-1 之后：界面确认与双击只发一次）',
    async run(ctx, rec) {
      const f1 = ctx.sub('M-77.confirm', 'M-90 经界面点「加入托管」确认（F-1 已修）：请求 200、只发一次、托管开启', '浏览器（真应用）');
      const obs = ctx.sub('M-90.focus', 'M-90 焦点回位与 Tab 圈定（范围外观察，PM 判问题 11 不改；只记不判）', '浏览器（真应用）');
      const sc = await ctx.scene({ name: 'm90-providers', fixture: 'managedProviders' });
      const edge = await ctx.edge();
      const opened = await B.openPage(edge, sc);
      const page = opened.page;
      const joinButton = page.locator('[data-lending-pool="codex:pro"] [data-lending-managed-join]').first();
      const dialogLocator = page.locator('[data-lending-managed-join-dialog] [role="dialog"]').first();
      const activeIsJoin = () => page.evaluate(() => document.activeElement?.hasAttribute('data-lending-managed-join') ?? false);
      try {
        // cancel
        await joinButton.click();
        await dialogLocator.waitFor({ timeout: 10_000 });
        await dialogLocator.getByRole('button', { name: /取\s*消/ }).click();
        await dialogLocator.waitFor({ state: 'hidden', timeout: 10_000 });
        await L.sleep(700); // antd hands focus back after the close animation, not at the first frame
        obs.note(`cancel: focus after the dialog closed is ${await page.evaluate(() => document.activeElement?.tagName)}; on 加入托管: ${await activeIsJoin()}`);
        // Escape
        await joinButton.click();
        await dialogLocator.waitFor({ timeout: 10_000 });
        await page.keyboard.press('Escape');
        await dialogLocator.waitFor({ state: 'hidden', timeout: 10_000 });
        await L.sleep(700);
        obs.note(`Escape: focus after the dialog closed is ${await page.evaluate(() => document.activeElement?.tagName)}; on 加入托管: ${await activeIsJoin()}`);
        rec.equal('Escape closed the dialog (it is hidden)', await dialogLocator.isVisible(), false);
        // keyboard activation of 取消: focus the button and press Enter
        await joinButton.click();
        await dialogLocator.waitFor({ timeout: 10_000 });
        await dialogLocator.getByRole('button', { name: /取\s*消/ }).focus();
        await page.keyboard.press('Enter');
        await dialogLocator.waitFor({ state: 'hidden', timeout: 10_000 }).then(() => rec.ok('取消 can be activated from the keyboard (Enter) and closes the dialog'), (error) => rec.fail('取消 can be activated from the keyboard', error.message));
        rec.equal('none of the three closings wrote anything or started managed mode', [await L.patchCount(sc), (await L.getManaged(sc)).providers], [0, []]);
        // role, name and tab order
        await joinButton.click();
        await dialogLocator.waitFor({ timeout: 10_000 });
        const labelled = await dialogLocator.evaluate((node) => ({ role: node.getAttribute('role'), label: node.getAttribute('aria-label'), by: node.getAttribute('aria-labelledby') ? document.getElementById(node.getAttribute('aria-labelledby'))?.innerText : null }));
        rec.check('the dialog has role dialog and a name taken from its title', labelled.role === 'dialog' && /凭证交给 OMC 托管/.test(`${labelled.label ?? ''}${labelled.by ?? ''}`), JSON.stringify(labelled));
        const inside = [];
        for (let i = 0; i < 8; i += 1) {
          await page.keyboard.press('Tab');
          await L.sleep(200); // the dialog's focus sentinels hand focus on a moment after the key
          inside.push(await page.evaluate(() => Boolean(document.activeElement?.closest('[role="dialog"]'))));
        }
        obs.note(`Tab x8: focus inside the dialog after each press = ${JSON.stringify(inside)}`);
        // F-1 is fixed: confirm through the page with a double click and read what was sent and answered
        const seen = [];
        page.on('request', (request) => { if (request.method() === 'POST' && /\/lending\/managed\/providers\//.test(request.url())) seen.push({ url: request.url().replace(/^https?:\/\/[^/]+/, ''), body: request.postData() }); });
        const answers = [];
        page.on('response', async (response) => { if (response.request().method() === 'POST' && /\/lending\/managed\/providers\//.test(response.url())) answers.push({ status: response.status(), body: (await response.text().catch(() => '')).slice(0, 300) }); });
        const confirm = dialogLocator.locator('[data-lending-managed-join-confirm]').first();
        await confirm.dblclick();
        await L.sleep(2500);
        rec.note(`confirm: requests ${JSON.stringify(seen)} answers ${JSON.stringify(answers)}`);
        await B.shoot(page, 'M-90', 'confirm-after-double-click');
        f1.check('经界面点「加入托管」确认：真后端回 200（F-1 已修，请求体只带 cards）', answers.length >= 1 && answers[0].status === 200, `answers=${JSON.stringify(answers)}; request body=${String(seen[0]?.body).slice(0, 160)}`);
        rec.check('a double click sends the join request once', seen.length === 1, `requests=${seen.length}`);
        const afterJoin = await settleSoft(sc, ['running', 'idle'], 15_000, 'codex managed after the confirm', 'codex');
        rec.check('codex is managed after the confirm and the configure-first batch wrote one card', Boolean(afterJoin) && (await L.patchCount(sc)) === 1, `${brief(afterJoin)} writes=${await L.patchCount(sc)}`);
      } finally { await opened.close(); }

      // Keyboard activation of 加入托管 itself, in the same environment with the other provider that
      // still has advice (codex is managed by now, claude is not).
      const opened2 = await B.openPage(edge, sc);
      try {
        const page2 = opened2.page;
        const claudeJoin = page2.locator('[data-lending-pool^="claude"] [data-lending-managed-join]').first();
        await claudeJoin.waitFor({ timeout: 20_000 });
        const writesBefore = await L.patchCount(sc);
        await claudeJoin.click();
        const dialog2 = page2.locator('[data-lending-managed-join-dialog] [role="dialog"]').first();
        await dialog2.waitFor({ timeout: 10_000 });
        await dialog2.locator('[data-lending-managed-join-confirm]').first().focus();
        await page2.keyboard.press('Enter');
        const joined2 = await settleSoft(sc, ['running', 'idle'], 20_000, 'claude managed after the keyboard confirm', 'claude');
        rec.check('加入托管 can be activated from the keyboard (Enter) and joins', Boolean(joined2) && (await L.patchCount(sc)) === writesBefore + 1, `${brief(joined2)} writes=${(await L.patchCount(sc)) - writesBefore}`);
      } catch (error) {
        rec.fail('keyboard activation of 加入托管 aborted', error.message);
      } finally { await opened2.close(); }
    },
  },

  {
    id: 'M-84',
    lane: 2,
    layer: '浏览器（托管状态接口打桩，只验前端对每个错误码的措辞；真应用路径见 M-101、M-163）',
    title: '状态条四：已暂停 · 出错的各句（逐个错误码）',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm84-stub', fixture: 'managedFlip' });
      const edge = await ctx.edge();
      await joinFlip(sc, rec);
      const base = (await L.managedOf(sc));
      const failed = (values, reason) => ({ providers: [{ ...base, state: 'failed', reason_code: 'write_failed', reason, reason_values: values, next_earliest_ms: null }] });
      const table = [
        ['refused', { card_name: 'codex-demo-a.json', error_code: 'refused' }, 'A write failed after the retry', 'codex-demo-a.json 没写进去，CPA 没有接受'],
        ['readback_mismatch', { card_name: 'codex-demo-a.json', error_code: 'readback_mismatch' }, 'A write failed after the retry', 'codex-demo-a.json 没写进去，读回来还是旧数字'],
        ['unknown', { card_name: 'codex-demo-a.json', error_code: 'unknown' }, 'A write failed after the retry', 'codex-demo-a.json 没读到现在的数字，请到卡详情核对；已自动再试 1 次'],
        ['gateway_unavailable', { error_code: 'gateway_unavailable' }, 'A write failed after the retry', '连不上 CPA，没有改动任何卡'],
        ['record_unavailable', { error_code: 'record_unavailable' }, 'A write failed after the retry', '记录写不进，没有改动任何卡'],
        ['needs_review', { error_code: 'needs_review' }, 'A write failed after the retry', '这批的记录没存全，请到卡详情核对现在的数字'],
      ];
      for (const [code, values, reason, sentence] of table) {
        const opened = await B.openPage(edge, sc, { managedStub: failed(values, reason) });
        try {
          await opened.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
          const bar = await B.statusBar(opened.page, 'codex');
          rec.note(`${code}: bar (zh) = ${txt(bar)}`);
          rec.check(`${code}: bar carries exactly 「${sentence}」`, txt(bar).includes(sentence), txt(bar));
          const onlyUncertainHasRetry = code === 'unknown' ? /已自动再试 1 次/.test(txt(bar)) : !/已自动再试/.test(txt(bar));
          rec.check(`${code}: 「已自动再试 1 次」 appears only on the uncertain sentence`, onlyUncertainHasRetry, txt(bar));
          rec.check(`${code}: bar is 已暂停 · 出错 and offers 重试 / 退出托管 with no 下次最早`, bar?.state === 'failed' && bar.buttons.some((b) => b.action === 'retry') && bar.buttons.some((b) => b.action === 'exit') && !/下次最早/.test(txt(bar)), txt(bar));
          if (code === 'unknown') rec.check('unknown: never worded as 没写进去', !/没写进去/.test(txt(bar)), txt(bar));
          if (code === 'refused') await B.shoot(opened.page, 'M-84', 'bar-failed-refused-stubbed');
        } finally { await opened.close(); }
      }
      // PM-named observation (1): the loop's own panic
      const panic = await B.openPage(edge, sc, { managedStub: failed({ error_code: 'internal_error' }, 'The managed pass stopped unexpectedly') });
      try {
        await panic.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
        const bar = await B.statusBar(panic.page, 'codex');
        rec.note(`PM-1 internal_error: status bar (zh) shows ${txt(bar)}`);
        rec.check('internal_error: the bar speaks Chinese and tells the operator to check the card detail (contract: 托管停了，没有继续写，请到卡详情核对)', /托管停了，没有继续写，请到卡详情核对/.test(txt(bar)), `observed: ${txt(bar)}`);
        await B.shoot(panic.page, 'M-84', 'bar-failed-internal-error-stubbed');
      } finally { await panic.close(); }
    },
  },
];
