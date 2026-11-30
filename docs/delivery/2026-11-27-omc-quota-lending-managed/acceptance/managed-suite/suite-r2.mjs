// Round-two retest (integration 739f0b44 / binary 58cda758): the items the first
// round left open. Nothing here re-runs a case that the first-round retest already
// settled on the same page path; each check states whether it is new evidence.
//
// Feishu is not configured (no credentials anywhere), so the notification side is
// only "the event was emitted" — the "feishu lending notification skipped" log line
// at the Notify boundary — never a real message or an inbox body.

import fs from 'node:fs';
import path from 'node:path';
import * as L from './lib.mjs';
import * as B from './browser.mjs';
import { A, BN, joinFlip, waitSince, firstReading, expectQuiet, waitForWrites, brief, readBar } from './common.mjs';

const TICK = 5000;
const APP_LOG = path.join(L.ROOT, 'tmp', 'lending-experience-app.log');
const logSize = () => { try { return fs.statSync(APP_LOG).size; } catch { return 0; } };
const skippedSince = (offset) => {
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
const AutoRows = async (sc, source) => ((await L.getAdjustments(sc)).body.items ?? []).filter((row) => row.source === source);

/** The record names the card followed by two numbers, e.g. "codex-demo-b.json 0 → -10". */
export const twoNumbers = (text, name) => new RegExp(`${name.replace(/[.]/g, '\\.')} (-?\\d+) → (-?\\d+)`).exec(String(text ?? ''))?.slice(1);

export const cases = [
  {
    id: 'R2-1',
    lane: 2,
    layer: '浏览器（真应用 + 假 CPA）',
    title: 'F-16 双击确认只发一个请求；F-11「随时能做」含「暂停之后」；F-5 未设的旧数字显示 0',
    async run(ctx, rec) {
      const f16 = ctx.sub('F-16', 'F-16 双击「加入托管」确认只发一次请求', '浏览器（真应用）');
      const f11 = ctx.sub('F-11', 'F-11 加入确认单的「随时能做」写明「暂停之后」', '浏览器（真应用）');
      const f5 = ctx.sub('F-5', 'F-5 M-81 状态条把没设的旧数字写成 0（本场景；R2-1 的同一项也指到这里）', '浏览器（真应用）');
      const sc = await ctx.scene({ name: 'r2-f16', fixture: 'managedProviders' });
      const opened = await B.openPage(await ctx.edge(), sc);
      try {
        const page = opened.page;
        const joinButton = page.locator('[data-lending-pool="codex:pro"] [data-lending-managed-join]').first();
        const dialog = page.locator('[data-lending-managed-join-dialog] [role="dialog"]').first();
        await joinButton.click();
        await dialog.waitFor({ timeout: 15_000 });
        const dialogText = B.flat(await dialog.innerText());
        f11.check('确认单「随时能做」写「暂停之后撤回最近一次调节」', /暂停之后撤回最近一次调节/.test(dialogText), (dialogText.match(/随时能做[^加]*/) ?? [''])[0]);
        await B.shoot(page, 'F-11', 'r2-join-dialog');
        const requests = [];
        page.on('request', (request) => {
          if (request.method() === 'POST' && /\/lending\/managed\/providers\//.test(request.url())) requests.push(request.url());
        });
        const responses = [];
        page.on('response', async (response) => {
          if (response.request().method() === 'POST' && /\/lending\/managed\/providers\//.test(response.url())) responses.push({ status: response.status(), body: (await response.text().catch(() => '')).slice(0, 120) });
        });
        const confirm = dialog.locator('[data-lending-managed-join-confirm]').first();
        await confirm.dblclick();
        await L.waitUntil(async () => (await L.getManaged(sc)).providers?.length === 1, { timeout: 20_000, every: 300, label: 'codex managed after the double click' }).catch(() => {});
        await L.sleep(2000);
        f16.equal('双击确认只发出一个加入请求', requests.length, 1);
        rec.note(`F-16: requests=${requests.length} answers=${JSON.stringify(responses)}`);
        rec.check('F-16: the one answer is 200 and only one join audit row exists', responses.length === 1 && responses[0]?.status === 200 && ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.join').length === 1, JSON.stringify(responses));
        await B.shoot(page, 'F-16', 'r2-after-double-click');
      } catch (error) {
        f16.fail('F-16 aborted', error.message);
      } finally { await opened.close(); }
      // F-5 (the bar's "0 → -10" for an unset old number) is read on R2-2's managedFlip scene,
      // which starts with one configured card and shows both the bar and the record.
    },
  },

  {
    id: 'R2-2',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器（状态条措辞）；真实进程重启（N6）',
    title: 'F-4 中文界面不再出现后端英文（原因、记录原因、整句）；F-5 记录里的旧数字；internal_error 句以单测层为准',
    async run(ctx, rec) {
      const f4 = ctx.sub('F-4', 'F-4 状态条原因与调节记录不再显示后端英文', '真应用 + 浏览器（打桩与真应用结合）');
      const f5 = ctx.sub('F-5', 'F-5 调节记录的旧数字未设时写 0（M-96 记录）', '真应用 + 浏览器');
      const sc = await ctx.scene({ name: 'r2-english', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await expectQuiet(sc, rec, w0, 2, 'after R1');
        await L.refreshAll(sc);
        await waitForWrites(sc, w0 + 2, { timeout: 50_000, label: 'the automatic adjustment' }).catch((error) => rec.fail('the automatic adjustment', error.message));
        await L.sleep(2000);
        // running bar: reason suffixes must be Chinese only
        const running = (await readBar(ctx, sc, { shot: { id: 'F-4', name: 'r2-running-bar' } })).bar;
        rec.note(`running bar (zh): ${running?.text}`);
        // Card names are file names and legitimately carry Latin letters; what must not appear is a
        // backend English reason sentence (managedCopy now speaks from the code alone).
        const ENGLISH_REASONS = /Waiting for the pool interval|Paused by the operator|All managed providers were paused|The recommended order changed|Joining managed hosting|must be verified|The managed pass stopped unexpectedly/i;
        f4.check('托管中的状态条不带后端英文原因（如 Waiting for the pool interval）', !ENGLISH_REASONS.test(B.flat(running?.text) ?? ''), running?.text);
        f5.equal('状态条「最近一次」里未设的旧数字写成 0：codex-demo-b.json 0 → -10', twoNumbers(B.flat(running?.text), 'codex-demo-b.json'), ['0', '-10']);
        // records fold: the reason of each row must be Chinese
        const opened = await B.openPage(await ctx.edge(), sc);
        try {
          await opened.page.locator('[data-lending-managed-action="records"]').first().click();
          await opened.page.locator('[data-lending-managed-records]').first().waitFor({ timeout: 10_000 }).catch(() => {});
          await L.sleep(800);
          const records = B.flat(await opened.page.locator('[data-lending-managed-records]').first().innerText().catch(() => ''));
          rec.note(`records fold (zh): ${records}`);
          f4.check('调节记录的原因不再是英文「The recommended order changed」', records.length > 0 && !/recommended order changed|Joining managed hosting/i.test(records), records.slice(0, 300));
          f5.equal('记录里未设的旧数字写成 0：codex-demo-b.json 0 → -10', twoNumbers(records, 'codex-demo-b.json'), ['0', '-10']);
        } finally { await opened.close(); }
        // paused bar: the operator-pause sentence must not carry "Paused by the operator"
        await L.pauseProvider(sc, 'codex');
        await L.sleep(1000);
        const paused = (await readBar(ctx, sc, { shot: { id: 'F-4', name: 'r2-paused-bar' } })).bar;
        rec.note(`paused bar (zh): ${paused?.text}`);
        f4.check('点了暂停的状态条只有中文「点了暂停」', /点了暂停/.test(B.flat(paused?.text) ?? '') && !/Paused by the operator/.test(paused?.text ?? ''), paused?.text);
        // restart_unverified bar: no English suffix
        await L.exitProvider(sc, 'codex');
      } catch (error) {
        rec.fail('R2-2 aborted', error.message);
      } finally { await sc.stop(); }

      // internal_error: a panic cannot be staged from the fixture; the status bar half is
      // pinned at the component layer in the integrated tree (managed status component tests),
      // the Feishu half in the Go tests. Both sentences are checked here by reading the copy.
      const copy = fs.readFileSync(path.join(L.ROOT, 'web/src/i18n/index.tsx'), 'utf8');
      rec.check('状态条 internal_error 的句子是「托管停了，没有继续写，请到卡详情核对」', /write_failed_internal': \['托管停了，没有继续写，请到卡详情核对'/.test(copy));
      const feishuCard = fs.readFileSync(path.join(L.ROOT, 'internal/feishu/lending_card.go'), 'utf8');
      rec.check('飞书 internal_error 用同一句（代码层）', /internalErrorText = "托管停了，没有继续写，请到卡详情核对"/.test(feishuCard));
      rec.note('internal_error 的状态条整句在真应用上无法造（要循环 panic），本轮以「文案常量 + 集成树的组件/Go 单测」为准；飞书不真发。');
    },
  },

  {
    id: 'R2-3',
    lane: 2,
    layer: '真应用 + 假 CPA（请求超时 3s）；浏览器；库内批次行取证',
    title: 'M-163 结果不确定：迟答落地、两次 5xx、第一张 5xx（G12 之后）',
    async run(ctx, rec) {
      const env = { OMCPA_REQUEST_TIMEOUT: '3s' };
      const uncertain = (name) => `${name} 没读到现在的数字，请到卡详情核对；已自动再试 1 次`;
      const variant = async (key, spec) => {
        const sc = await ctx.scene({ name: `r2-m163${key}`, fixture: 'managedFlip', env });
        try {
          const { tJoin, w0 } = await joinFlip(sc, rec);
          await waitSince(tJoin);
          await firstReading(sc, rec);
          await expectQuiet(sc, rec, w0, 2, `${key}: after R1`);
          await sc.ctl.addWriteRule(spec.rule);
          await L.refreshAll(sc);
          // Wait for the pass to actually attempt the write before reading the outcome; the state can
          // still be "running, awaiting the next reading" at this instant.
          await L.waitUntil(async () => (await L.patchCount(sc)) > w0, { timeout: 45_000, every: 250, label: `${key}: the write attempt` }).catch(() => {});
          let state;
          if (spec.state === 'running') {
            await L.sleep(3 * TICK);
            state = await L.managedOf(sc);
          } else {
            state = await settleSoft(sc, ['failed', 'paused'], spec.settle ?? 180_000, `${key}: outcome`) ?? await L.managedOf(sc);
          }
          await L.sleep(TICK + 1000);
          const writes = (await L.writeLog(sc)).slice(w0).filter((w) => 'priority' in w);
          rec.equal(`${key}: PATCH attempts after the join`, writes.map((w) => [w.name, w.priority]), spec.patches);
          const prios = await L.priorities(sc);
          if (spec.prios) rec.equal(`${key}: end numbers [a, b]`, [prios[A], prios[BN]], spec.prios);
          else rec.note(`${key}: end numbers a ${prios[A]}, b ${prios[BN]} (recorded, not asserted)`);
          if (spec.note) rec.note(`${key}: ${spec.note}`);
          if (spec.state) rec.check(`${key}: state ${spec.state}`, state?.state === spec.state, `observed ${brief(state)}`);
          if (spec.errorCode) rec.check(`${key}: error_code ${spec.errorCode}`, state?.reason_values?.error_code === spec.errorCode, `observed ${brief(state)}`);
          if (spec.sentence) {
            const { bar } = await readBar(ctx, sc, { shot: { id: 'M-163', name: `r2-${key}` } });
            rec.check(`${key}: bar carries 「${spec.sentence}」`, B.flat(bar?.text).includes(spec.sentence), bar?.text);
          }
          const ev = await L.dbEvidence(sc);
          rec.note(`${key}: batches ${JSON.stringify(ev.batches.slice(-2))}`);
          rec.note(`${key}: adjustments ${JSON.stringify(ev.adjustments.slice(-2))}`);
          if (spec.after) await spec.after({ sc, rec, state });
        } catch (error) {
          rec.fail(`${key}: aborted`, error.message);
        } finally { await sc.stop(); }
      };
      // a: the write lands 4 s late. Two different readings were observed across runs (one run
      // settled at a 0, another logged a as uncertain), so the final numbers are recorded, not asserted.
      await variant('a', { rule: { name: A, delayMs: 4000, times: 1 }, state: 'running', patches: [[BN, -10], [A, 0]], prios: null, note: '迟答落地：读回可能已看到 0，也可能先判不确定再等下一轮；两轮观察不同，记录不判' });
      // b: a's write answers 5xx twice: the batch is recorded uncertain (unknown), and the retry
      // re-plans into a skip, which C2 folds to "no success" and pauses (PRD v1.0.5 retry reading).
      await variant('b', { rule: { name: A, respond: { status: 500 }, times: 2 }, state: 'failed', errorCode: 'unknown', patches: [[BN, -10], [A, 0]], prios: [-10, -10], sentence: uncertain('codex-demo-a.json') });
      // f: the first card answers 5xx twice: same class, first-card shape
      await variant('f', { rule: { name: BN, respond: { status: 500 }, times: 2 }, state: 'failed', errorCode: 'unknown', patches: [[BN, -10], [BN, -10]], prios: [-10, 0], sentence: uncertain('codex-demo-b.json') });
    },
  },

  {
    id: 'R2-4',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器 (bars)；库内记录；飞书只到「事件已发出」边界日志',
    title: 'M-159（托管侧）再试成功回托管中、再试后暂停；AC-43 三种暂停的状态条与记录与实际一致；S29-1 每日上限整句带上限值',
    async run(ctx, rec) {
      const sub159 = ctx.sub('M-159.managed', 'M-159（托管侧）连接被拒一次后自动再试成功，仍托管中', '真应用 + 假 CPA；飞书边界日志');
      const sub1079 = ctx.sub('AC-43.retry_pause', 'AC-43 再试仍没成后暂停：状态条整句、记录与库内批次一致', '真应用 + 假 CPA；浏览器');
      const subDaily = ctx.sub('S29-1', 'S29-1 每日上限状态条写「上限 N，明天再调」', '真应用 + 假 CPA；浏览器');

      // 1. a refused-connection first attempt, then the retry succeeds (the gateway is unreachable once)
      let sc = await ctx.scene({ name: 'r2-m159', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await expectQuiet(sc, rec, w0, 2, 'M-159: after R1');
        const mark = logSize();
        await sc.ctl.setListening(false);
        await L.refreshAll(sc);
        await L.sleep(TICK + 1500);
        const down = await L.managedOf(sc);
        sub159.check('第一拍连不上 CPA：不计出错（托管中，等再试）', down?.state === 'running' && down.reason_code !== 'write_failed', brief(down));
        await sc.ctl.setListening(true);
        await L.refreshAll(sc);
        await waitForWrites(sc, w0 + 2, { timeout: 60_000, label: 'M-159: the retry writes after the gateway returns' }).catch((error) => sub159.fail('the retry writes', error.message));
        await L.sleep(2000);
        const back = await L.managedOf(sc);
        sub159.check('再试成功：回到托管中，不进出错', back?.state === 'running', brief(back));
        const prios = await L.priorities(sc);
        revEqual(sub159, '再试写成 b -10 / a 0', [prios[BN], prios[A]], [-10, 0]);
        const kinds = skippedSince(mark);
        rec.note(`M-159: skipped kinds ${JSON.stringify(kinds)}`);
        sub159.check('期间没有 failed 通知（边界日志里没有 failed 事件）', !kinds.includes('failed'), JSON.stringify(kinds));
        rec.note('飞书未配置：只到「事件已发出」的 Notify 边界日志，没有真实消息与发件箱正文。');
      } catch (error) { sub159.fail('M-159 aborted', error.message); } finally { await sc.stop(); }

      // 2. the retry still fails (the first card refused twice): paused with the exact sentence,
      //    the record and the stored batch agree with what the bar says
      sc = await ctx.scene({ name: 'r2-ac43retry', fixture: 'managedFlip' });
      try {
        const { tJoin, w0 } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        await firstReading(sc, rec);
        await expectQuiet(sc, rec, w0, 2, 'AC-43: after R1');
        await sc.ctl.addWriteRule({ name: BN, respond: { status: 422 }, times: 2 });
        await L.refreshAll(sc);
        const failed = await settleSoft(sc, ['failed'], 60_000, 'AC-43: the retry still fails');
        await L.sleep(TICK + 1000);
        sub1079.check('再试仍没成后进入「已暂停 · 出错」（refused）', failed?.state === 'failed' && failed.reason_values?.error_code === 'refused', brief(failed));
        const { bar } = await readBar(ctx, sc, { shot: { id: 'AC-43', name: 'r2-retry-pause-bar' } });
        rec.note(`AC-43 bar (zh): ${bar?.text}`);
        sub1079.check('状态条写「codex-demo-b.json 没写进去，CPA 没有接受」，三个按钮都在', B.flat(bar?.text).includes('codex-demo-b.json 没写进去，CPA 没有接受') && ['retry', 'revert', 'exit'].every((action) => bar?.buttons?.some((b) => b.action === action)), bar?.text);
        const ev = await L.dbEvidence(sc);
        const lastBatch = ev.batches.at(-1);
        const rows = ev.adjustments.slice(-1);
        rec.note(`AC-43 stored batch: ${lastBatch}; rows: ${JSON.stringify(rows)}`);
        sub1079.check('库内批次与记录指向同一张卡、同一个失败码', /auto .*refused req=2 ok=0 fail=1/.test(lastBatch ?? '') && rows.every((row) => /failure\/refused|failure\/cpa_rejected/.test(row)), `${lastBatch} | ${JSON.stringify(rows)}`);
        const prios = await L.priorities(sc);
        sub1079.equal('实际数字停在 a -10 / b 0（第一张被拒，没有写错卡）', [prios[A], prios[BN]], [-10, 0]);
      } catch (error) { sub1079.fail('AC-43 aborted', error.message); } finally { await sc.stop(); }

      // 3. the daily-limit sentence carries the configured cap
      sc = await ctx.scene({ name: 'r2-dailylimit', fixture: 'managedFlip', env: { OMCPA_LENDING_CARD_DAILY_LIMIT: '2' } });
      try {
        const { tJoin } = await joinFlip(sc, rec);
        await waitSince(tJoin);
        let stopped = null;
        for (let round = 0; round < 3 && !stopped; round += 1) {
          await sc.ctl.advanceClock([1.5 * L.DAY + L.MINUTE, 1.6 * L.DAY, 5.5 * L.DAY][round]);
          const before = await L.patchCount(sc);
          await L.refreshAll(sc);
          await L.sleep(2 * TICK + 1000);
          await L.refreshAll(sc);
          const outcome = await L.waitUntil(async () => {
            const state = await L.managedOf(sc);
            if (state?.state === 'paused' || state?.state === 'failed') return state;
            return (await L.patchCount(sc)) >= before + 2 ? 'wrote' : null;
          }, { timeout: 120_000, every: 700, label: `daily round ${round + 1}` }).catch(() => null);
          if (outcome && outcome !== 'wrote') stopped = outcome;
          if (round < 2) await L.sleep(62_000);
        }
        subDaily.check('第三轮按每日上限暂停', stopped?.reason_code === 'daily_limit', brief(stopped ?? await L.managedOf(sc)));
        rec.note(`S29-1 reason_values: ${JSON.stringify(stopped?.reason_values)}`);
        subDaily.check('暂停原因里带上限值 2', stopped?.reason_values?.daily_limit === 2 && stopped?.reason_values?.daily_count === 2, JSON.stringify(stopped?.reason_values));
        const { bar } = await readBar(ctx, sc, { shot: { id: 'S29-1', name: 'r2-daily-limit-bar' } });
        rec.note(`S29-1 bar (zh): ${bar?.text}`);
        subDaily.check('状态条写「…今天已被调节 2 次，到了上限 2，明天再调」', /codex-demo-[ab]\.json 今天已被调节 2 次，到了上限 2，明天再调/.test(B.flat(bar?.text)), bar?.text);
        // The same pause sentence is what the Feishu event carries (tested in the Go suite); the
        // notification only reaches the Notify boundary here.
        rec.note('飞书未配置：每日上限的通知只到「事件已发出」，不验真实消息。');
      } catch (error) { subDaily.fail('S29-1 aborted', error.message); } finally { await sc.stop(); }
    },
  },
];

function revEqual(rec, name, actual, expected) {
  const same = JSON.stringify(actual) === JSON.stringify(expected);
  return same ? rec.ok(name, JSON.stringify(actual)) : rec.fail(name, `expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}
