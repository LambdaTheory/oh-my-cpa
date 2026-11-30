// Section 9, guard lines: write failures and their retry, uncertain results,
// write-busy, the pool interval, the daily cap, and a gateway restart that forgot
// a write. All on managedFlip; every case flips the pair with flow F.
//
// Every sub-scenario reports against what PRD v1.0.4 says should happen. A step
// that never reaches the expected state is recorded as a failed check (with what
// was observed and what the application stored), then the next sub-scenario runs.

import * as L from './lib.mjs';
import * as B from './browser.mjs';
import { A, BN, joinFlip, waitSince, firstReading, expectQuiet, waitForWrites, brief, readBar } from './common.mjs';

const TICK = 5000;
const pairs = (writes) => writes.map((w) => [w.name, w.priority]);
const txt = (bar) => bar?.text ?? '';
const writesAfter = async (scene, w0) => (await L.writeLog(scene)).slice(w0);

const settleSoft = async (sc, states, timeout, label) => {
  try {
    return await L.waitUntil(async () => {
      const state = await L.managedOf(sc);
      return states.includes(state?.state) ? state : null;
    }, { timeout, every: 500, label });
  } catch {
    return null;
  }
};

async function evidence(sc, rec, key) {
  try {
    const ev = await L.dbEvidence(sc);
    rec.note(`${key}: stored batches ${JSON.stringify(ev.batches)}`);
    rec.note(`${key}: stored adjustments ${JSON.stringify(ev.adjustments)}`);
    rec.note(`${key}: stored proposals ${JSON.stringify(ev.proposals)}; baseline ${JSON.stringify(ev.baseline)}`);
    return ev;
  } catch (error) {
    rec.note(`${key}: could not read the stored rows: ${error.message}`);
    return null;
  }
}

/** Flow F up to the second reading, with `inject` run between R1's tick and R2. */
async function toSecondReading(sc, rec, inject) {
  const { tJoin, w0 } = await joinFlip(sc, rec);
  await waitSince(tJoin);
  await firstReading(sc, rec);
  await expectQuiet(sc, rec, w0, 2, 'after R1');
  if (inject) await inject();
  const r2 = await L.refreshAll(sc);
  rec.check('R2 accepted', r2.status === 200, `${r2.status}`);
  return { w0, tJoin };
}

/**
 * One write-failure sub-scenario. `expect` is the PRD outcome: the PATCH attempts
 * after the join, the end state, the error code and the bar sentence.
 */
async function variant(ctx, rec, spec) {
  const { key, id = rec.id, env, rule, expect } = spec;
  const sc = await ctx.scene({ name: `${id.toLowerCase().replace('-', '')}${key}-flip`, fixture: 'managedFlip', env });
  try {
    const { w0 } = await toSecondReading(sc, rec, async () => { await sc.ctl.addWriteRule(rule); });
    let state;
    if (expect.state === 'running') {
      await L.sleep(3 * TICK);
      state = await L.managedOf(sc);
    } else {
      state = await settleSoft(sc, ['failed', 'paused'], 45_000, `${key}: error stop`);
      if (!state) state = await L.managedOf(sc);
      await L.sleep(TICK + 1000);
    }
    const writes = await writesAfter(sc, w0);
    rec.equal(`${key}: PATCH attempts after the join (PRD)`, pairs(writes), expect.patches);
    rec.check(`${key}: state ${expect.state} (PRD)`, state?.state === expect.state, `observed ${brief(state)}`);
    if (expect.state === 'failed') {
      rec.check(`${key}: reason write_failed with error_code ${expect.errorCode}`, state?.reason_code === 'write_failed' && state?.reason_values?.error_code === expect.errorCode, `observed ${brief(state)}`);
    }
    const prios = await L.priorities(sc);
    rec.equal(`${key}: end numbers [a, b] (PRD)`, [prios[A], prios[BN]], expect.prios);
    const ev = await evidence(sc, rec, key);
    const result = { sc, state, writes, ev };
    if (expect.sentence !== undefined) {
      const { bar } = await readBar(ctx, sc, { shot: { id, name: `bar-${key}` } });
      result.bar = bar;
      rec.note(`${key}: status bar (zh) = ${txt(bar)} | buttons ${JSON.stringify(bar?.buttons?.map((b) => b.text))}`);
      if (expect.sentence) rec.check(`${key}: bar carries 「${expect.sentence}」 (PRD)`, txt(bar).includes(expect.sentence), `observed: ${txt(bar)}`);
    }
    return result;
  } catch (error) {
    rec.fail(`${key}: sub-scenario aborted`, error.message);
    return { sc, aborted: true };
  } finally {
    await sc.stop();
  }
}

