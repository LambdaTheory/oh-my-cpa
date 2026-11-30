// Section 9 of cases.md: the managed loop and its guard lines, driven on the real
// application against the fake CPA. Flow F (cases 9.1) is the common spine:
// join (configure-first a 0 -> -10), pass the pool interval, advance the fake
// clock past a's refill, take reading R1 (advice flips, only recorded), then R2
// (still flipped: the loop writes b -10, then a 0).

import * as L from './lib.mjs';
import * as B from './browser.mjs';
import { A, BN, joinFlip, waitSince, firstReading, expectQuiet, waitForWrites, brief, readBar } from './common.mjs';

const money = (state) => JSON.stringify(state?.reason_values ?? {});
const cardMoves = (adjustment) => (adjustment?.cards ?? []).map((card) => `${card.name} ${card.old_priority}->${card.new_priority}`);

async function suggestions(scene) {
  const lending = await L.getLending(scene);
  const out = {};
  for (const pool of lending.pools) for (const card of pool.cards) {
    out[card.name] = { suggested: card.suggested_priority, now: card.priority, needs: card.needs_change, role: card.role };
  }
  return out;
}

export const cases = [
  {
    id: 'M-96',
    lane: 1,
    layer: '真应用 + 假 CPA；浏览器读状态条',
    title: '建议变了，下一次读数仍成立才写（同场景顺带 M-92、M-106 ①）',
    async run(ctx, rec) {
      const m92 = ctx.sub('M-92', '建议没变就不写', '真应用 + 假 CPA');
      const m106 = ctx.sub('M-106', '自动写出的数字不超出这一组现在的最大数字，每档差 10（本场景只覆盖 ① 自动写两次）', '真应用 + 假 CPA');
      const sc = await ctx.scene({ name: 'm96-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      const adjAtJoin = (await L.getAdjustments(sc)).body.items?.length ?? 0;

      // M-92 first half: advice does not change, three new readings.
      for (let i = 0; i < 3; i += 1) {
        const reading = await L.refreshAll(sc);
        if (reading.status !== 200) m92.fail('reading accepted', `${reading.status} ${reading.text}`);
        await L.sleep(10_000);
      }
      m92.equal('three readings with unchanged advice add no PATCH', (await L.patchCount(sc)) - w0, 0);
      const quietState = await L.managedOf(sc);
      m92.check('state stays running', quietState?.state === 'running', brief(quietState));
      m92.equal('last adjustment still the join batch', quietState?.last_adjustment?.source, 'manual');

      await waitSince(tJoin);
      await firstReading(sc, rec);
      const afterR1 = await suggestions(sc);
      rec.equal('R1: advice flipped (a suggested 0, b suggested -10; both need a change)', [afterR1[A], afterR1[BN]].map((c) => [c.suggested, c.now, c.needs]), [[0, -10, true], [-10, 0, true]]);
      await expectQuiet(sc, rec, w0, 4, 'after R1 (flip seen once)');
      const waiting = await L.managedOf(sc);
      rec.check('state running while waiting for the next reading', waiting?.state === 'running', brief(waiting));
      rec.check('reason code awaiting_next_reading', waiting?.reason_code === 'awaiting_next_reading', brief(waiting));

      const bodiesBefore = afterR1;
      const r2 = await L.refreshAll(sc);
      rec.check('R2 accepted', r2.status === 200, `${r2.status}`);
      await waitForWrites(sc, w0 + 2, { label: 'two loop writes after R2' });
      await L.sleep(2000);
      const requests = await sc.ctl.requests();
      const writes = L.writeBodies(requests).slice(w0);
      rec.equal('exactly two loop PATCHes, b (-10) first and a (0) second', writes.map((w) => [w.name, w.priority]), [[BN, -10], [A, 0]]);
      rec.check('every body carries only name and priority', writes.every((w) => Object.keys(w).sort().join() === 'name,priority'), JSON.stringify(writes));
      const prios = await L.priorities(sc);
      rec.equal('end state a 0, b -10', [prios[A], prios[BN]], [0, -10]);
      m106.equal('① written numbers equal the advice read before the write (b -10, a 0; max stays 0, tiers 10 apart)', writes.map((w) => w.priority), [bodiesBefore[BN].suggested, bodiesBefore[A].suggested]);

      const adj = (await L.getAdjustments(sc)).body.items ?? [];
      const fresh = adj.filter((item) => item.source === 'auto');
      rec.equal('two auto adjustment rows (action write, result success)', fresh.map((item) => [item.name, item.action, item.result, item.old_priority, item.new_priority]).sort((x, y) => String(x[0]).localeCompare(String(y[0]))), [[A, 'write', 'success', -10, 0], [BN, 'write', 'success', null, -10]]);
      rec.note(`adjustment rows after the flip (${adj.length - adjAtJoin} new): ${JSON.stringify(fresh.map((i) => ({ name: i.name, reason: i.reason, old: i.old_priority, new: i.new_priority, batch: i.batch_id })))}`);
      rec.check('both auto rows share one batch', new Set(fresh.map((i) => i.batch_id)).size === 1, `${[...new Set(fresh.map((i) => i.batch_id))].length} batch(es)`);

      const done = await L.managedOf(sc);
      rec.check('state running after the adjustment', done?.state === 'running', brief(done));
      rec.check('last adjustment is the auto batch with both cards', done?.last_adjustment?.source === 'auto' && done.last_adjustment.cards?.length === 2, JSON.stringify(cardMoves(done?.last_adjustment)));
      const lower = (done?.last_adjustment?.occurred_at_ms ?? 0) + 60_000;
      rec.check('next_earliest is not earlier than last adjustment + the pool interval (1m in this run)', (done?.next_earliest_ms ?? 0) >= lower, `next_earliest-last=${((done?.next_earliest_ms ?? 0) - (done?.last_adjustment?.occurred_at_ms ?? 0)) / 60000} min`);
      const finalLending = await suggestions(sc);
      rec.check('lending page data: a now 0, b now -10, no card needs a change', finalLending[A].now === 0 && finalLending[BN].now === -10 && !finalLending[A].needs && !finalLending[BN].needs, JSON.stringify(finalLending));

      // M-92 second half: advice unchanged after the write, three more readings.
      const w1 = await L.patchCount(sc);
      for (let i = 0; i < 3; i += 1) { await L.refreshAll(sc); await L.sleep(10_000); }
      m92.equal('after the full flow, three more readings add no PATCH', (await L.patchCount(sc)) - w1, 0);
      const adjAfter = (await L.getAdjustments(sc)).body.items?.length ?? 0;
      m92.equal('and no new adjustment rows', adjAfter, adj.length);
      const stillLast = await L.managedOf(sc);
      m92.equal('last adjustment keeps the real batch', stillLast?.last_adjustment?.batch_id, done?.last_adjustment?.batch_id);

      // The page: status bar and its record fold.
      const edge = await ctx.edge();
      const opened = await B.openPage(edge, sc, { lang: 'zh' });
      try {
        await opened.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
        const bar = await B.statusBar(opened.page, 'codex');
        rec.note(`status bar (zh): ${bar?.text} | buttons: ${JSON.stringify(bar?.buttons)}`);
        rec.check('bar state running with 记录 / 暂停 / 退出托管', bar?.state === 'running' && ['records', 'pause', 'exit'].every((a) => bar.buttons.some((b) => b.action === a)), JSON.stringify(bar?.buttons));
        rec.check('bar names the last adjustment and 下次最早', /最近一次：/.test(bar?.text ?? '') && /下次最早 .* 之后/.test(bar?.text ?? ''), bar?.text);
        rec.check('bar has no "OMC 不再动任何卡" style repeat', !/不再动任何|什么都不动/.test(bar?.text ?? ''), bar?.text);
        await opened.page.locator('[data-lending-managed-action="records"]').first().click();
        await opened.page.locator('[data-lending-managed-records]').first().waitFor({ timeout: 15_000 }).catch(() => {});
        const records = await B.textOf(opened.page, '[data-lending-managed-records]');
        rec.note(`records fold (zh): ${records}`);
        await B.shoot(opened.page, 'M-96', 'status-bar-and-records');
      } finally {
        await opened.close();
      }
    },
  },

  {
    id: 'M-98',
    lane: 2,
    layer: '真应用 + 假 CPA',
    title: '翻回去不写',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm98-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      await firstReading(sc, rec);
      const flipped = await suggestions(sc);
      rec.equal('R1 shows the flip (b -10, a 0)', [flipped[A].suggested, flipped[BN].suggested], [0, -10]);
      // `POST /clock/reset` does not undo a refill on this fake CPA (the refill is kept as
      // state, as the case itself anticipates), so the flip is reverted by refilling b too:
      // b then resets later than a again, which is the original order.
      await sc.ctl.refill(BN);
      const r2 = await L.refreshAll(sc);
      rec.check('R2 accepted', r2.status === 200, `${r2.status}`);
      const back = await suggestions(sc);
      rec.equal('R2 shows the original order again (a -10, b 0)', [back[A].suggested, back[BN].suggested], [-10, 0]);
      await expectQuiet(sc, rec, w0, 4, 'after R2 (flip reverted)');
      const prios = await L.priorities(sc);
      rec.equal('end state a -10, b 0 as at the join', [prios[A], prios[BN]], [-10, 0]);
      const state = await L.managedOf(sc);
      rec.check('state stays running', state?.state === 'running', brief(state));
      const adj = (await L.getAdjustments(sc)).body.items ?? [];
      rec.equal('no auto adjustment rows', adj.filter((i) => i.source === 'auto').length, 0);
    },
  },

  {
    id: 'M-103',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器读状态条',
    title: '被动过就暂停：整个供应商停，不抢',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm103-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      await firstReading(sc, rec);
      await sc.ctl.setPriority(BN, 3);
      const r2 = await L.refreshAll(sc);
      rec.check('R2 accepted', r2.status === 200, `${r2.status}`);
      const paused = await L.waitUntil(async () => {
        const state = await L.managedOf(sc);
        return state?.state === 'paused' || state?.state === 'failed' ? state : null;
      }, { timeout: 45_000, every: 500, label: 'the provider to pause after the hand edit' });
      rec.check('state paused', paused.state === 'paused', brief(paused));
      rec.check('reason code manual_priority_change', paused.reason_code === 'manual_priority_change', brief(paused));
      rec.check('reason values carry the card, now 3, last set 0', paused.reason_values?.current_priority === 3 && paused.reason_values?.last_set_priority === 0 && /codex-demo-b/.test(paused.reason_values?.card_name ?? ''), money(paused));
      await expectQuiet(sc, rec, w0, 6, 'after the pause');
      const prios = await L.priorities(sc);
      rec.equal('a was not written either; end state a -10, b 3', [prios[A], prios[BN]], [-10, 3]);
      const adj = (await L.getAdjustments(sc)).body.items ?? [];
      rec.equal('no auto adjustment rows (only writes are listed)', adj.filter((i) => i.source === 'auto').length, 0);
      const audit = ((await L.getAudit(sc)).body.events ?? []).filter((e) => /^lending\.managed\.(pause|failed)/.test(e.action));
      rec.note(`audit rows: ${JSON.stringify(audit.map((e) => ({ action: e.action, target: e.target_id, result: e.result, details: e.details })))}`);
      rec.check('one audit row for the pause with source auto and the reason', audit.length === 1 && audit[0].details?.source === 'auto' && audit[0].details?.reason_code === 'manual_priority_change', JSON.stringify(audit.map((e) => e.details)));
      // further readings do not write or notify again
      await L.refreshAll(sc); await L.refreshAll(sc); await L.sleep(8000);
      rec.equal('more readings after the pause add no PATCH', (await L.patchCount(sc)) - w0, 0);
      const auditAgain = ((await L.getAudit(sc)).body.events ?? []).filter((e) => /^lending\.managed\.pause/.test(e.action));
      rec.equal('and no second pause audit row', auditAgain.length, 1);

      const { bar } = await readBar(ctx, sc, { shot: { id: 'M-103', name: 'status-bar-paused-manual' } });
      rec.note(`status bar (zh): ${bar?.text} | buttons: ${JSON.stringify(bar?.buttons)}`);
      rec.check('bar is 已暂停 with the page-name sentence and both causes', bar?.state === 'paused' && /现在是 3，不是 OMC 上次设的 0（有人改过，或 CPA 重启后回到了旧值）/.test(bar.text), bar?.text);
      rec.check('buttons 继续托管 and 退出托管 (no 暂停)', bar && bar.buttons.some((b) => b.action === 'resume') && bar.buttons.some((b) => b.action === 'exit') && !bar.buttons.some((b) => b.action === 'pause'), JSON.stringify(bar?.buttons));
      rec.check('no 下次最早 while paused', !/下次最早/.test(bar?.text ?? ''), bar?.text);
    },
  },
];
