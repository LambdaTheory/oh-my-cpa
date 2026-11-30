// Browser-only response probes and the real app's batch deadline. All traffic stays local.
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { withEnv, waitFor } from './env.mjs';
import { patches, poolBody, writeSequence } from './lib.mjs';
import { confirmAndCapture, dialogButton, dialogState, openApply, openBrowser } from './browser.mjs';

const POOL = 'codex:pro';

export const cases = [
  {
    id: 'M-39-b',
    title: 'F-REV-UNREADABLE b：不写的卡折叠行（浏览器探针层）',
    async run(t) {
      await withEnv({ fixture: 'hero', name: 'm39-unreadable', enableSwitch: true }, async (env) => {
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          await page.route(`${env.appBase}${env.paths.quota}`, async (route) => {
            const response = await route.fetch();
            const json = await response.json();
            const pool = json.lending.pools.find((entry) => entry.id === POOL);
            for (const card of pool.cards) {
              if (card.name === 'codex-demo-a.json') Object.assign(card, { priority: null, priority_known: false, needs_change: null, suggested_priority: null });
              if (card.name === 'codex-demo-b.json') Object.assign(card, { priority: 3, priority_known: true, needs_change: true, suggested_priority: -7 });
            }
            await route.fulfill({ response, json });
          });
          const since = env.mark();
          await browser.goLending();
          const sheet = await openApply(page, POOL);
          t.has('只写一张', sheet.text, '写 1 张卡');
          t.check('B 的清单数字 3 → −7', /codex-demo-b\.json\s+3 → -7/.test(sheet.text), sheet.text);
          t.has('折叠行只计一张', sheet.text, '不写的卡 1 张');
          const toggle = page.locator('[data-lending-skipped-toggle]');
          t.eq('默认收起', await toggle.getAttribute('aria-expanded'), 'false');
          await toggle.click();
          const item = page.locator('[data-lending-skipped-card]');
          t.eq('展开后仅列 A', await item.count(), 1);
          t.has('显示 A 卡名', await item.innerText(), 'codex-demo-a.json');
          t.has('A 的原因为「现在的数字读不到」', await item.innerText(), '现在的数字读不到');
          await browser.shot('M-39-unreadable');
          await dialogButton(page, '取消').click();
          t.eq('探针只改读响应，未确认也无假 CPA 写', patches(since()).length, 0);
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'M-71-ui',
    title: '过期确认单与在确认时到期（浏览器探针层）',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm71-preview', enableSwitch: true }, async (env) => {
        const applied = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        t.eq('前提：有三张的真实批次', applied.json?.counts?.applied, 3);
        const since = env.mark();
        const browser = await openBrowser(env);
        try {
          const { page } = browser;
          let expiredAtPreview = true;
          await page.route(`${env.appBase}${env.paths.revert(applied.json.batch_id)}`, async (route) => {
            if (route.request().method() === 'POST') {
              await route.fulfill({ status: 409, json: { code: 'revert_expired', error: 'the revert window has expired' } });
            } else if (expiredAtPreview) {
              const response = await route.fetch();
              const json = await response.json();
              json.expired = true;
              json.restorable_count = 0;
              json.expires_at_ms = Date.now() - 1;
              for (const card of json.cards) card.status = 'skipped_expired';
              await route.fulfill({ response, json });
            } else {
              await route.continue();
            }
          });
          await browser.goLending();
          const reopen = () => page.locator('[data-lending-revert-bar]').getByRole('button').click();
          await reopen(); // a page that loaded the bar before expiry
          const expiredRows = page.locator('[data-lending-revert-status="skipped_expired"]');
          await expiredRows.first().waitFor();
          t.eq('过期预览仍列三张记录、没有确认撤回按钮', [await expiredRows.count(), await dialogButton(page, '确认撤回').count()], [3, 0]);
          t.has('过期预览有原因说明', (await dialogState(page)).text, '撤回有效期已过');
          await browser.shot('M-71-probe-expired-preview');
          await dialogButton(page, '取消').click();
          await page.getByRole('dialog').waitFor({ state: 'hidden' });
          expiredAtPreview = false;
          await reopen();
          const refused = await confirmAndCapture(page, { label: '确认撤回', urlPart: '/revert' });
          t.eq('确认遇到 409 revert_expired', [refused.status, refused.json?.code], [409, 'revert_expired']);
          t.has('界面写原因、没有白屏', refused.dialog?.text, '撤回有效期已过');
          await browser.shot('M-71-probe-confirm-expired');
          t.eq('两个探针均未向假 CPA 写入', patches(since()).length, 0);
        } finally {
          await browser.close();
        }
      });
    },
  },
  {
    id: 'batch-deadline',
    title: '批次总时限：在途一张不确定，后面的不写（真应用）',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 's18-deadline', enableSwitch: true, env: {
        OMCPA_REQUEST_TIMEOUT: '45s', OMCPA_LENDING_BATCH_TIMEOUT: '30s',
      } }, async (env) => {
        const body = poolBody(await env.pool(POOL));
        await env.control.addWriteRule({ nth: 2, hang: true });
        const since = env.mark();
        const started = Date.now();
        let transport;
        try {
          const reply = await env.api('POST', env.paths.apply, body);
          transport = { status: reply.status, ms: reply.ms, body: reply.json };
        } catch (error) {
          transport = { ms: Date.now() - started, name: error.name, message: error.message, cause: error.cause?.code };
        }
        const db = new DatabaseSync(path.join(env.dir, 'oh-my-cpa.db'), { readOnly: true });
        let batch;
        try {
          const latest = db.prepare('SELECT result, reason_code, applied_count, not_attempted_count FROM quota_lending_write_batches ORDER BY created_at_ms DESC LIMIT 1');
          batch = await waitFor(() => {
            const row = latest.get();
            return row && row.result !== 'running' ? row : null;
          }, { timeoutMs: 12_000, label: 'durable batch result' });
        } finally {
          db.close();
        }
        const records = (await env.api('GET', `${env.paths.adjustments}?limit=20`)).json?.items ?? [];
        const evidence = { transport, batch, writes: writeSequence(since()), records: records.map((item) => [item.name, item.result]).sort() };
        t.save('outcome.json', evidence);
        t.note(JSON.stringify(evidence));
        t.check('客户端收到包含逐张结果的 HTTP 200', transport.status === 200 && transport.body?.reason_code === 'batch_timeout', JSON.stringify(transport));
        t.check('触发 30 秒批次预算，落库一张已生效、一张没轮到', batch.reason_code === 'batch_timeout' && batch.applied_count === 1 && batch.not_attempted_count === 1 && transport.ms >= 29_000 && transport.ms < 43_000, JSON.stringify(batch));
        t.eq('只到两次 PATCH，后面的 b 没有写请求', evidence.writes, ['codex-demo-d=-30', 'codex-demo-c=-20']);
        t.eq('超时那张记 uncertain，已写的一张留成功记录', evidence.records, [['codex-demo-c.json', 'uncertain'], ['codex-demo-d.json', 'success']]);
      });
    },
  },
];
