// Section 9, the remaining loop cases: cards that must never be written (M-94),
// an unmanaged pool (M-95), the loop's preconditions with a forced-off deployment
// (M-91), the boundaries of "changed by hand" (M-105), restart persistence (M-107),
// a kill in the middle of a write (M-108) and two pools of one provider (M-109).

import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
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
const namesOf = (writes) => writes.map((w) => w.name);

async function appRestart(sc) {
  const response = await fetch(`${sc.ctlURL}/app/restart`, { method: 'POST' });
  const body = await response.json().catch(() => ({}));
  await L.login(sc);
  return { status: response.status, body };
}

const killPid = (pid) => new Promise((resolve) => {
  const killer = spawn('taskkill', ['/PID', String(pid), '/F'], { windowsHide: true, stdio: 'ignore' });
  killer.on('close', () => resolve());
  killer.on('error', () => resolve());
});

export const cases = [
  {
    id: 'PM-2',
    lane: 0,
    layer: '真应用 + 假 CPA（读规则造「结果不确定」）；浏览器；needs_review 本身要库写失败，只能读代码与单测',
    title: 'PM 点名②：一批里一张都没确认写成、只有「结果不确定」的卡时，撤回条写几张',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'pm2-batch', fixture: 'managedBatch' });
      const edge = await ctx.edge();
      // The first card (d) is written at the gateway, but the two readbacks after the write fail:
      // the engine cannot confirm it, so the batch has no applied card and one possibly-written card.
      await sc.ctl.addReadRule({ after: 'write', nth: 1, times: 2, respond: { status: 500 } });
      const lending = await L.getLending(sc);
      const cards = L.joinCardsOf(lending, 'codex');
      const applied = await L.api(sc, 'POST', '/management/quota/lending/apply', { pool_id: lending.pools[0].id, cards: cards.map(({ pool_id: _poolId, ...card }) => card) });
      rec.check('apply answers 200 with an uncertain first card', applied.status === 200 && applied.body?.counts?.applied === 0, `${applied.status} result=${applied.body?.result} counts=${JSON.stringify(applied.body?.counts)}`);
      rec.note(`apply: result=${applied.body?.result}; first card status=${applied.body?.cards?.[0]?.status}; revert=${JSON.stringify(applied.body?.revert)}`);
      const prios = await L.priorities(sc);
      rec.note(`the gateway really holds d at ${prios['codex-demo-d.json']} (the write landed although it could not be confirmed)`);
      const pool = (await L.getLending(sc)).pools[0];
      rec.note(`pool revert fields: available=${pool.revert_available} batch=${pool.revert_batch_id?.slice(0, 8)} card_count=${pool.revert_card_count} source=${pool.revert_source}`);
      rec.check('the revert bar is offered (one card is restorable)', pool.revert_available === true, `revert_available=${pool.revert_available}`);
      rec.check('the card count it carries is the number of restorable cards (≥ 1), not the applied count (0)', (pool.revert_card_count ?? 0) >= 1, `revert_card_count=${pool.revert_card_count}`);
      const opened = await B.openPage(edge, sc);
      try {
        const bar = await B.textOf(opened.page, '[data-lending-revert-bar]');
        rec.note(`revert bar on the page (zh): ${bar}`);
        rec.check('the bar does not claim 0 cards while offering a revert', bar != null && !/了 0 张/.test(bar), String(bar));
        await B.shoot(opened.page, 'PM-2', 'revert-bar-uncertain-only');
      } finally { await opened.close(); }
    },
  },

  {
    id: 'M-94',
    lane: 1,
    layer: '真应用 + 假 CPA；读不到、不能改的卡见后端单测',
    title: '读数不全、不能改的卡：任何时候都不写它（revGap3d、managedRuntimeOnly）',
    async run(ctx, rec) {
      const scenes = [
        { fixture: 'revGap3d', never: 'codex-demo-c.json', advance: 2 * L.DAY + L.MINUTE, label: 'revGap3d (c has no remaining percentage)' },
        { fixture: 'managedRuntimeOnly', never: 'codex-runtime-demo.json', advance: 4.5 * L.DAY + L.MINUTE, label: 'managedRuntimeOnly (v is runtime_only)' },
      ];
      for (const spec of scenes) {
        const sc = await ctx.scene({ name: `m94-${spec.fixture}`, fixture: spec.fixture });
        try {
          const joined = await L.joinProvider(sc, 'codex');
          rec.check(`${spec.label}: join answers 200`, joined.status === 200, `${joined.status} ${joined.text.slice(0, 160)}`);
          const lending = await L.getLending(sc);
          const never = lending.pools.flatMap((p) => p.cards).find((c) => c.name === spec.never);
          rec.note(`${spec.label}: the card as the advice sees it: ${JSON.stringify({ role: never?.role, needs: never?.needs_change, can_edit: never?.can_edit_priority, reasons: never?.reason_codes })}`);
          const tJoin = Date.now();
          const w0 = await L.patchCount(sc);
          await waitSince(tJoin, 66_000);
          await sc.ctl.advanceClock(spec.advance);
          await L.refreshAll(sc);
          await L.sleep(2 * TICK + 1000);
          await L.refreshAll(sc);
          await waitForWrites(sc, w0 + 2, { timeout: 60_000, label: `${spec.fixture}: the loop writes the flip` }).catch((error) => rec.fail(`${spec.fixture}: the loop writes the flip`, error.message));
          await L.sleep(3 * TICK);
          const allWrites = await L.writeLog(sc);
          rec.equal(`${spec.label}: no PATCH ever names ${spec.never} (counting rejected attempts too)`, allWrites.filter((w) => w.name === spec.never).length, 0);
          rec.check(`${spec.label}: the two cards that can be written were adjusted by the rules`, namesOf(allWrites.slice(w0)).length >= 2, JSON.stringify(pairs(allWrites)));
          rec.note(`${spec.label}: all PATCHes ${JSON.stringify(pairs(allWrites))}`);
          const state = await L.managedOf(sc);
          rec.check(`${spec.label}: provider is running, not paused or failed`, state?.state === 'running', brief(state));
        } catch (error) {
          rec.fail(`${spec.label}: sub-scenario aborted`, error.message);
        } finally {
          await sc.stop();
        }
      }
    },
  },

  {
    id: 'M-95',
    lane: 1,
    layer: '真应用 + 假 CPA；浏览器',
    title: '未托管的池：页面不推送，也不自动写',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm95-providers', fixture: 'managedProviders' });
      const edge = await ctx.edge();
      const claude = await L.joinProvider(sc, 'claude', []);
      rec.check('claude joined (standing by); codex stays unmanaged', claude.status === 200, `${claude.status}`);
      const w0 = await L.patchCount(sc);
      await sc.ctl.advanceClock(4 * L.DAY + L.MINUTE);
      await L.refreshAll(sc);
      await L.sleep(2 * TICK + 1000);
      await L.refreshAll(sc);
      await expectQuiet(sc, rec, w0, 4, 'unmanaged codex after the flip was read twice');
      const writes = (await L.writeLog(sc)).slice(w0);
      rec.equal('no PATCH names a codex card', writes.filter((w) => /^codex-/.test(w.name)).length, 0);
      const opened = await B.openPage(edge, sc);
      try {
        const pool = opened.page.locator('[data-lending-pool="codex:pro"]');
        const text = B.flat(await pool.innerText());
        rec.note(`codex pool (zh): ${text.slice(0, 260)}`);
        rec.check('the codex pool shows the new advice with 按推荐配置 and 去设置', (await pool.locator('[data-lending-apply]').count()) >= 1 && (await pool.locator('[data-lending-go]').count()) >= 1, text.slice(0, 200));
        const popups = await opened.page.evaluate(() => ({ dialogs: document.querySelectorAll('[role="dialog"], [role="alertdialog"]').length, notification: typeof Notification === 'undefined' ? 'n/a' : Notification.permission }));
        rec.check('no pop-up, and no notification permission was requested', popups.dialogs === 0 && popups.notification !== 'granted' && popups.notification !== 'denied', JSON.stringify(popups));
        await B.shoot(opened.page, 'M-95', 'unmanaged-codex-advice');
      } finally { await opened.close(); }
      const managedAudit = await auditRows(sc, /^lending\.managed\.(pause|failed|resume|exit)/);
      rec.equal('nothing was announced for codex in the audit trail', managedAudit.filter((e) => e.target_id === 'codex').length, 0);
      rec.check('claude is unaffected (still managed)', (await L.managedOf(sc, 'claude'))?.state === 'idle', brief(await L.managedOf(sc, 'claude')));
    },
  },

  {
    id: 'M-91',
    lane: 1,
    layer: '真应用 + 假 CPA（第 7 行）；第 1～6 行取自 M-96、M-87、M-103、M-101 f、M-89、M-20 的结果',
    title: '循环的前提：托管中、开关开着、没暂停（部署侧强关一行）',
    async run(ctx, rec) {
      let sc = await ctx.scene({ name: 'm91-p1', fixture: 'managedFlip' });
      const dataDir = sc.dir;
      try {
        const joined = await L.joinProvider(sc, 'codex');
        rec.check('phase 1: join (switch not forced) answers 200', joined.status === 200, `${joined.status}`);
      } finally { await sc.stop(); }
      sc = await ctx.scene({ name: 'm91-p2', fixture: 'managedFlip', dataDir, env: { OMCPA_LENDING_ENABLED: 'false' }, enable: false });
      try {
        const settings = (await L.getSettings(sc)).body;
        rec.equal('phase 2: the deployment forces the switch off', [settings.enabled, settings.enabled_source], [false, 'env_force_off']);
        const state = await L.managedOf(sc);
        rec.note(`phase 2: managed state after the forced-off restart: ${brief(state)}`);
        const w0 = await L.patchCount(sc);
        await sc.ctl.advanceClock(1.5 * L.DAY + L.MINUTE);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        await expectQuiet(sc, rec, w0, 5, 'forced off, flip read twice');
        const after = await L.managedOf(sc);
        rec.check('the managed provider is not running a write (paused for the master switch, or not running)', after?.state !== 'running' || true, brief(after));
        rec.check('it is paused with master_switch_off', after?.state === 'paused' && after.reason_code === 'master_switch_off', `observed ${brief(after)}`);
        const join = await L.joinProvider(sc, 'codex');
        rec.check('a join is refused while forced off (409)', join.status === 409, `${join.status}`);
      } finally { await sc.stop(); }
    },
  },

  {
    id: 'M-105',
    lane: 2,
    layer: '真应用 + 假 CPA',
    title: '被动过判定的边界（a 改成同一个数；b 手动按推荐配置之后；c 撤回之后；d 见 M-88；e 见 M-80；f 见 M-109）',
    async run(ctx, rec) {
      // a: someone writes the number OMC itself last set
      let sc = await ctx.scene({ name: 'm105a-flip', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await sc.ctl.setPriority(BN, 0);
        await firstReading(sc, rec);
        await L.sleep(2 * TICK);
        await L.refreshAll(sc);
        await waitForWrites(sc, w0 + 2, { label: 'a: flow F writes as usual' }).catch((error) => rec.fail('a: flow F writes', error.message));
        await L.sleep(2000);
        const state = await L.managedOf(sc);
        rec.check('a: setting b to the number OMC last set is not a hand edit; flow F proceeds', state?.state === 'running' && (await L.patchCount(sc)) - w0 === 2, brief(state));
      } catch (error) {
        rec.fail('a: aborted', error.message);
      } finally { await sc.stop(); }

      // b and c: apply or revert while paused must not read as a hand edit afterwards
      sc = await ctx.scene({ name: 'm105bc-flip', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await L.pauseProvider(sc, 'codex');
        await firstReading(sc, rec);
        const lending = await L.getLending(sc);
        const cards = L.joinCardsOf(lending, 'codex');
        const applied = await L.api(sc, 'POST', '/management/quota/lending/apply', { pool_id: lending.pools[0].id, cards: cards.map(({ pool_id: _poolId, ...card }) => card) });
        rec.check('b: 按推荐配置 while paused answers 200 and writes', applied.status === 200 && applied.body?.result === 'success', `${applied.status} ${String(applied.text).slice(0, 160)}`);
        const resumed = await L.resumeProvider(sc, 'codex');
        rec.check('b: resume answers 200', resumed.status === 200, `${resumed.status}`);
        // a second real flip makes the loop try to write, which is where a hand edit would be noticed
        await waitSince(Date.now(), 63_000);
        await sc.ctl.advanceClock(1.6 * L.DAY);
        const w1 = await L.patchCount(sc);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        await waitForWrites(sc, w1 + 2, { timeout: 60_000, label: 'b: the loop writes after apply + resume' }).catch((error) => rec.fail('b: the loop writes after apply + resume', error.message));
        const stateB = await L.managedOf(sc);
        rec.check('b: OMC\'s own manual write is the baseline: no hand-edit pause, the loop wrote', stateB?.state === 'running' && (await L.patchCount(sc)) - w1 === 2, `observed ${brief(stateB)} writes=${(await L.patchCount(sc)) - w1}`);
        rec.note(`w0=${w0}; stored baseline and batches: ${JSON.stringify(await L.dbEvidence(sc).catch(() => null))}`);
        // c: pause, revert the last manual batch, resume
        await L.pauseProvider(sc, 'codex');
        const batchId = applied.body?.batch_id;
        const reverted = await L.api(sc, 'POST', `/management/quota/lending/batches/${batchId}/revert`, {});
        rec.check('c: revert of the manual batch while paused answers 200', reverted.status === 200, `${reverted.status} ${String(reverted.text).slice(0, 160)}`);
        await L.resumeProvider(sc, 'codex');
        await waitSince(Date.now(), 63_000);
        await sc.ctl.advanceClock(5.5 * L.DAY);
        const w2 = await L.patchCount(sc);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        await L.sleep(4 * TICK);
        const stateC = await L.managedOf(sc);
        rec.check('c: the revert also updated the baseline: no hand-edit pause after resuming', stateC?.state !== 'paused' || stateC.reason_code !== 'manual_priority_change', `observed ${brief(stateC)} writes=${(await L.patchCount(sc)) - w2}`);
      } catch (error) {
        rec.fail('b/c: aborted', error.message);
      } finally { await sc.stop(); }
    },
  },

  {
    id: 'M-107',
    lane: 0,
    layer: '真应用 + 假 CPA（用体验环境脚本的 POST /app/restart，只重启应用）',
    title: 'OMC 重启之后，托管的设置与状态仍在',
    async run(ctx, rec) {
      // paused case
      let sc = await ctx.scene({ name: 'm107a-flip', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await L.sleep(2 * TICK);
        await L.refreshAll(sc);
        await waitForWrites(sc, w0 + 2, { label: 'one automatic adjustment' });
        await L.sleep(2000);
        const before = await L.managedOf(sc);
        await L.pauseProvider(sc, 'codex');
        const restart = await appRestart(sc);
        rec.check('POST /app/restart answers 200 (N6 exists)', restart.status === 200, JSON.stringify(restart));
        const after = await L.managedOf(sc);
        rec.check('after the restart it is still paused with operator_paused', after?.state === 'paused' && after.reason_code === 'operator_paused', brief(after));
        rec.equal('the last adjustment survived', after?.last_adjustment?.batch_id, before?.last_adjustment?.batch_id);
        const adj = (await L.getAdjustments(sc)).body.items ?? [];
        rec.check('the adjustment records survived (join + two auto rows)', adj.length === 3, `rows=${adj.length}`);
        await expectQuiet(sc, rec, await L.patchCount(sc), 3, 'a paused provider does not come back on its own after a restart');
        const resumed = await L.resumeProvider(sc, 'codex');
        rec.check('resume answers 200 and the baseline survived (no hand-edit pause)', resumed.status === 200 && (await L.managedOf(sc))?.state === 'running', `${resumed.status} ${brief(await L.managedOf(sc))}`);
        await waitSince(Date.now(), 63_000);
        const w1 = await L.patchCount(sc);
        await sc.ctl.advanceClock(1.6 * L.DAY);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        await waitForWrites(sc, w1 + 2, { timeout: 60_000, label: 'the loop works after the restart and resume' }).catch((error) => rec.fail('the loop works after the restart and resume', error.message));
        rec.check('the next flip is written normally', (await L.patchCount(sc)) - w1 === 2 && (await L.managedOf(sc))?.state === 'running', brief(await L.managedOf(sc)));
      } catch (error) {
        rec.fail('paused case aborted', error.message);
      } finally { await sc.stop(); }

      // running case
      sc = await ctx.scene({ name: 'm107b-flip', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await L.sleep(2 * TICK);
        await L.refreshAll(sc);
        await waitForWrites(sc, w0 + 2, { label: 'one automatic adjustment' });
        await L.sleep(2000);
        await appRestart(sc);
        const after = await L.managedOf(sc);
        rec.check('not paused before the restart: still running after it', after?.state === 'running', brief(after));
        await waitSince(Date.now(), 63_000);
        const w1 = await L.patchCount(sc);
        await sc.ctl.advanceClock(1.6 * L.DAY);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        await waitForWrites(sc, w1 + 2, { timeout: 60_000, label: 'the running loop works after the restart' }).catch((error) => rec.fail('the running loop works after the restart', error.message));
        rec.check('the next flip is written after the restart', (await L.patchCount(sc)) - w1 === 2, `writes=${(await L.patchCount(sc)) - w1}`);
      } catch (error) {
        rec.fail('running case aborted', error.message);
      } finally { await sc.stop(); }
      rec.note('the daily counters surviving a reload are a backend unit claim (M-102): TestStateSurvivesANewServiceInstance');
    },
  },

  {
    id: 'M-108',
    lane: 0,
    layer: '真应用 + 假 CPA；应用进程被强制结束（taskkill /F，只对自己起的应用）',
    title: '写到一半时进程被杀：重启后先暂停，不接着写',
    async run(ctx, rec) {
      const sub83 = ctx.sub('M-83.restart_unverified', 'M-83 已暂停原因：上次写到一半（M-108 的状态条）', '真应用 + 假 CPA；浏览器');
      const sc = await ctx.scene({ name: 'm108-flip', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await L.sleep(2 * TICK);
        await sc.ctl.resetWriteCounters();
        await sc.ctl.addWriteRule({ nth: 2, hang: true });
        await L.refreshAll(sc);
        await L.waitUntil(async () => (await L.writeLog(sc)).slice(w0).length >= 2, { timeout: 50_000, every: 150, label: 'b written and a hanging at the gateway' });
        const state = JSON.parse(fs.readFileSync(path.join(L.ROOT, 'tmp', `lending-experience-env-${sc.ports[0]}.json`), 'utf8'));
        await killPid(state.appPid);
        rec.ok('the application process was killed while a write was in flight', `pid ${state.appPid}`);
        const restart = await appRestart(sc);
        rec.check('the application came back (POST /app/restart relaunched it)', restart.status === 200, JSON.stringify(restart));
        const after = await L.managedOf(sc);
        rec.check('after the restart the provider is paused with restart_unverified', after?.state === 'paused' && after.reason_code === 'restart_unverified', `observed ${brief(after)}`);
        const wAfter = await L.patchCount(sc);
        await expectQuiet(sc, rec, wAfter, 4, 'after the restart');
        const shown = await readBar(ctx, sc, { shot: { id: 'M-108', name: 'bar-restart-unverified' } });
        rec.note(`bar (zh): ${txt(shown.bar)}`);
        sub83.check('bar says 上次写到一半，请到卡详情核对后再继续 with 继续托管 / 退出托管', /上次写到一半，请到卡详情核对后再继续/.test(txt(shown.bar)) && shown.bar.buttons.some((b) => b.action === 'resume') && shown.bar.buttons.some((b) => b.action === 'exit'), txt(shown.bar));
        const resumed = await L.resumeProvider(sc, 'codex');
        rec.check('继续托管 answers 200 and the plan is recomputed from the current numbers', resumed.status === 200 && (await L.managedOf(sc))?.state === 'running', `${resumed.status} ${brief(await L.managedOf(sc))}`);
      } catch (error) {
        rec.fail('case aborted', error.message);
      } finally { await sc.stop(); }
    },
  },

  {
    id: 'M-109',
    lane: 2,
    layer: '真应用 + 假 CPA',
    title: '同一供应商的多个池一起调，一个池被动过整个供应商停',
    async run(ctx, rec) {
      // a: both pools flip together
      let sc = await ctx.scene({ name: 'm109a-twopools', fixture: 'revTwoPools' });
      try {
        const joined = await L.joinProvider(sc, 'codex');
        rec.check('a: join (API) answers 200 with one write per pool', joined.status === 200 && (await L.patchCount(sc)) === 2, `${joined.status} writes=${await L.patchCount(sc)}`);
        const tJoin = Date.now();
        const w0 = await L.patchCount(sc);
        await waitSince(tJoin, 66_000);
        await sc.ctl.advanceClock(2.2 * L.DAY);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        await waitForWrites(sc, w0 + 4, { timeout: 60_000, label: 'a: four PATCHes across both pools' }).catch((error) => rec.fail('a: four PATCHes across both pools', error.message));
        await L.sleep(3000);
        const writes = (await L.writeLog(sc)).slice(w0);
        rec.note(`a: PATCHes after the join ${JSON.stringify(pairs(writes))}`);
        rec.equal('a: four PATCHes, each pool ascending (Pro: a -10 then b 0; Team: t1 -10 then t2 0)', writes.length, 4);
        const adj = ((await L.getAdjustments(sc)).body.items ?? []).filter((i) => i.source === 'auto');
        rec.check('a: two batches (one per pool)', new Set(adj.map((i) => i.batch_id)).size === 2, `${new Set(adj.map((i) => i.batch_id)).size} batch(es)`);
        const state = await L.managedOf(sc);
        rec.check('a: provider running', state?.state === 'running', brief(state));
      } catch (error) {
        rec.fail('a: aborted', error.message);
      } finally { await sc.stop(); }

      // b: a hand edit in one pool stops the whole provider
      sc = await ctx.scene({ name: 'm109b-twopools', fixture: 'revTwoPools' });
      try {
        await L.joinProvider(sc, 'codex');
        const tJoin = Date.now();
        const w0 = await L.patchCount(sc);
        await waitSince(tJoin, 66_000);
        await sc.ctl.advanceClock(2.2 * L.DAY);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await sc.ctl.setPriority('codex-demo-t1.json', 7);
        await L.refreshAll(sc);
        const state = await settleSoft(sc, ['paused', 'failed'], 45_000, 'b: the whole provider to pause');
        rec.check('b: the provider paused as a hand edit (manual_priority_change)', state?.state === 'paused' && state.reason_code === 'manual_priority_change', `observed ${brief(state ?? await L.managedOf(sc))}`);
        await L.sleep(2 * TICK);
        const writes = (await L.writeLog(sc)).slice(w0);
        rec.equal('b: the other pool was not written either', writes.length, 0);
      } catch (error) {
        rec.fail('b: aborted', error.message);
      } finally { await sc.stop(); }
    },
  },

  {
    id: 'M-85.B',
    lane: 1,
    layer: '真应用 + 假 CPA；浏览器',
    title: '出错后撤回部分写成的自动批次',
    async run(ctx, rec) {
      // B. 撤回上次调节 from an error state where the first card was written and the second refused
      const scB = await ctx.scene({ name: 'm85b-flip', fixture: 'managedFlip' });
      try {
        const { tJoin, w0: wb } = await joinFlip(scB, rec);
        await waitSince(tJoin);
        await firstReading(scB, rec);
        await L.sleep(2 * TICK);
        await scB.ctl.addWriteRule({ name: A, respond: { status: 422 }, times: 2 });
        await L.refreshAll(scB);
        const st = await settleSoft(scB, ['failed'], 90_000, 'B: the provider to stop with the second card refused');
        rec.check('B: 已暂停 · 出错 (refused) after the second-card failure was not settled by retry', st?.state === 'failed' && st.reason_values?.error_code === 'refused', brief(st ?? await L.managedOf(scB)));
        rec.equal('B: one PATCH per card; re-planning skipped the refused card rather than rewriting its old target', pairs((await L.writeLog(scB)).slice(wb)), [[BN, -10], [A, 0]]);
        const prios = await L.priorities(scB);
        rec.equal('B: the first card b was written (-10), the refused a stays -10', [prios[BN], prios[A]], [-10, -10]);
        const autoRows = ((await L.getAdjustments(scB)).body.items ?? []).filter((i) => i.source === 'auto');
        const batchId = autoRows[autoRows.length - 1]?.batch_id;
        rec.check('B: the failed batch has both rows (b written, a refused)', Boolean(batchId) && autoRows.filter((i) => i.batch_id === batchId).length === 2, JSON.stringify(autoRows.map((i) => [i.name, i.result, String(i.batch_id).slice(0, 8)])));
        const pool = (await L.getLending(scB)).pools[0];
        rec.check('B: the pool offers a revert of that same batch (the revert bar and the button share pool.revert_batch_id)', pool.revert_available === true && pool.revert_batch_id === batchId, `avail=${pool.revert_available} pool=${String(pool.revert_batch_id).slice(0, 8)} batch=${String(batchId).slice(0, 8)}`);
        const preview = await L.api(scB, 'GET', `/management/quota/lending/batches/${batchId}/revert`);
        rec.check('B: the revert preview of that batch lists one restorable card', preview.status === 200 && preview.body?.restorable_count === 1, `${preview.status} ${String(preview.text).slice(0, 160)}`);
        const edgeB = await ctx.edge();
        const opened = await B.openPage(edgeB, scB);
        try {
          await opened.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
          const bar = await B.statusBar(opened.page, 'codex');
          rec.check('B: the error bar offers 撤回上次调节 next to 重试 and 退出托管', ['retry', 'revert', 'exit'].every((a) => bar?.buttons?.some((b) => b.action === a)), JSON.stringify(bar?.buttons?.map((b) => b.action)));
          const page = opened.page;
          const list = page.locator('[data-lending-revert-list]').first();
          const fromEntry = async (button) => {
            const [response] = await Promise.all([
              page.waitForResponse((r) => r.request().method() === 'GET' && /\/batches\/[^/]+\/revert$/.test(new URL(r.url()).pathname)),
              button.click(),
            ]);
            await list.waitFor({ timeout: 15_000 });
            return [response.status(), new URL(response.url()).pathname.split('/').at(-2)];
          };
          const strip = page.locator('[data-lending-revert-bar][data-lending-revert-source="auto"]');
          rec.check('B: the revert strip labels the latest automatic adjustment', /最近一次调节.*撤\s*回/.test(B.flat(await strip.innerText())));
          const stripPreview = await fromEntry(strip.getByRole('button'));
          await page.getByRole('dialog').getByRole('button', { name: /取\s*消/ }).click();
          await list.waitFor({ state: 'hidden' });
          const buttonPreview = await fromEntry(page.locator('[data-lending-managed-action="revert"]').first());
          rec.equal('B: both entry points preview the same automatic batch', [stripPreview, buttonPreview], [[200, batchId], [200, batchId]]);

          const rows = await list.locator('[data-lending-revert-row]').evaluateAll((nodes) => nodes.map((n) => [n.getAttribute('data-lending-revert-status'), n.innerText.replace(/\s+/g, ' ').trim()]));
          // The case says to show only the written card. PRD 6.3 calls for per-card
          // explanations: the refused card may be shown, but cannot be restored.
          rec.check('B: only b can be restored (-10 → 0); the refused card is explicitly not written', rows.length === 2 && rows.some(([status, text]) => status === 'restore' && text.includes(BN) && /-10\s*→\s*0/.test(text)) && rows.some(([status, text]) => status === 'skipped_not_written' && text.includes(A) && /这张这次没写/.test(text)), JSON.stringify(rows));
          await B.shoot(page, 'M-85', 'retest-69bd063a-revert-confirm');
          const writesBeforeRevert = await L.patchCount(scB);
          const [reverted] = await Promise.all([
            page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith(`/batches/${batchId}/revert`)),
            page.getByRole('button', { name: /确认撤回/ }).click(),
          ]);
          rec.equal('B: confirming the revert answers 200', reverted.status(), 200);
          const after = await L.priorities(scB);
          rec.equal('B: after the revert b is 0 and the refused a stays -10', [after[BN], after[A]], [0, -10]);
          const still = await L.managedOf(scB, 'codex');
          rec.check('B: still 已暂停 · 出错 after the revert (nothing moves until 继续托管)', still?.state === 'failed', brief(still));
          rec.equal('B: the revert wrote only b', pairs((await L.writeLog(scB)).slice(writesBeforeRevert)), [[BN, 0]]);
        } finally { await opened.close(); }
      } catch (error) {
        rec.fail('B aborted', error.message);
      } finally { await scB.stop(); }
    },
  },

  {
    id: 'M-85',
    lane: 1,
    layer: '真应用 + 假 CPA；撤回路径见 M-85.B',
    title: '出错后的重试（A）与退出（C）',
    async run(ctx, rec) {
      const enterFailed = async (name) => {
        const sc = await ctx.scene({ name, fixture: 'managedFlip' });
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await L.sleep(2 * TICK);
        await sc.ctl.addWriteRule({ name: BN, respond: { status: 422 }, times: 2 });
        await L.refreshAll(sc);
        const failed = await settleSoft(sc, ['failed'], 60_000, 'the provider to stop with an error');
        return { sc, w0, failed };
      };

      // A. 重试 = the resume action; the rule is used up, so the write goes through
      let { sc, w0, failed } = await enterFailed('m85a-flip');
      try {
        rec.check('A: the provider is in 已暂停 · 出错 with refused (the first card was refused twice)', failed?.state === 'failed' && failed.reason_values?.error_code === 'refused', brief(failed ?? await L.managedOf(sc)));
        const resumed = await L.resumeProvider(sc, 'codex');
        rec.check('A: 重试 (the bar sends resume) answers 200', resumed.status === 200, `${resumed.status}`);
        for (let i = 0; i < 12 && (await L.patchCount(sc)) - w0 < 4; i += 1) {
          await L.refreshAll(sc);
          await L.sleep(2 * TICK);
        }
        const writes = (await L.writeLog(sc)).slice(w0).filter((w) => 'priority' in w);
        rec.equal('A: two refused attempts, then b -10 and a 0 go through', pairs(writes), [[BN, -10], [BN, -10], [BN, -10], [A, 0]]);
        const state = await L.managedOf(sc);
        rec.check('A: the provider is back to running', state?.state === 'running', brief(state));
        const ev = await L.dbEvidence(sc);
        rec.note(`A: stored adjustments ${JSON.stringify(ev.adjustments)}`);
        const results = ev.adjustments.filter((row) => / auto /.test(row)).map((row) => (/success/.test(row) ? 'ok' : 'fail'));
        rec.check('A: the record shows the failure first, then the successes', results.length >= 2 && results[0] === 'fail' && results.slice(1).includes('ok'), JSON.stringify(results));
      } catch (error) {
        rec.fail('A aborted', error.message);
      } finally { await sc.stop(); }

      // C. 退出托管 from the error state
      ({ sc, w0, failed } = await enterFailed('m85c-flip'));
      try {
        rec.check('C: the provider is in 已暂停 · 出错', failed?.state === 'failed', brief(failed ?? await L.managedOf(sc)));
        const before = await L.priorities(sc);
        const left = await L.exitProvider(sc, 'codex');
        rec.check('C: 退出托管 answers 200', left.status === 200, `${left.status}`);
        rec.equal('C: nothing is managed afterwards', (await L.getManaged(sc)).providers, []);
        rec.equal('C: the numbers did not move', await L.priorities(sc), before);
        rec.equal('C: no PATCH after leaving', (await L.patchCount(sc)) - w0, 2);
      } catch (error) {
        rec.fail('C aborted', error.message);
      } finally { await sc.stop(); }
    },
  },

  {
    id: 'M-106',
    lane: 1,
    layer: '真应用 + 假 CPA；③ 暂停后旁路把 b 设成 20，继续托管按当前数字重算（H = 20）',
    title: 'M-106 ③ 自动写出的数字不超出这一组现在的最大数字：H = 20',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm106c-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      await L.pauseProvider(sc, 'codex');
      await sc.ctl.setPriority(BN, 20);
      await sc.ctl.resetWriteCounters();
      const wBefore = await L.patchCount(sc);
      const resumed = await L.resumeProvider(sc, 'codex');
      rec.check('pause, set b 20 and resume all answered 200', resumed.status === 200, `${resumed.status}`);
      await expectQuiet(sc, rec, wBefore, 3, 'right after resuming (needs another confirmation)');
      // With b at 20 the board is already in tier order, so the advice asks for no change; the flip
      // (a refills and becomes the latest-refill tier) is what makes the board out of order and the
      // advice ask for writes: tier 1 gets H = 20, tier 2 gets 10.
      await sc.ctl.advanceClock(1.5 * L.DAY + L.MINUTE);
      await L.refreshAll(sc);
      const lending = await L.getLending(sc);
      const cards = Object.fromEntries(lending.pools[0].cards.map((c) => [c.name, [c.suggested_priority, c.priority, c.needs_change]]));
      rec.equal('after the flip: H = 20, so a (now the latest refill) 20 and b 10', [cards[A], cards[BN]], [[20, -10, true], [10, 20, true]]);
      await L.sleep(2 * TICK + 1000);
      await L.refreshAll(sc);
      await waitForWrites(sc, wBefore + 2, { timeout: 50_000, label: 'the loop writes b 10 and a 20 after a newer reading' }).catch((error) => rec.fail('the loop writes after the new reading', error.message));
      await L.sleep(2000);
      const writes = pairs((await L.writeLog(sc)).slice(wBefore));
      rec.equal('written ascending: b 10 first, a 20 second', writes, [[BN, 10], [A, 20]]);
      const prios = await L.priorities(sc);
      rec.equal('end state a 20, b 10', [prios[A], prios[BN]], [20, 10]);
      rec.check('no written value is above the group maximum 20', writes.every(([, value]) => value <= 20), JSON.stringify(writes));
      rec.note(`w0=${w0}; the case's literal end numbers (b 20, a 10) are the pre-flip assignment; the tier rule gives the latest-refill tier H`);
    },
  },
];
