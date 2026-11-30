// Usage: node run.mjs <group> [M-xx ...]
//   groups: core | switch | confirm | results | uncertain
// Each group file exports `cases`: [{ id, title, run(case) }]. A case starts its own
// environments (fake CPA + built binary) and stops them before returning.
import { runCases } from './lib.mjs';

const [group, ...only] = process.argv.slice(2);
if (!group) {
  console.error('usage: node run.mjs <group> [case ids...]');
  process.exit(2);
}
const { cases } = await import(`./cases-${group}.mjs`);
const results = await runCases(group, cases, { only: only.length ? only : null });
const bad = results.filter((entry) => !['pass', 'fail-known'].includes(entry.status));
process.exitCode = bad.length ? 1 : 0;
