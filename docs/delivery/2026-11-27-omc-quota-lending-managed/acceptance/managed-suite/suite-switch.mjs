// Section 3 of cases.md, the five cases that touch an already managed provider:
// master switch off (M-20), off then on (M-22), pause all (M-27), and the two
// "only running and standing-by providers change" cases (M-28, M-164).

import * as L from './lib.mjs';
import * as B from './browser.mjs';
import { A, BN, joinFlip, waitSince, firstReading, expectQuiet, brief, readBar } from './common.mjs';

const TICK = 5000;
const CX_A = 'codex-demo-a.json';
const CX_B = 'codex-demo-b.json';
const CC_A = 'commandcode-demo-a.json';
const CC_B = 'commandcode-demo-b.json';
const text = (bar) => bar?.text ?? '';

const settle = (sc, provider, states, timeout = 90_000, label = 'target state') => L.waitUntil(async () => {
  const state = await L.managedOf(sc, provider);
  return states.includes(state?.state) ? state : null;
}, { timeout, every: 500, label });

const stateMap = async (sc) => Object.fromEntries(((await L.getManaged(sc)).providers ?? []).map((p) => [p.provider, p]));
const triple = (map) => Object.fromEntries(Object.entries(map).map(([provider, p]) => [provider, `${p.state}/${p.reason_code || '-'}`]));

/**
 * The three-provider situation of M-28 and M-164 on managedProviders, with the case's own
 * arrangement (claude 的写注入 422 ×2、commandcode 照常调节): codex paused by a hand edit,
 * claude stopped by a refused second write (its second-written card claude-demo-b is refused
 * twice; the first card claude-demo-a lands, so the failure batch has something to revert),
 * commandcode still adjusting. C1 made claude's pool advise, so claude joins with cards now.
 */
async function threeStates(sc, rec) {
  const codex = await L.joinProvider(sc, 'codex');
  const commandcode = await L.joinProvider(sc, 'commandcode');
  const claude = await L.joinProvider(sc, 'claude');
  rec.check('three joins answered 200 (claude now has advice after C1)', [codex, commandcode, claude].every((r) => r.status === 200), [codex, commandcode, claude].map((r) => r.status).join());
  rec.check('claude configure-first wrote claude-demo-b -10', (await L.priorities(sc))['claude-demo-b.json'] === -10, JSON.stringify(await L.priorities(sc)));
  const tJoin = Date.now();
  const w0 = await L.patchCount(sc);
  await waitSince(tJoin, 66_000);
  await sc.ctl.advanceClock(4 * L.DAY + L.MINUTE);
  await L.refreshAll(sc);
  await L.sleep(2 * TICK + 1000);
  // codex: a hand edit before the loop writes; claude: the card written second is refused twice
  // (C2 is fixed, so a second-card refusal now pauses the provider instead of being swallowed).
  await sc.ctl.setPriority(CX_A, 3);
  await sc.ctl.addWriteRule({ name: 'claude-demo-b.json', respond: { status: 422 }, times: 2 });
  await L.refreshAll(sc);
  const codexState = await settle(sc, 'codex', ['paused', 'failed'], 60_000, 'codex to pause after the hand edit');
  const claudeState = await settle(sc, 'claude', ['failed', 'paused'], 90_000, 'claude to stop after the refused write');
  rec.check('codex: paused by the hand edit', codexState.state === 'paused' && codexState.reason_code === 'manual_priority_change', brief(codexState));
  rec.check('claude: failed (refused) after one retry, with the first card written', claudeState.state === 'failed' && claudeState.reason_values?.error_code === 'refused', brief(claudeState));
  const ccState = await L.managedOf(sc, 'commandcode');
  rec.check('commandcode: still adjusting (running)', ccState?.state === 'running', brief(ccState));
  return { w0 };
}

