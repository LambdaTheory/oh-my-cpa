// Regenerates the per-case table inside report-r1-write.md from status-map.json.
// usage: node report-table.mjs
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '../../../../..');
const reportFile = path.join(here, '..', 'report-r1-write.md');
const casesFile = path.join(here, '..', '..', 'cases.md');
const map = JSON.parse(fs.readFileSync(path.join(here, 'status-map.json'), 'utf8'));

const mine = new Set([18, 19, 21, 23, 24, 25, 26]);
for (let n = 38; n <= 76; n += 1) mine.add(n);
for (let n = 158; n <= 162; n += 1) mine.add(n);

const rows = [];
for (const line of fs.readFileSync(casesFile, 'utf8').split('\n')) {
  const match = line.match(/^### M-(\d+) (.+?)（(P\d) · (.+?) · (.+?)）\s*$/);
  if (match && mine.has(Number(match[1]))) rows.push({ n: Number(match[1]), title: match[2], level: match[3], planned: match[4] });
}
const order = (n) => (n >= 158 ? n + 1000 : n);
rows.sort((a, b) => order(a.n) - order(b.n));

const section = (n) => {
  if (n <= 28) return '3 总开关';
  if (n <= 51) return '5 确认单与写前核对';
  if (n <= 61) return '6 只写优先级与先记后写';
  if (n <= 76) return '7 结果与撤回';
  return '7 补充（结果不确定等）';
};

const out = [];
let current = '';
for (const row of rows) {
  const heading = section(row.n);
  if (heading !== current) {
    if (current) out.push('');
    out.push(`**第 ${heading}**`, '', '| 编号 | 用例 | 级别 | 验证层（本轮实际） | 结果 | 说明与证据 |', '|---|---|---|---|---|---|');
    current = heading;
  }
  const entry = map[`M-${row.n}`] ?? { status: '未测', layer: '—', note: '' };
  out.push(`| M-${row.n} | ${row.title.replace(/\|/g, '/')} | ${row.level} | ${entry.layer} | ${entry.status} | ${entry.note.replace(/\|/g, '/')} |`);
}
const table = out.join('\n');

const text = fs.readFileSync(reportFile, 'utf8');
const begin = '<!-- table:begin -->';
const end = '<!-- table:end -->';
const head = text.slice(0, text.indexOf(begin) + begin.length);
const tail = text.slice(text.indexOf(end));
fs.writeFileSync(reportFile, `${head}\n${table}\n${tail}`);

const tally = {};
for (const row of rows) {
  const status = (map[`M-${row.n}`]?.status ?? '未测').split('（')[0];
  tally[status] = (tally[status] ?? 0) + 1;
}
console.log(`${rows.length} cases`, JSON.stringify(tally), path.relative(root, reportFile));
