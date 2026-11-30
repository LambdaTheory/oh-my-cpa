// Runner: node run.mjs --lane=<0|1|2> [--only=M-96,M-98] [--list]
// Each case starts its own fresh scene(s) on the lane's port triple, so cases
// of one lane run one after another and the three lanes can run side by side.

import { attachEdge } from './common.mjs';
import * as L from './lib.mjs';

const args = Object.fromEntries(process.argv.slice(2).map((arg) => {
  const [key, value] = arg.replace(/^--/, '').split('=');
  return [key, value ?? true];
}));

const modules = await Promise.all([
  import('./suite-loop.mjs'),
  import('./suite-guard.mjs'),
  import('./suite-join.mjs').catch(() => ({ cases: [] })),
  import('./suite-more.mjs'),
  import('./suite-more2.mjs').catch(() => ({ cases: [] })),
  import('./suite-switch.mjs').catch(() => ({ cases: [] })),
  import('./suite-feishu.mjs').catch(() => ({ cases: [] })),
  import('./suite-r2.mjs').catch(() => ({ cases: [] })),
]);
const all = modules.flatMap((module) => module.cases);
const only = typeof args.only === 'string' ? new Set(args.only.split(',')) : null;
const selected = all.filter((entry) => (args.lane === undefined || String(entry.lane) === String(args.lane)) && (!only || only.has(entry.id)));

if (args.list) {
  for (const entry of selected) console.log(`${entry.id}\tlane${entry.lane}\t${entry.layer}\t${entry.title}`);
  process.exit(0);
}

const lane = L.LANES[Number(args.lane ?? 0)];
const results = [];
for (const entry of selected) {
  const wrapped = {
    ...entry,
    run: async (ctx, rec) => {
      attachEdge(ctx);
      try { await entry.run(ctx, rec); } finally { await ctx.closeEdge(); }
    },
  };
  results.push(await L.runCase(wrapped, lane));
}
console.log('\n=== SUMMARY');
for (const result of results.flatMap((entry) => [entry, ...(entry.subs ?? [])])) {
  const failed = result.checks.filter((check) => !check.ok);
  console.log(`${result.verdict.toUpperCase().padEnd(8)} ${result.id} ${result.title} (${result.checks.length - failed.length}/${result.checks.length})`);
  for (const check of failed) console.log(`    - ${check.name}: ${check.detail.slice(0, 300)}`);
}
process.exit(0);
