// Section 10 of cases.md, the real-application half. Feishu is deliberately not
// configured (no app id, secret or recipient; the PM decided against any send
// address override or Feishu stub, and a configured bot would also open Feishu's
// long connection). So nothing is enqueued, but the application's Notify boundary
// is observable: for every event it would enqueue it logs one line
// "feishu lending notification skipped" carrying the event kind, and the
// notification-level filter acts before that line. The content of the messages,
// quiet hours, merging, de-duplication and send failures are Go unit claims.
//
// The log file is shared by every scene, so this suite must run alone.

import fs from 'node:fs';
import path from 'node:path';
import * as L from './lib.mjs';
import { A, BN, joinFlip, waitSince, firstReading, expectQuiet, waitForWrites, brief } from './common.mjs';

const TICK = 5000;
const APP_LOG = path.join(L.ROOT, 'tmp', 'lending-experience-app.log');
const logSize = () => { try { return fs.statSync(APP_LOG).size; } catch { return 0; } };
const kindsSince = (offset) => {
  const tail = fs.readFileSync(APP_LOG).subarray(offset).toString('utf8');
  const kinds = [];
  for (const line of tail.split('\n')) {
    if (!line.includes('feishu lending notification skipped')) continue;
    try { kinds.push(JSON.parse(line).kind); } catch { /* partial line */ }
  }
  return kinds;
};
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

