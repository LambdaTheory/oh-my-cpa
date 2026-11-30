// Static guard for the AC-43 document sync only. It never starts the application.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const cases = fs.readFileSync(path.join(here, '..', '..', 'cases.md'), 'utf8');
const r1 = fs.readFileSync(path.join(here, '..', 'report-r1-write.md'), 'utf8');
const r2 = fs.readFileSync(path.join(here, '..', 'report-r2-write.md'), 'utf8');

let failed = 0;
const check = (label, ok, detail = '') => {
  if (!ok) failed += 1;
  console.log(`${ok ? 'PASS' : 'FAIL'} ${label}${ok ? '' : ` — ${detail}`}`);
};
const headings = [...cases.matchAll(/^### M-(\d+) /gm)].map((match) => Number(match[1]));
const duplicates = headings.filter((value, index) => headings.indexOf(value) !== index);
check('case ids unchanged at 166 unique ids', headings.length === 166 && duplicates.length === 0, `${headings.length}; dup ${[...new Set(duplicates)]}`);
const levels = ['P0', 'P1', 'P2'].map((level) => (cases.match(new RegExp(`（${level} · `, 'g')) ?? []).length);
check('P0/P1/P2 headings unchanged at 111/53/2', levels.join('/') === '111/53/2', levels.join('/'));
check('AC-43 rows appear in the index and 18.2 only', (cases.match(/^\| AC-43 \|/gm) ?? []).length === 2);
check('original r1 verdict and counts are untouched', /通过 39、不通过 10、阻塞 0、未测 2/.test(r1) && /^\| P0 \| 29 \| 7 \| 0 \| 2 \| 38 \|$/m.test(r1), /通过 39|P0 \| 29/.test(r1) ? 'summary or P0 row mismatch' : 'r1 text changed');
check('r2 names the authorization source without a person name', /运营托管授权决定（2026-11-30 13:35/.test(r2) && !/Ayachi|浩文/.test(r2));
const trial = cases.split('### 17.10')[1].split('\n### 18.1')[0] ?? '';
check('conservative rule is stated', /applied` \/ `already_applied/.test(trial) && /skipped_\*` 都不能替代/.test(trial) && /提示人工继续/.test(trial), trial.slice(0, 80));
check('cost and normal-success contrast are stated', /不再承诺必然自动恢复/.test(trial) && /不能把一切重试都改成暂停/.test(trial));
check('every retested item states a layer and the rest stay pending', /新实现复测通过/.test(r2) && /尚未复测/.test(r2) && /接口层/.test(r2));
check('early gap tests recorded without claiming the final binary', /## 6\. 早期补验 · 源码 56e078be/.test(r2) && /不代替最终二进制/.test(r2) && /TestS18M61NonemptyStateSurvivesLendingWrites/.test(r2) && /TestS18M64RosterReadFailsAfterAdvice/.test(r2));
check('section 7 names binary, hash and source', /## 7\. r2 复测 · 源码 739f0b44 \/ 二进制 58cda758/.test(r2) && /73969937808cd29092b7260412563a67434979a0d9e015cf94075ddea8b58672/.test(r2));
check('section 7 never rewrites r1 numbers', /通过 39、不通过 10、阻塞 0、未测 2/.test(r1) && !/r2 复测[^\n]{0,80}通过 39/.test(r2));
check('section 7 states which items were reused, not rerun', /复用旧证据/.test(r2) && /M-71/.test(r2));
console.log(failed ? `${failed} failed` : 'all static assertions passed; no environment was started');
process.exitCode = failed ? 1 : 0;
