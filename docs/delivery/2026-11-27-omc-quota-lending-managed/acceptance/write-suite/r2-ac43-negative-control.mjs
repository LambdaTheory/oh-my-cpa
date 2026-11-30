// R2 · AC-43 negative control: the retry rule must be frozen by a test that goes RED
// when the rule is broken. This script makes a copy of internal/managed/pass.go with
// retrySettled() weakened to "anything counts as settled", then runs the same test
// twice: once on the real tree (must pass) and once with the weakened copy handed to
// the compiler via -overlay (must FAIL). Nothing on disk under internal/ changes.
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(HERE, '../../../../..');
const WORK = path.join(ROOT, 'tmp', 'ac43-negative-control');
const TEST = '^TestExchangeRetrySkippedCardStillPauses$';

const source = fs.readFileSync(path.join(ROOT, 'internal/managed/pass.go'), 'utf8');
const original = `func retrySettled(status string) bool {
	return status == CardApplied || status == CardAlreadyApplied
}`;
if (!source.includes(original)) throw new Error('retrySettled no longer has the expected shape; update this control');
fs.mkdirSync(WORK, { recursive: true });
fs.writeFileSync(path.join(WORK, 'pass.go'), source.replace(original, `func retrySettled(status string) bool {
	// NEGATIVE CONTROL: every status treated as settled (must be rejected by the test).
	_ = status
	return true
}`));
fs.writeFileSync(path.join(WORK, 'overlay.json'), JSON.stringify({
  Replace: { 'internal/managed/pass.go': 'tmp/ac43-negative-control/pass.go' },
}, null, 2));

const goTest = (overlay) => spawnSync('docker', [
  'run', '--rm', '--name', 'heavy-s18', '--cpus=6', '--network', 'none',
  '-v', `${ROOT.replace(/\\/g, '/')}:/src:ro`,
  '-v', 'omc-go-mod:/go/pkg/mod', '-v', 'omc-gocache:/root/.cache/go-build',
  '-w', '/src', '-e', 'GOPROXY=off', '-e', 'GOTOOLCHAIN=local', 'golang:1.27.1',
  'go', 'test', '-count=1', '-run', TEST, ...(overlay ? [`-overlay=${overlay}`] : []), './internal/managed',
], { encoding: 'utf8' });

const real = goTest(null);
const mutant = goTest('tmp/ac43-negative-control/overlay.json');
const summarize = (label, run) => {
  const status = run.status === 0 ? 'PASS' : 'FAIL';
  console.log(`${label}: ${status}`);
  const tail = `${run.stdout ?? ''}${run.stderr ?? ''}`.trim().split('\n').slice(-6).join('\n');
  if (tail) console.log(tail.split('\n').map((line) => `    ${line}`).join('\n'));
  return run.status === 0;
};

const realPassed = summarize('real tree (expected PASS)', real);
const mutantPassed = summarize('weakened retrySettled (expected FAIL)', mutant);
const ok = realPassed && !mutantPassed;
console.log(ok
  ? 'AC-43 control OK: the test passes on the real rule and turns red when the rule is weakened'
  : 'AC-43 control BROKEN: the test does not distinguish the real rule from the weakened one');
process.exitCode = ok ? 0 : 1;
