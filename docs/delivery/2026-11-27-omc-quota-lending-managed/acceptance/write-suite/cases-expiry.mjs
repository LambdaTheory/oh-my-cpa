// M-71 on the real application: the shortest allowed revert retention (1h) plus real waiting.
// The run takes a little over an hour; it keeps one environment alive and polls the preview.
import fs from 'node:fs';
import path from 'node:path';
import { EVIDENCE_DIR, waitFor, withEnv } from './env.mjs';
import { patches, poolBody } from './lib.mjs';
import { openBrowser } from './browser.mjs';

const POOL = 'codex:pro';

export const cases = [
  {
    id: 'M-71-real',
    title: 'M-71 真应用：撤回有效期取最小值 1 小时，真实等待之后过期',
    async run(t) {
      await withEnv({ fixture: 'managedBatch', name: 'm71-real', enableSwitch: true, env: { OMCPA_LENDING_REVERT_RETENTION: '1h' } }, async (env) => {
        const stateFile = path.join(EVIDENCE_DIR, 'M-71-real-state.json');
        const applied = await env.api('POST', env.paths.apply, poolBody(await env.pool(POOL)));
        const startedAt = Date.now();
        const batchId = applied.json?.batch_id;
        t.eq('写入成功', applied.json?.result, 'success');
        const early = await env.api('GET', env.paths.revert(batchId));
        t.check('有效期内预览：expired 为 false、可恢复 3 张', early.json?.expired === false && early.json?.restorable_count === 3, early.text.slice(0, 200));
        const expiresAt = early.json?.expires_at_ms;
        t.note(`批次 ${batchId} 写于 ${new Date(startedAt).toISOString()}，撤回到期 ${new Date(expiresAt).toISOString()}（${Math.round((expiresAt - startedAt) / 60000)} 分钟后）`);
        fs.writeFileSync(stateFile, JSON.stringify({ batchId, startedAt, expiresAt }, null, 2));
        const pool = await env.pool(POOL);
        t.eq('有效期内拆借数据 revert_available 为 true', pool.revert_available, true);

        await waitFor(async () => Date.now() > expiresAt + 5000, { timeoutMs: 3 * 3600 * 1000, intervalMs: 30_000, label: 'the revert retention to pass' });

        const since = env.mark();
        const preview = await env.api('GET', env.paths.revert(batchId));
        t.check('过期后预览仍 200，expired 为 true、restorable_count 为 0', preview.status === 200 && preview.json?.expired === true && preview.json?.restorable_count === 0, preview.text.slice(0, 300));
        t.check('过期后预览每张卡 skipped_expired', (preview.json?.cards ?? []).length === 3 && preview.json.cards.every((card) => card.status === 'skipped_expired'), JSON.stringify(preview.json?.cards));
        const execute = await env.api('POST', env.paths.revert(batchId), {});
        t.check('过期后执行回 409 revert_expired', execute.status === 409 && execute.json?.code === 'revert_expired', `${execute.status} ${execute.text}`);
        t.eq('过期后没有任何写', patches(since()).length, 0);
        const expiredPool = await env.pool(POOL);
        t.eq('过期后 revert_available 为 false', expiredPool.revert_available, false);
        const records = (await env.api('GET', `${env.paths.adjustments}?limit=50`)).json?.items ?? [];
        t.eq('过期后调节记录仍在（3 条）', records.length, 3);
        const browser = await openBrowser(env);
        try {
          await browser.goLending();
          t.eq('过期后页面不显示撤回条', await browser.page.locator('[data-lending-revert-bar]').count(), 0);
          await browser.shot('M-71-real-expired');
        } finally {
          await browser.close();
        }
        const priorities = await env.priorities();
        t.eq('过期后数字原样（-30、-20、-10 仍在）', [priorities['codex-demo-d.json'], priorities['codex-demo-c.json'], priorities['codex-demo-b.json']], [-30, -20, -10]);
      });
    },
  },
];