export const cases = [
  {
    id: 'M-20',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器读状态条',
    title: '开关关着：托管循环不写，已托管的供应商进入已暂停',
    async run(ctx, rec) {
      const sub83 = ctx.sub('M-83.switch_off', 'M-83 已暂停原因：总开关已关（M-20 的状态条）', '真应用 + 假 CPA；浏览器');
      const sc = await ctx.scene({ name: 'm20-flip', fixture: 'managedFlip' });
      const { tJoin, w0 } = await joinFlip(sc, rec);
      await waitSince(tJoin);
      await firstReading(sc, rec);
      const off = await L.setEnabled(sc, false);
      rec.equal('settings now report enabled false (source web)', [off.enabled, off.enabled_source], [false, 'web']);
      const immediately = await L.managedOf(sc);
      rec.check('read straight after the switch: paused / master_switch_off', immediately?.state === 'paused' && immediately.reason_code === 'master_switch_off', brief(immediately));
      await L.refreshAll(sc);
      await expectQuiet(sc, rec, w0, 5, 'switch off, advice confirmed by two readings');
      const prios = await L.priorities(sc);
      rec.equal('numbers unchanged: a -10, b 0', [prios[A], prios[BN]], [-10, 0]);
      const joinRefused = await L.joinProvider(sc, 'codex');
      rec.check('a join while the switch is off is refused (409 lending_disabled)', joinRefused.status === 409, `${joinRefused.status} ${joinRefused.text.slice(0, 120)}`);
      const shown = await readBar(ctx, sc, { shot: { id: 'M-20', name: 'bar-switch-off' } });
      rec.note(`bar (zh): ${text(shown.bar)} | ${JSON.stringify(shown.bar?.buttons)}`);
      sub83.check('bar 已暂停 · 总开关已关', shown.bar?.state === 'paused' && /总开关已关/.test(text(shown.bar)), text(shown.bar));
      sub83.check('继续托管 is shown but cannot be pressed; 退出托管 can', shown.bar?.buttons.some((b) => b.action === 'resume' && b.disabled) && shown.bar?.buttons.some((b) => b.action === 'exit' && !b.disabled), JSON.stringify(shown.bar?.buttons));
    },
  },

  {
    id: 'M-22',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器',
    title: '关过再打开：托管不自动恢复，逐个继续',
    async run(ctx, rec) {
      const sub83 = ctx.sub('M-83.switch_was_off', 'M-83 已暂停原因：总开关关闭过（M-22 的状态条）', '真应用 + 假 CPA；浏览器');
      const sc = await ctx.scene({ name: 'm22-providers', fixture: 'managedProviders' });
      const codex = await L.joinProvider(sc, 'codex');
      const claude = await L.joinProvider(sc, 'claude', []);
      rec.check('codex and claude joined', codex.status === 200 && claude.status === 200, `${codex.status} ${claude.status}`);
      const w0 = await L.patchCount(sc);
      await L.setEnabled(sc, false);
      let map = await stateMap(sc);
      rec.equal('switch off: both paused with master_switch_off', [triple(map).codex, triple(map).claude], ['paused/master_switch_off', 'paused/master_switch_off']);
      let shown = await readBar(ctx, sc, { provider: 'codex' });
      sub83.check('while off the bar says 总开关已关', /总开关已关/.test(text(shown.bar)) && !/关闭过/.test(text(shown.bar)), text(shown.bar));
      await L.setEnabled(sc, true);
      map = await stateMap(sc);
      rec.equal('switch on again: both still paused, same reason code (no auto resume)', [triple(map).codex, triple(map).claude], ['paused/master_switch_off', 'paused/master_switch_off']);
      await expectQuiet(sc, rec, w0, 4, 'switch on again');
      shown = await readBar(ctx, sc, { provider: 'codex', shot: { id: 'M-22', name: 'bar-switch-was-off' } });
      rec.note(`codex bar after re-enabling (zh): ${text(shown.bar)} | ${JSON.stringify(shown.bar?.buttons)}`);
      sub83.check('after re-enabling the bar says 总开关关闭过', /总开关关闭过/.test(text(shown.bar)), text(shown.bar));
      rec.check('继续托管 is pressable again', shown.bar?.buttons.some((b) => b.action === 'resume' && !b.disabled), JSON.stringify(shown.bar?.buttons));
      const resumed = await L.resumeProvider(sc, 'codex');
      rec.check('resuming codex answers 200', resumed.status === 200, `${resumed.status}`);
      map = await stateMap(sc);
      rec.check('codex running again, claude still paused', map.codex?.state === 'running' && map.claude?.state === 'paused', JSON.stringify(triple(map)));
      const audit = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.resume');
      rec.check('one lending.managed.resume audit row for codex', audit.length === 1 && audit[0].target_id === 'codex', JSON.stringify(audit.map((e) => [e.target_id, e.details])));
      const edge = await ctx.edge();
      const opened = await B.openPage(edge, sc);
      try {
        const joinButtons = await opened.page.locator('[data-lending-managed-join]').count();
        const poolIds = await opened.page.locator('[data-lending-managed-join]').evaluateAll((nodes) => nodes.map((n) => n.closest('[data-lending-pool]')?.getAttribute('data-lending-pool')));
        rec.check('the unmanaged commandcode pool shows its join button again', poolIds.includes('commandcode:individual-goat'), JSON.stringify(poolIds));
        await B.shoot(opened.page, 'M-22', 'page-after-reenable');
      } finally {
        await opened.close();
      }
    },
  },

  {
    id: 'M-27',
    lane: 2,
    layer: '真应用 + 假 CPA；浏览器',
    title: '全部暂停：有托管才有，一点全部停',
    async run(ctx, rec) {
      const sub83 = ctx.sub('M-83.pause_all', 'M-83 已暂停原因：点了全部暂停（M-27 的状态条）', '真应用 + 假 CPA；浏览器');
      const sc = await ctx.scene({ name: 'm27-providers', fixture: 'managedProviders' });
      const edge = await ctx.edge();
      let opened = await B.openPage(edge, sc);
      try {
        rec.equal('before any provider is managed the header has no 全部暂停', await opened.page.locator('[data-lending-managed-pause-all]').count(), 0);
      } finally { await opened.close(); }
      const codex = await L.joinProvider(sc, 'codex');
      const claude = await L.joinProvider(sc, 'claude');
      rec.check('codex and claude joined (commandcode left alone; claude has advice after C1)', codex.status === 200 && claude.status === 200, `${codex.status} ${claude.status}`);
      const w0 = await L.patchCount(sc);
      opened = await B.openPage(edge, sc);
      try {
        rec.equal('with managed providers the header shows 全部暂停', await opened.page.locator('[data-lending-managed-pause-all]').count(), 1);
        await B.shoot(opened.page, 'M-27', 'header-with-pause-all');
        await opened.page.locator('[data-lending-managed-pause-all]').first().click();
        const states = await L.waitUntil(async () => {
          const map = await stateMap(sc);
          return map.codex?.state === 'paused' && map.claude?.state === 'paused' ? map : null;
        }, { timeout: 5000, every: 150, label: 'both providers paused right after the click' });
        rec.equal('one click: codex and claude paused at once with operator_pause_all', [triple(states).codex, triple(states).claude], ['paused/operator_pause_all', 'paused/operator_pause_all']);
        rec.check('commandcode (never managed) is not in the list', !states.commandcode, JSON.stringify(Object.keys(states)));
        await opened.page.reload({ waitUntil: 'domcontentloaded' });
        await opened.page.locator('[data-lending-managed-bar]').first().waitFor({ timeout: 20_000 });
        const bar = await B.statusBar(opened.page, 'codex');
        sub83.check('codex bar says 已暂停 · 点了全部暂停 with 继续托管 / 退出托管', bar?.state === 'paused' && /点了全部暂停/.test(text(bar)) && bar.buttons.some((b) => b.action === 'resume') && bar.buttons.some((b) => b.action === 'exit'), text(bar));
        await B.shoot(opened.page, 'M-27', 'bars-after-pause-all');
      } finally { await opened.close(); }
      await expectQuiet(sc, rec, w0, 3, 'after 全部暂停');
      const prios = await L.priorities(sc);
      rec.check('numbers as before the click (join wrote cx-b and claude-demo-b -10, the rest 0)', prios[CX_A] === 0 && prios[CX_B] === -10 && prios['claude-demo-a.json'] === 0 && prios['claude-demo-b.json'] === -10, JSON.stringify(prios));
      const audit = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.pause_all');
      rec.check('one pause_all audit row per paused provider, source manual', audit.length === 2 && audit.every((e) => e.details?.source === 'manual' && e.details?.reason_code === 'operator_pause_all'), JSON.stringify(audit.map((e) => [e.target_id, e.details])));
      const adj = (await L.getAdjustments(sc)).body.items ?? [];
      rec.check('the adjustment list holds no pause rows (writes only: the two join writes)', adj.length === 2 && adj.every((i) => i.action === 'write'), JSON.stringify(adj.map((i) => [i.action, i.name])));
    },
  },

  {
    id: 'M-28',
    lane: 1,
    layer: '真应用 + 假 CPA；浏览器（出错供应商用 claude；待命一支用 windowMismatch 单独造）',
    title: '全部暂停只改托管中与待命的，已暂停与出错的保持原样',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm28-providers', fixture: 'managedProviders' });
      const { w0 } = await threeStates(sc, rec);
      const before = await stateMap(sc);
      const wBefore = await L.patchCount(sc);
      const auditBefore = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.pause_all').length;
      const paused = await L.pauseAll(sc);
      rec.check('全部暂停 answers 200', paused.status === 200, `${paused.status}`);
      const after = await stateMap(sc);
      rec.equal('codex still paused for the hand edit, same reason values', [triple(after).codex, JSON.stringify(after.codex?.reason_values)], [triple(before).codex, JSON.stringify(before.codex?.reason_values)]);
      rec.equal('claude still failed (refused), reason unchanged', [triple(after).claude, JSON.stringify(after.claude?.reason_values)], [triple(before).claude, JSON.stringify(before.claude?.reason_values)]);
      rec.equal('commandcode, running, is now paused with operator_pause_all', triple(after).commandcode, 'paused/operator_pause_all');
      rec.equal('no PATCH was sent', (await L.patchCount(sc)) - wBefore, 0);
      const audit = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.pause_all');
      rec.equal('only commandcode got a new pause_all audit row (no duplicate for codex or claude)', [audit.length - auditBefore, audit[0]?.target_id], [1, 'commandcode']);
      const shown = await readBar(ctx, sc, { provider: 'claude', shot: { id: 'M-28', name: 'bar-claude-still-failed' } });
      rec.note(`claude bar (zh): ${text(shown.bar)} | ${JSON.stringify(shown.bar?.buttons.map((b) => b.text))}`);
      rec.check('the error bar keeps 重试 / 撤回上次调节 / 退出托管 and its sentence', shown.bar?.state === 'failed' && ['retry', 'revert', 'exit'].every((a) => shown.bar.buttons.some((b) => b.action === a)) && /claude-demo-[ab]\.json 没写进去，CPA 没有接受/.test(text(shown.bar)), text(shown.bar));
      rec.note(`w0=${w0}`);
    },
  },

  {
    id: 'M-28.standby',
    lane: 1,
    layer: '真应用 + 假 CPA（windowMismatch 待命场景，case 的子场景 B）',
    title: 'M-28 子场景 B：待命的供应商也被全部暂停',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm28b-standby', fixture: 'windowMismatch' });
      const joined = await L.joinProvider(sc, 'codex', []);
      rec.check('B: join (no advice) answers 200', joined.status === 200, `${joined.status}`);
      const idle = await L.waitUntil(async () => {
        const state = await L.managedOf(sc, 'codex');
        return state?.state === 'idle' ? state : null;
      }, { timeout: 40_000, every: 500, label: 'codex to stand by' }).catch(() => null);
      rec.check('B: codex stands by (idle) before the click', idle?.state === 'idle', brief(idle ?? await L.managedOf(sc)));
      const w0 = await L.patchCount(sc);
      const auditBefore = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.pause_all').length;
      const paused = await L.pauseAll(sc);
      rec.check('B: 全部暂停 answers 200', paused.status === 200, `${paused.status}`);
      const after = await L.managedOf(sc, 'codex');
      rec.check('B: the standing-by provider is paused with operator_pause_all', after?.state === 'paused' && after.reason_code === 'operator_pause_all', brief(after));
      rec.equal('B: no PATCH was sent', (await L.patchCount(sc)) - w0, 0);
      const audit = ((await L.getAudit(sc)).body.events ?? []).filter((e) => e.action === 'lending.managed.pause_all');
      rec.check('B: one new pause_all audit row with source, reason and provider', audit.length - auditBefore === 1 && audit[0]?.target_id === 'codex' && audit[0]?.details?.source === 'manual' && audit[0]?.details?.reason_code === 'operator_pause_all', JSON.stringify(audit.map((e) => [e.target_id, e.details])));
      const shown = await readBar(ctx, sc, { shot: { id: 'M-28', name: 'standby-paused-bar' } });
      rec.check('B: the bar (now rendered on a no-advice pool, F-2) says 已暂停 · 点了全部暂停', shown.bar?.state === 'paused' && /点了全部暂停/.test(text(shown.bar)), text(shown.bar));
    },
  },

  {
    id: 'M-164',
    lane: 1,
    layer: '真应用 + 假 CPA；浏览器（出错供应商用 claude；飞书发件箱未验，见第 8 节）',
    title: '总开关关闭只改托管中与待命的，已暂停与出错的保持原样',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm164-providers', fixture: 'managedProviders' });
      await threeStates(sc, rec);
      const before = await stateMap(sc);
      const wBefore = await L.patchCount(sc);
      await L.setEnabled(sc, false);
      const off = await stateMap(sc);
      rec.equal('switch off: codex and claude keep state and reason', [triple(off).codex, triple(off).claude], [triple(before).codex, triple(before).claude]);
      rec.equal('switch off: commandcode is paused with master_switch_off', triple(off).commandcode, 'paused/master_switch_off');
      rec.equal('no PATCH was sent while off', (await L.patchCount(sc)) - wBefore, 0);
      const shown = await readBar(ctx, sc, { provider: 'claude', shot: { id: 'M-164', name: 'bar-claude-failed-switch-off' } });
      // PM (issue 12): with the switch off the write-side buttons are disabled and 撤回上次调节 is
      // hidden, as PRD AC-45 says (no revert bar while off); the bar must keep its failed sentence.
      rec.check('the error bar is not covered: still 已暂停 · 出错 with 重试 / 退出托管 and its sentence', shown.bar?.state === 'failed' && ['retry', 'exit'].every((a) => shown.bar.buttons.some((b) => b.action === a)) && /claude-demo-[ab]\.json 没写进去，CPA 没有接受/.test(text(shown.bar)), text(shown.bar));
      rec.note(`claude bar while off: buttons ${JSON.stringify(shown.bar?.buttons?.map((b) => [b.action, b.disabled]))}`);
      const switchOn = await L.setEnabled(sc, true);
      const on = await stateMap(sc);
      rec.equal('switch on: codex and claude unchanged, commandcode still master_switch_off, nothing resumed', [triple(on).codex, triple(on).claude, triple(on).commandcode], [triple(before).codex, triple(before).claude, 'paused/master_switch_off']);
      rec.note(`switch on response: ${JSON.stringify(switchOn)}`);
      rec.equal('still no PATCH after switching on', (await L.patchCount(sc)) - wBefore, 0);
    },
  },

  {
    id: 'M-83.switch_off_claude',
    lane: 0,
    layer: '真应用 + 假 CPA；浏览器（与 M-164 出错态用不同场景）',
    title: '待命的 Claude 被总开关暂停，开关重开后仍暂停',
    async run(ctx, rec) {
      const sc = await ctx.scene({ name: 'm83-claude-standby', fixture: 'managedProviders' });
      const provider = 'claude';
      const joined = await L.joinProvider(sc, provider);
      rec.equal('Claude joins with advice', joined.status, 200);
      const w0 = await L.patchCount(sc);
      const poolOf = async () => (await L.getLending(sc)).pools.find((pool) => pool.provider === provider);
      const card = (await poolOf()).cards.find((c) => c.name === 'claude-demo-b.json');
      // Place the fake CPA clock one weekly period behind the real app, then force a
      // refill just in its past. The next fake CPA reading returns a weekly window
      // already expired at the app's real time. One expired card is enough in this pool.
      await sc.ctl.setClock(Date.now() - 7 * L.DAY - L.MINUTE);
      await sc.ctl.refill(card.name);
      const refreshed = await L.refreshOne(sc, card.auth_index);
      rec.equal('Claude refresh with an expired weekly reading answers 200', refreshed.status, 200);
      const idle = await settle(sc, provider, ['idle'], 30_000, 'Claude to stand by with a stale reading');
      rec.check('Claude is idle and the pool has no advice', idle.reason_code === 'reading_stale' && (await poolOf()).state === 'no_advice', brief(idle));
      const standby = (await readBar(ctx, sc, { provider, shot: { id: 'M-83', name: 'retest-69bd063a-claude-standby' } })).bar;
      rec.check('Claude standby bar on a no-advice pool offers pause and exit', standby?.state === 'idle' && ['pause', 'exit'].every((action) => standby.buttons.some((button) => button.action === action && !button.disabled)), text(standby));

      await L.setEnabled(sc, false);
      const off = await L.managedOf(sc, provider);
      rec.equal('switch off: Claude pauses immediately for master_switch_off', brief(off), 'paused/master_switch_off');
      const offBar = (await readBar(ctx, sc, { provider, shot: { id: 'M-83', name: 'retest-69bd063a-claude-switch-off' } })).bar;
      rec.check('switch off: 总开关已关, with resume disabled and exit available', offBar?.state === 'paused' && /总开关已关/.test(text(offBar)) && offBar.buttons.some((b) => b.action === 'resume' && b.disabled) && offBar.buttons.some((b) => b.action === 'exit' && !b.disabled), text(offBar));

      await L.setEnabled(sc, true);
      const on = await L.managedOf(sc, provider);
      rec.equal('switch on: Claude remains paused for master_switch_off', brief(on), 'paused/master_switch_off');
      const onBar = (await readBar(ctx, sc, { provider, shot: { id: 'M-83', name: 'retest-69bd063a-claude-switch-on' } })).bar;
      rec.check('switch on: 总开关关闭过, with resume and exit available', onBar?.state === 'paused' && /总开关关闭过/.test(text(onBar)) && ['resume', 'exit'].every((action) => onBar.buttons.some((b) => b.action === action && !b.disabled)), text(onBar));
      rec.equal('neither switch operation writes any card', await L.patchCount(sc), w0);
    },
  },
];
