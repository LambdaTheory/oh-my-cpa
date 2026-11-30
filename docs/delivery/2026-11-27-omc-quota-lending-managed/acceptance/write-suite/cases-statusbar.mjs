// The status bar records list and its link into the audit page: M-60.
import { withEnv } from './env.mjs';
import { openBrowser } from './browser.mjs';
import { flowF } from './cases-record.mjs';

const LOOP_ENV = { OMCPA_LENDING_LOOP_INTERVAL: '5s', OMCPA_LENDING_POOL_INTERVAL: '1m' };

export const cases = [
  {
    id: 'M-60',
    title: '状态条里的「记录」与「在操作审计里看全部」',
    async run(t) {
      await withEnv({ fixture: 'managedFlip', name: 'm60', enableSwitch: true, env: LOOP_ENV }, async (env) => {
        await flowF(env, t);
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await browser.goLending();
          const action = (name) => page.locator(`[data-lending-managed-action="${name}"]`);
          await action('pause').click();
          await action('resume').waitFor({ timeout: 20_000 });
          await action('resume').click();
          await action('pause').waitFor({ timeout: 20_000 });
          const audit = (await env.api('GET', `${env.paths.audit}?limit=100`)).json?.events ?? [];
          t.check('暂停与继续各在审计留记录', ['pause', 'resume'].every((suffix) => audit.some((event) => event.action === `lending.managed.${suffix}` && event.result === 'success')), JSON.stringify(audit.map((event) => [event.action, event.result])));
          const rows = (await env.api('GET', `${env.paths.adjustments}?limit=50&provider=codex`)).json?.items ?? [];
          t.eq('最近两张自动写、较早一张手动写', rows.map((row) => row.source), ['auto', 'auto', 'manual']);
          t.eq('最近的时间在上', rows.every((row, i) => i === 0 || rows[i - 1].occurred_at_ms >= row.occurred_at_ms), true);
          const list = page.locator('[data-lending-managed-records]');
          await action('records').click();
          await list.waitFor({ timeout: 20_000 });
          const items = list.locator('[data-lending-managed-record]');
          const texts = await items.allInnerTexts();
          t.eq('列表仅逐张显示写入，顺序与最新优先的接口一致；不混入暂停或继续', (await items.evaluateAll((nodes) => nodes.map((node) => node.getAttribute('data-lending-managed-record')))), rows.map((row) => String(row.id)));
          t.save('rows.json', rows.map((row, index) => ({ source: row.source, name: row.name, time: row.occurred_at_ms, old: row.old_priority, next: row.new_priority, reason: row.reason, text: texts[index] })));
          for (const [index, row] of rows.entries()) {
            const text = texts[index] ?? '';
            t.check(`第 ${index + 1} 条显示时间、来源、卡名与成功`, /\d+[:/]\d+/.test(text) && text.includes(row.source === 'auto' ? '自动' : '手动') && text.includes(row.display_name || row.name) && text.includes('已生效'), text);
            t.has(`第 ${index + 1} 条旧 → 新用数字，没设显示 0`, text, `${row.old_priority ?? 0} → ${row.new_priority ?? 0}`, 'F-5');
            t.check(`第 ${index + 1} 条有中文原因`, Boolean(row.reason) && /[㐀-鿿]/.test(row.reason) && text.includes(row.reason), text, 'F-4');
            t.lacks(`第 ${index + 1} 条没有操作人`, text, '操作人');
          }
          await browser.shot('M-60-expanded');
          await page.setViewportSize({ width: 390, height: 844 });
          await browser.shot('M-60-narrow');
          await page.setViewportSize({ width: 1440, height: 1000 });
          const link = list.getByRole('link', { name: '在操作审计里看全部', exact: true });
          await Promise.all([page.waitForURL('**/audit'), link.click()]);
          const target = page.getByTestId('audit-entry').filter({ hasText: 'codex-demo-b.json' }).first();
          await target.click();
          const details = page.getByTestId('audit-detail');
          await details.waitFor({ timeout: 20_000 });
          const auditText = await details.innerText();
          t.check('操作审计打开该卡的 lending.priority_write，能查看新旧值', /lending\.priority_write/.test(auditText) && /old_priority/.test(auditText) && /new_priority/.test(auditText) && /-10/.test(auditText), auditText);
          await browser.shot('M-60-audit-page');
          await browser.goLending();
          await action('records').waitFor({ timeout: 20_000 });
          if ((await action('records').getAttribute('aria-expanded')) === 'false') await action('records').click();
          await list.waitFor({ timeout: 20_000 });
          await action('records').click();
          await list.waitFor({ state: 'hidden', timeout: 20_000 });
          t.eq('再点「记录」收起', await action('records').getAttribute('aria-expanded'), 'false');
        } finally {
          await browser.close();
        }
      });
    },
  },
];