export const cases = [
  {
    id: 'FS-1',
    lane: 0,
    layer: '真应用 Notify 边界日志（飞书未配置，没有入队、没有发送）；消息内容与合并、免打扰、去重、发送失败是后端单测',
    title: '飞书通知在应用里的入队边界：每次调节一条、暂停与出错也各一条、级别两档、未托管不发、开关关掉每个供应商一条',
    async run(ctx, rec) {
      const m110 = ctx.sub('M-110.real', 'M-110 每次调节合成一条（真应用边界）', '真应用 Notify 边界日志');
      const m111 = ctx.sub('M-111.real', 'M-111 暂停与出错也发（真应用边界）', '真应用 Notify 边界日志');
      const m112 = ctx.sub('M-112.real', 'M-112 不该发的不发（真应用边界）', '真应用 Notify 边界日志');
      const m114 = ctx.sub('M-114.real', 'M-114 通知级别两档（真应用边界）', '真应用 Notify 边界日志');
      const m115 = ctx.sub('M-115.real', 'M-115 飞书关着时托管照常（真应用）', '真应用');
      const m118 = ctx.sub('M-118.real', 'M-118 开关关掉每个已托管的供应商一条（真应用边界）', '真应用 Notify 边界日志');
      const m119 = ctx.sub('M-119.real', 'M-119 未配置飞书时托管照常（真应用）', '真应用');

      // A. one managedFlip run: join, adjust, change the level, adjust again, pause
      let sc = await ctx.scene({ name: 'fs-a-flip', fixture: 'managedFlip', env: { OMCPA_FEISHU_ENABLED: 'false' } });
      try {
        const settings = (await L.getSettings(sc)).body;
        rec.equal('A: notification level starts at all', settings.notification_level, 'all');
        let mark = logSize();
        const { tJoin, w0 } = await joinFlip(sc, rec);
        m112.equal('joining (including the configure-first batch) enqueues nothing', kindsSince(mark), []);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await L.sleep(2 * TICK);
        await L.refreshAll(sc);
        await waitForWrites(sc, w0 + 2, { label: 'A: one automatic adjustment' });
        await L.sleep(3000);
        m110.equal('one automatic batch of two cards enqueues exactly one adjusted event (not one per card)', kindsSince(mark), ['adjusted']);
        m115.check('feishu forced off (OMCPA_FEISHU_ENABLED=false): the loop still wrote both cards and the provider runs', (await L.patchCount(sc)) - w0 === 2 && (await L.managedOf(sc))?.state === 'running', brief(await L.managedOf(sc)));
        m119.check('with Feishu unconfigured the managed run shows no error of any kind', !(await L.getAudit(sc)).body.events.some((e) => /failed/.test(e.action)), 'audit has no failed row');

        // level pause_failure: the next adjustment is filtered before anything is enqueued
        const put = await L.api(sc, 'PUT', '/management/quota/lending/settings', { notification_level: 'pause_failure' });
        m114.check('switching to 「只在暂停或出错时发」 answers 200 and sticks', put.status === 200 && (await L.getSettings(sc)).body.notification_level === 'pause_failure', `${put.status}`);
        mark = logSize();
        await waitSince(Date.now(), 63_000);
        const w1 = await L.patchCount(sc);
        await sc.ctl.advanceClock(1.6 * L.DAY);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        await L.waitUntil(async () => (await L.patchCount(sc)) >= w1 + 2, { timeout: 90_000, every: 1000, label: 'A: second automatic adjustment' }).catch((error) => m114.fail('the second adjustment happened', error.message));
        await L.sleep(3000);
        m114.equal('at level pause_failure the second adjustment enqueues nothing (filtered at once, immediately after the switch)', kindsSince(mark), []);
        rec.check('the adjustment itself still happened and is in the page record (the level only filters Feishu)', ((await L.getAdjustments(sc)).body.items ?? []).filter((i) => i.source === 'auto').length >= 4, 'fewer than four auto rows');
        const paused = await L.pauseProvider(sc, 'codex');
        m114.check('pause answers 200', paused.status === 200, `${paused.status}`);
        await L.sleep(1500);
        m111.equal('pausing still enqueues one paused event at level pause_failure', kindsSince(mark), ['paused']);
        // further ticks while paused do not repeat it
        await L.sleep(4 * TICK);
        m111.equal('four more ticks in the same paused state add no event', kindsSince(mark), ['paused']);
        // leaving enqueues nothing
        mark = logSize();
        await L.exitProvider(sc, 'codex');
        await L.sleep(2 * TICK);
        m112.equal('leaving managed mode enqueues nothing, and nothing after it', kindsSince(mark), []);
      } catch (error) {
        rec.fail('A aborted', error.message);
      } finally { await sc.stop(); }

      // B. an error stop enqueues one failed event (the first card refused twice)
      sc = await ctx.scene({ name: 'fs-b-flip', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await L.sleep(2 * TICK);
        await sc.ctl.addWriteRule({ name: BN, respond: { status: 422 }, times: 2 });
        const mark = logSize();
        await L.refreshAll(sc);
        const failed = await settleSoft(sc, ['failed'], 60_000, 'B: error stop');
        m111.check('B: the provider stopped with an error', failed?.state === 'failed', `observed ${brief(failed ?? await L.managedOf(sc))}`);
        await L.sleep(3 * TICK);
        m111.equal('B: the error stop enqueues exactly one failed event (nothing was written, so no adjusted)', kindsSince(mark), ['failed']);
        rec.note(`w0=${w0}`);
      } catch (error) {
        rec.fail('B aborted', error.message);
      } finally { await sc.stop(); }

      // D. M-112 steps 1 and 3: a manual 按推荐配置 on an unmanaged pool and its revert enqueue nothing;
      //    after joining and leaving, a new flip with two newer readings enqueues nothing either
      sc = await ctx.scene({ name: 'fs-d-flip', fixture: 'managedFlip' });
      try {
        const lending = await L.getLending(sc);
        const cards = L.joinCardsOf(lending, 'codex');
        let mark = logSize();
        const applied = await L.api(sc, 'POST', '/management/quota/lending/apply', { pool_id: lending.pools[0].id, cards: cards.map(({ pool_id: _poolId, ...card }) => card) });
        m112.check('D: a manual 按推荐配置 on the unmanaged pool answers 200', applied.status === 200, `${applied.status} ${String(applied.text).slice(0, 120)}`);
        const batchId = applied.body?.revert?.batch_id ?? applied.body?.batch_id;
        const reverted = batchId ? await L.api(sc, 'POST', `/management/quota/lending/batches/${batchId}/revert`, {}) : null;
        m112.check('D: its revert answers 200', reverted?.status === 200, `batch=${batchId} ${reverted?.status} ${String(reverted?.text ?? '').slice(0, 120)}`);
        await L.sleep(2 * TICK);
        m112.equal('D: neither the manual apply nor its revert enqueues anything (the pool is not managed)', kindsSince(mark), []);
        const { tJoin } = await joinFlip(sc, rec);
        await L.exitProvider(sc, 'codex');
        await L.sleep(2 * TICK);
        mark = logSize();
        const wLeft = await L.patchCount(sc);
        await waitSince(tJoin);
        await sc.ctl.advanceClock(1.5 * L.DAY + L.MINUTE);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        await L.sleep(3 * TICK);
        m112.equal('D: after leaving, a new flip with two newer readings enqueues nothing', kindsSince(mark), []);
        m112.equal('D: and nothing was written after leaving', (await L.patchCount(sc)) - wLeft, 0);
      } catch (error) {
        rec.fail('D aborted', error.message);
      } finally { await sc.stop(); }

      // C. master switch off: one paused event per managed provider; on again: none
      sc = await ctx.scene({ name: 'fs-c-providers', fixture: 'managedProviders' });
      try {
        await L.joinProvider(sc, 'codex');
        await L.joinProvider(sc, 'claude', []);
        await L.sleep(2 * TICK);
        let mark = logSize();
        await L.setEnabled(sc, false);
        await L.sleep(2000);
        m118.equal('C: switching off enqueues one paused event per managed provider (two)', kindsSince(mark), ['paused', 'paused']);
        mark = logSize();
        await L.setEnabled(sc, true);
        await L.sleep(2 * TICK);
        m118.equal('C: switching on again enqueues nothing (state did not change)', kindsSince(mark), []);
        await L.resumeProvider(sc, 'codex');
        mark = logSize();
        const pa = await L.pauseAll(sc);
        await L.sleep(1500);
        m111.equal('C: 全部暂停 enqueues one paused event for the one provider that was running, none for the already-paused one', kindsSince(mark), ['paused']);
        rec.note(`pause-all answered ${pa.status}`);
      } catch (error) {
        rec.fail('C aborted', error.message);
      } finally { await sc.stop(); }
    },
  },
];