export const cases = [
  {
    id: 'M-101',
    lane: 1,
    layer: '真应用 + 假 CPA；浏览器读状态条；库内批次行取证',
    title: '写失败自动再试 1 次，仍失败就暂停 · 出错（a 两次拒、b 一次拒、c 读回不一致、d 不再试、e 再试两次；f g 是第一张就失败的两个对照）',
    async run(ctx, rec) {
      const m84a = ctx.sub('M-84.refused', 'M-84 状态条四（CPA 明确拒绝一句，来自 f）', '真应用 + 假 CPA；浏览器');
      const m84b = ctx.sub('M-84.readback', 'M-84 状态条四（读回仍是旧数字一句，来自 g）', '真应用 + 假 CPA；浏览器');
      const prdErr = { state: 'failed', errorCode: 'refused', prios: [-10, -10] };
      // a: PRD: b ok, a refused, a retried and refused again, then the error stop
      await variant(ctx, rec, { key: 'a', rule: { name: A, respond: { status: 422 }, times: 2 }, expect: { ...prdErr, patches: [[BN, -10], [A, 0], [A, 0]], sentence: 'codex-demo-a.json 没写进去，CPA 没有接受' } });
      // b: PRD: a refused once, the retry succeeds, back to running with a 0 and b -10
      await variant(ctx, rec, { key: 'b', rule: { name: A, respond: { status: 422 }, times: 1 }, expect: { state: 'running', patches: [[BN, -10], [A, 0], [A, 0]], prios: [0, -10] } });
      // c: PRD: the readback still shows the old number twice
      await variant(ctx, rec, { key: 'c', rule: { name: A, skipApply: true, times: 2 }, expect: { state: 'failed', errorCode: 'readback_mismatch', patches: [[BN, -10], [A, 0], [A, 0]], prios: [-10, -10], sentence: 'codex-demo-a.json 没写进去，读回来还是旧数字' } });
      // d: no automatic retry configured
      await variant(ctx, rec, { key: 'd', env: { OMCPA_LENDING_WRITE_RETRY: '0' }, rule: { name: A, respond: { status: 422 }, times: 1 }, expect: { ...prdErr, patches: [[BN, -10], [A, 0]], sentence: 'codex-demo-a.json 没写进去，CPA 没有接受' } });
      // e: two automatic retries configured
      await variant(ctx, rec, { key: 'e', env: { OMCPA_LENDING_WRITE_RETRY: '2' }, rule: { name: A, respond: { status: 422 }, times: 3 }, expect: { ...prdErr, patches: [[BN, -10], [A, 0], [A, 0], [A, 0]], sentence: 'codex-demo-a.json 没写进去，CPA 没有接受' } });
      // f: control shape: the FIRST card written (b) is the one refused twice
      const f = await variant(ctx, rec, { key: 'f', rule: { name: BN, respond: { status: 422 }, times: 2 }, expect: { state: 'failed', errorCode: 'refused', patches: [[BN, -10], [BN, -10]], prios: [-10, 0], sentence: 'codex-demo-b.json 没写进去，CPA 没有接受' } });
      m84a.check('bar sentence for a CPA refusal (f)', txt(f.bar).includes('codex-demo-b.json 没写进去，CPA 没有接受'), txt(f.bar));
      if (f.bar) {
        m84a.check('bar is 已暂停 · 出错 with 重试 and 退出托管, no 下次最早, no 已自动再试, no 请到卡详情核对', f.bar.state === 'failed' && f.bar.buttons.some((b) => b.action === 'retry') && f.bar.buttons.some((b) => b.action === 'exit') && !/下次最早|已自动再试|请到卡详情核对/.test(txt(f.bar)), txt(f.bar));
      }
      // g: control shape: first card, readback still old twice
      const g = await variant(ctx, rec, { key: 'g', rule: { name: BN, skipApply: true, times: 2 }, expect: { state: 'failed', errorCode: 'readback_mismatch', patches: [[BN, -10], [BN, -10]], prios: [-10, 0], sentence: 'codex-demo-b.json 没写进去，读回来还是旧数字' } });
      m84b.check('bar sentence for a readback that still reads the old number (g)', txt(g.bar).includes('codex-demo-b.json 没写进去，读回来还是旧数字'), txt(g.bar));
    },
  },

  {
    id: 'M-163',
    lane: 2,
    layer: '真应用 + 假 CPA（请求超时 3s）；浏览器；库内批次行取证',
    title: '托管循环遇到「结果不确定」：再试前先读现值（a 迟答已改、b 两次 5xx、c 不应答加旁路改数、d 读回旧数字对照；f 第一张 5xx 对照）',
    async run(ctx, rec) {
      const env = { OMCPA_REQUEST_TIMEOUT: '3s' };
      const uncertain = (name) => `${name} 没读到现在的数字，请到卡详情核对；已自动再试 1 次`;
      // a: the write lands 4 s late (after the 3 s client timeout)
      await variant(ctx, rec, { key: 'a', env, rule: { name: A, delayMs: 4000, times: 1 }, expect: { state: 'running', patches: [[BN, -10], [A, 0]], prios: [0, -10] } });
      // b: PRD: a's write answers 5xx twice, so the retry is uncertain too
      await variant(ctx, rec, { key: 'b', env, rule: { name: A, respond: { status: 500 }, times: 2 }, expect: { state: 'failed', errorCode: 'unknown', patches: [[BN, -10], [A, 0], [A, 0]], prios: [-10, -10], sentence: uncertain('codex-demo-a.json') } });
      // c: PRD: the write hangs; someone sets a to -5 meanwhile; the retry finds neither number and pauses as a hand edit
      {
        const sc = await ctx.scene({ name: 'm163c-flip', fixture: 'managedFlip', env });
        try {
          const { w0 } = await toSecondReading(sc, rec, async () => { await sc.ctl.addWriteRule({ name: A, hang: true, times: 1 }); });
          await L.waitUntil(async () => (await writesAfter(sc, w0)).some((w) => w.name === A), { timeout: 45_000, every: 150, label: 'c: the hanging PATCH for a to reach the gateway' });
          await sc.ctl.setPriority(A, -5);
          const state = await settleSoft(sc, ['paused', 'failed'], 40_000, 'c: stop after the hand edit') ?? await L.managedOf(sc);
          await L.sleep(TICK + 1000);
          rec.equal('c: PATCH attempts (PRD: a only once)', pairs(await writesAfter(sc, w0)), [[BN, -10], [A, 0]]);
          rec.check('c: paused as a hand edit, manual_priority_change (PRD)', state?.state === 'paused' && state.reason_code === 'manual_priority_change', `observed ${brief(state)}`);
          await evidence(sc, rec, 'c');
        } catch (error) {
          rec.fail('c: sub-scenario aborted', error.message);
        } finally {
          await sc.stop();
        }
      }
      // d: contrast: a's write answers 200 but the card does not change, twice
      await variant(ctx, rec, { key: 'd', env, rule: { name: A, skipApply: true, times: 2 }, expect: { state: 'failed', errorCode: 'readback_mismatch', patches: [[BN, -10], [A, 0], [A, 0]], prios: [-10, -10], sentence: 'codex-demo-a.json 没写进去，读回来还是旧数字' } });
      // f: control shape: the first card answers 5xx twice (PRD AC-33 files a 5xx under "uncertain")
      const f = await variant(ctx, rec, { key: 'f', env, rule: { name: BN, respond: { status: 500 }, times: 2 }, expect: { state: 'failed', errorCode: 'unknown', patches: [[BN, -10], [BN, -10]], prios: [-10, 0], sentence: uncertain('codex-demo-b.json') } });
      if (f.bar) rec.note(`f: observed sentence for a 5xx on the first card: ${txt(f.bar)}`);
    },
  },

  {
    id: 'M-99',
    lane: 0,
    layer: '真应用 + 假 CPA（间隔取最小值 1m）；1 小时边界见后端单测',
    title: '同一个池两次调节至少隔 1 小时',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm99-flip', fixture: 'managedFlip' });
      const { w0 } = await toSecondReading(sc, rec);
      await waitForWrites(sc, w0 + 2, { label: 'first auto adjustment' });
      await L.sleep(2000);
      const first = (await L.managedOf(sc))?.last_adjustment;
      rec.check('first auto adjustment recorded', first?.source === 'auto', JSON.stringify(first));
      const t1 = first?.occurred_at_ms ?? Date.now();
      const w1 = await L.patchCount(sc);
      // A real second flip: step the fake clock past b's own reset so b refills about 1.5 days after a.
      await sc.ctl.advanceClock(1.6 * L.DAY);
      await L.refreshAll(sc);
      await L.sleep(2 * TICK + 1000);
      await L.refreshAll(sc);
      const lending = await L.getLending(sc);
      const cards = Object.fromEntries(lending.pools[0].cards.map((c) => [c.name, [c.suggested_priority, c.priority, c.needs_change]]));
      rec.equal('the second flip is visible in the advice (b 0 from -10, a -10 from 0)', [cards[BN], cards[A]], [[0, -10, true], [-10, 0, true]]);
      const seen = new Set();
      let wroteAt = null;
      let lastReading = Date.now();
      const deadline = Date.now() + 150_000;
      while (Date.now() < deadline) {
        const count = await L.patchCount(sc);
        const state = await L.managedOf(sc);
        seen.add(`${state?.state}/${state?.reason_code}`);
        if (count > w1) { wroteAt = Date.now(); break; }
        // Once the interval is over the loop wants a reading newer than the proposal (production
        // gets one every 30 minutes), so take one every 10 s from then on.
        if (Date.now() - t1 >= 62_000 && Date.now() - lastReading >= 10_000) {
          await L.refreshAll(sc);
          lastReading = Date.now();
        }
        await L.sleep(1000);
      }
      rec.note(`states seen while waiting for the second adjustment: ${[...seen].join(' | ')}`);
      rec.check('the second adjustment happens', wroteAt != null, 'none within 150 s');
      await L.sleep(2000);
      const second = (await L.managedOf(sc))?.last_adjustment;
      const gap = (second?.occurred_at_ms ?? 0) - t1;
      rec.check('the two adjustments are at least 60 s apart (pool interval 1m)', gap >= 60_000, `gap=${Math.round(gap / 1000)}s`);
      rec.check('while waiting the state was running (never idle) and said pool_interval', ![...seen].some((s) => s.startsWith('idle')) && [...seen].some((s) => s === 'running/pool_interval'), [...seen].join(' | '));
      rec.note('the 1 h boundary (59 min 59 s no write, 60 min write) is a backend unit-test claim: TestPoolIntervalBlocksTheNextWrite');
    },
  },

  {
    id: 'M-100',
    lane: 0,
    layer: '真应用 + 假 CPA（请求超时用默认 15s）',
    title: '写入繁忙不算出错，稍后再试',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm100-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      await firstReading(sc, rec);
      await L.sleep(2 * TICK); // the loop records the flip before the gate is taken
      // The gate waits up to 5 s before it answers "busy" (providerWriteAcquireTimeout), so the hold must be
      // clearly longer than that plus one tick, and still shorter than the default 15 s request timeout.
      await sc.ctl.addWriteRule({ fields: ['note'], delayMs: 13_000 });
      // The console's own single-card save takes the process-wide write gate and holds it for 13 s.
      const noteSave = sc.api('PATCH', '/management/auth-files/fields', { name: BN, note: 'busy-test' });
      await L.waitUntil(async () => (await sc.ctl.requests()).some((r) => r.method === 'PATCH' && /note/.test(r.body ?? '')), { timeout: 15_000, every: 100, label: 'the note save to reach the gateway and hold the gate' });
      await L.refreshAll(sc);
      const seen = new Set();
      const during = [];
      const heldUntil = Date.now() + 12_000;
      while (Date.now() < heldUntil) {
        const state = await L.managedOf(sc);
        seen.add(`${state?.state}/${state?.reason_code}`);
        during.push((await L.writeLog(sc)).slice(w0).filter((w) => 'priority' in w).length);
        await L.sleep(500);
      }
      rec.note(`states while the gate was held: ${[...seen].join(' | ')}`);
      rec.check('while the gate is held no priority PATCH reaches the gateway (only the note write)', during.every((n) => n === 0), JSON.stringify(during));
      const noteResult = await noteSave;
      rec.check('the console save itself completed', noteResult.status === 200, `${noteResult.status}`);
      await waitForWrites(sc, w0 + 3, { timeout: 60_000, label: 'the loop writes after the gate is free' }).catch((error) => rec.fail('the loop writes after release', error.message));
      await L.sleep(3000);
      const writes = (await writesAfter(sc, w0)).filter((w) => 'priority' in w);
      rec.equal('after release the loop wrote b -10 then a 0', pairs(writes), [[BN, -10], [A, 0]]);
      const state = await L.managedOf(sc);
      rec.check('never paused or failed; ends running', state?.state === 'running', brief(state));
      rec.check('while busy it was running (reason write_busy or awaiting), never idle, paused or failed', ![...seen].some((s) => /^(idle|failed|paused)/.test(s)), [...seen].join(' | '));
      rec.check('reason write_busy was shown at some point while the gate was held', [...seen].some((s) => s === 'running/write_busy'), [...seen].join(' | '));
      const failedAudit = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.failed');
      rec.equal('no failed event (busy is not an error)', failedAudit.length, 0);
      await evidence(sc, rec, 'busy');
    },
  },

  {
    id: 'M-102',
    lane: 0,
    layer: '真应用 + 假 CPA（每卡每日上限取 2）；午夜清零与持久化见后端单测',
    title: '每张卡每天最多被自动调 3 次',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm102-flip', fixture: 'managedFlip', env: { OMCPA_LENDING_CARD_DAILY_LIMIT: '2' } });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      // Three real flips by stepping the fake clock: a refills, then b, then a again.
      const steps = [1.5 * L.DAY + L.MINUTE, 1.6 * L.DAY, 5.5 * L.DAY];
      const wrote = [];
      let stopped = null;
      for (let round = 0; round < 3 && !stopped; round += 1) {
        await sc.ctl.advanceClock(steps[round]);
        const before = await L.patchCount(sc);
        await L.refreshAll(sc);
        await L.sleep(2 * TICK + 1000);
        await L.refreshAll(sc);
        const outcome = await L.waitUntil(async () => {
          const count = await L.patchCount(sc);
          const state = await L.managedOf(sc);
          if (state?.state === 'paused' || state?.state === 'failed') return { stopped: state };
          if (count >= before + 2) return { wrote: count - before };
          return null;
        }, { timeout: 120_000, every: 700, label: `round ${round + 1} outcome` }).catch(() => null);
        if (!outcome) { rec.fail(`round ${round + 1}: neither a write nor a stop within 120 s`, brief(await L.managedOf(sc))); break; }
        if (outcome.stopped) { stopped = outcome.stopped; break; }
        wrote.push(outcome.wrote);
        rec.ok(`round ${round + 1}: automatic adjustment wrote ${outcome.wrote} PATCHes`);
        if (round < 2) await L.sleep(62_000); // let the 1m pool interval pass before the next flip
      }
      rec.equal('two full adjustments happened (a and b counted 2 times each)', wrote, [2, 2]);
      rec.check('the third round paused instead of writing (cap 2)', stopped?.state === 'paused' && stopped.reason_code === 'daily_limit' && stopped.daily_limit_reached === true, brief(stopped));
      rec.check('reason carries the card and the count 2', stopped?.reason_values?.daily_count === 2 && /codex-demo-[ab]\.json/.test(stopped?.reason_values?.card_name ?? ''), JSON.stringify(stopped?.reason_values));
      rec.equal('no third round PATCH reached the gateway', (await L.patchCount(sc)) - w0, 4);
      const shown = await readBar(ctx, sc, { shot: { id: 'M-102', name: 'bar-daily-limit' } });
      rec.note(`bar (zh): ${shown.bar?.text}`);
      rec.check('bar sentence 「{卡名} 今天已被调节 2 次，到了上限，明天再调」', /codex-demo-[ab]\.json 今天已被调节 2 次，到了上限，明天再调/.test(txt(shown.bar)), txt(shown.bar));
      const sub83 = ctx.sub('M-83.daily_limit', 'M-83 已暂停原因：每日上限（M-102 的状态条）', '真应用 + 假 CPA；浏览器');
      sub83.check('bar 已暂停 with the daily-limit sentence and 继续托管 / 退出托管', shown.bar?.state === 'paused' && /今天已被调节 2 次，到了上限，明天再调/.test(txt(shown.bar)) && shown.bar.buttons.some((b) => b.action === 'resume') && shown.bar.buttons.some((b) => b.action === 'exit'), txt(shown.bar));
      const resumed = await L.resumeProvider(sc, 'codex');
      rec.check('resume answers 200', resumed.status === 200, `${resumed.status}`);
      // 继续托管 starts again from the current numbers and needs a newer reading to confirm, so keep reading.
      let again = null;
      for (let i = 0; i < 12 && !again; i += 1) {
        await L.refreshAll(sc);
        again = await settleSoft(sc, ['paused'], 8000, 'second daily-limit pause after resume');
      }
      rec.check('after 继续托管 the same advice pauses again for the same reason (count not cleared)', again?.reason_code === 'daily_limit', brief(again ?? await L.managedOf(sc)));
      rec.equal('and still no PATCH beyond the two adjustments', (await L.patchCount(sc)) - w0, 4);
    },
  },

  {
    id: 'M-104',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器读状态条',
    title: 'CPA 重启回到旧值，同样判被动过',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm104-flip', fixture: 'managedFlip' });
      await sc.ctl.addWriteRule({ name: A, volatile: true });
      const { tJoin, w0, joined } = await joinFlip(sc, rec);
      const applyCard = joined.body?.applies?.[0]?.cards?.[0];
      rec.check('configure-first result for a is applied (shown 已生效), not "saved"', applyCard?.status === 'applied', JSON.stringify(applyCard));
      await sc.ctl.restart();
      const prios = await L.priorities(sc);
      rec.equal('the gateway restart forgot the write: a reads 0 again', prios[A], 0);
      await waitSince(tJoin);
      await firstReading(sc, rec);
      await L.sleep(2 * TICK);
      await L.refreshAll(sc);
      const state = await settleSoft(sc, ['paused', 'failed'], 45_000, 'paused after the gateway restart');
      rec.check('paused as manual_priority_change', state?.state === 'paused' && state.reason_code === 'manual_priority_change', brief(state ?? await L.managedOf(sc)));
      rec.check('a now 0, last set -10', state?.reason_values?.current_priority === 0 && state?.reason_values?.last_set_priority === -10 && /codex-demo-a/.test(state?.reason_values?.card_name ?? ''), JSON.stringify(state?.reason_values));
      await expectQuiet(sc, rec, w0, 4, 'after the pause');
      const shown = await readBar(ctx, sc, { shot: { id: 'M-104', name: 'bar-after-gateway-restart' } });
      rec.note(`bar (zh): ${shown.bar?.text}`);
      rec.check('bar names a now 0, last set -10 and both possible causes', /codex-demo-a\.json 现在是 0，不是 OMC 上次设的 -10（有人改过，或 CPA 重启后回到了旧值）/.test(txt(shown.bar)), txt(shown.bar));
      const resumed = await L.resumeProvider(sc, 'codex');
      rec.check('继续托管 answers 200 and the provider runs again', resumed.status === 200 && (await L.managedOf(sc))?.state === 'running', `${resumed.status} ${brief(await L.managedOf(sc))}`);
      await L.sleep(2 * TICK + 1000);
      rec.check('no passive-change pause right after resume (baseline re-based to the current numbers)', (await L.managedOf(sc))?.state === 'running', brief(await L.managedOf(sc)));
    },
  },
];
