// Case recorder and small helpers shared by the write-side suite.
import fs from 'node:fs';
import path from 'node:path';
import { EVIDENCE_DIR } from './env.mjs';
import { writeBodies } from '../../../../../scripts/acceptance/lending-managed/assertions.mjs';

// Fake secrets keep their first six characters and lose the rest, wherever they
// are about to be written (evidence files, console output).
export const maskSecrets = (text) => String(text).replace(/FAKE-SECRET-[A-Za-z0-9_-]+/g, (match) => `${match.slice(0, 6)}${'*'.repeat(Math.max(match.length - 6, 0))}`);

export class Case {
  constructor(id, title) {
    this.id = id;
    this.title = title;
    this.checks = [];
    this.notes = [];
    this.files = [];
  }

  // `known` tags a failure that an earlier review or the dispatch already reported
  // (F-5 and so on); it is still recorded as a failed check.
  check(label, ok, detail = '', known = '') {
    this.checks.push({ ok: Boolean(ok), label, detail: ok ? '' : maskSecrets(detail), known: ok ? '' : known });
    return Boolean(ok);
  }

  eq(label, actual, expected, known = '') {
    const same = JSON.stringify(actual) === JSON.stringify(expected);
    return this.check(label, same, `expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`, known);
  }

  has(label, haystack, needle, known = '') {
    const found = String(haystack).includes(needle);
    return this.check(label, found, `"${needle}" not found in: ${String(haystack).slice(0, 300)}`, known);
  }

  lacks(label, haystack, needle, known = '') {
    const found = String(haystack).includes(needle);
    return this.check(label, !found, `unexpected "${needle}" in: ${String(haystack).slice(0, 300)}`, known);
  }

  note(text) {
    this.notes.push(maskSecrets(text));
  }

  // A deviation from the case text that does not break the PRD claim under test:
  // it is listed as an out-of-scope observation and never fails the case.
  observe(id, text) {
    (this.observations ??= []).push({ id, text: maskSecrets(text) });
  }

  save(name, data) {
    fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
    const file = path.join(EVIDENCE_DIR, `${this.id}-${name}`);
    fs.writeFileSync(file, maskSecrets(typeof data === 'string' ? data : JSON.stringify(data, null, 2)));
    this.files.push(path.basename(file));
    return file;
  }

  get status() {
    if (this.error) return 'error';
    if (this.blocked) return 'blocked';
    const failed = this.checks.filter((entry) => !entry.ok);
    if (failed.length === 0) return this.partial ? 'partial' : 'pass';
    return failed.every((entry) => entry.known) ? 'fail-known' : 'fail';
  }

  summary() {
    return {
      id: this.id,
      title: this.title,
      status: this.status,
      checks: this.checks.length,
      failed: this.checks.filter((entry) => !entry.ok),
      notes: this.notes,
      observations: this.observations ?? [],
      files: this.files,
      error: this.error,
      blocked: this.blocked,
      partial: this.partial,
    };
  }
}

// Runs the listed cases one after another; a thrown error is recorded, not fatal.
export async function runCases(label, cases, { only = null } = {}) {
  const results = [];
  for (const entry of cases) {
    if (only && !only.includes(entry.id)) continue;
    const instance = new Case(entry.id, entry.title);
    const started = Date.now();
    try {
      await entry.run(instance);
    } catch (error) {
      instance.error = maskSecrets(String(error?.stack ?? error)).split('\n').slice(0, 6).join('\n');
    }
    const summary = instance.summary();
    summary.seconds = Math.round((Date.now() - started) / 100) / 10;
    results.push(summary);
    const failedLines = summary.failed.map((item) => `      x ${item.known ? `[${item.known}] ` : ''}${item.label}: ${item.detail}`.slice(0, 260));
    console.log(`${summary.status.toUpperCase().padEnd(10)} ${summary.id} ${summary.title} (${summary.checks} checks, ${summary.seconds}s)`);
    for (const line of failedLines) console.log(line);
    for (const item of summary.observations) console.log(`      ~ ${item.id}: ${item.text}`.slice(0, 240));
    if (summary.error) console.log(`      ERROR ${summary.error.split('\n')[0]}`);
  }
  fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
  const file = path.join(EVIDENCE_DIR, `results-${label}-${new Date().toISOString().replace(/[-:TZ.]/g, '').slice(0, 14)}.json`);
  fs.writeFileSync(file, maskSecrets(JSON.stringify(results, null, 2)));
  const tally = results.reduce((acc, item) => ({ ...acc, [item.status]: (acc[item.status] ?? 0) + 1 }), {});
  console.log(`--- ${label}: ${JSON.stringify(tally)} -> ${path.relative(process.cwd(), file)}`);
  return results;
}

// Body of the apply request exactly as the page builds it: the cards that need a
// change and can be edited, in page order, "now" as the page shows it.
export function poolBody(pool, { exclude = [], tweak = {} } = {}) {
  return {
    pool_id: pool.id,
    cards: pool.cards
      .filter((card) => card.needs_change && card.can_edit_priority && !exclude.includes(card.auth_index))
      .map((card) => ({
        auth_index: card.auth_index,
        name: card.name,
        current_priority: card.priority,
        target_priority: card.suggested_priority,
        ...(tweak[card.auth_index] ?? {}),
      })),
  };
}

export const cardNames = (pool) => Object.fromEntries(pool.cards.map((card) => [card.name.replace(/^codex-demo-|\.json$/g, '').replace(/^(.*)$/, '$1'), card.auth_index]));

// PATCH requests the fake CPA received, as {name, priority, keys}.
export function patches(requests) {
  return writeBodies(requests).map((body) => ({ name: body.name, priority: body.priority, keys: Object.keys(body).sort() }));
}

export const patchNames = (requests) => patches(requests).map((entry) => entry.name);

// A normalised "name:priority" list, convenient for order assertions.
export const writeSequence = (requests) => patches(requests).map((entry) => `${entry.name.replace('.json', '')}=${entry.priority}`);

// The credential-list reads and PATCHes in arrival order ("R" read, "W" write).
export function accessSequence(requests) {
  return requests
    .filter((entry) => /\/credentials(\/fields)?$/.test(entry.path))
    .map((entry) => (entry.method === 'PATCH' ? 'W' : entry.method === 'GET' ? 'R' : '?'))
    .join('');
}

export const stripSpace = (text) => String(text).replace(/\s+/g, '');

// A regexp that tolerates the space antd inserts between two CJK characters.
export const cjk = (text) => new RegExp([...text].map((char) => char.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('\\s*'));
