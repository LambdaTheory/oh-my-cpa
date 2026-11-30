import assert from 'node:assert/strict';
import test from 'node:test';
import { startLendingHarness } from './acceptance/lending-managed/harness.mjs';
import { fakeCpaControl } from './acceptance/lending-managed/control.mjs';

// The control door is what an out-of-process suite drives. Its failure answers are
// part of the contract too: a bad argument must be refused loudly, not applied,
// and an unknown route must not be mistaken for a fixture command.

async function withHarness(options, run) {
  const harness = await startLendingHarness(options);
  try {
    await run(harness);
  } finally {
    await harness.stop();
  }
}

async function controlCall(harness, method, path, body) {
  const response = await fetch(`${harness.controlURL}${path}`, {
    method,
    ...(body === undefined ? {} : { headers: { 'Content-Type': 'application/json' }, body: typeof body === 'string' ? body : JSON.stringify(body) }),
  });
  const text = await response.text();
  let payload;
  try {
    payload = text === '' ? {} : JSON.parse(text);
  } catch {
    payload = { raw: text };
  }
  return { status: response.status, body: payload };
}

test('a clock request with no nowMS or advanceMs is a 400', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    const { status, body } = await controlCall(harness, 'POST', '/clock', {});
    assert.equal(status, 400);
    assert.match(body.error, /nowMS or advanceMs/);
    assert.ok(Number.isFinite(await harness.control.now()), 'the clock still answers after a refused request');
  });
});

test('a control body that is not JSON is a 400', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    const { status, body } = await controlCall(harness, 'POST', '/clock', '{not json');
    assert.equal(status, 400);
    assert.match(body.error, /must be JSON/);
  });
});

test('a listen request without a boolean is a 400 and leaves the gateway up', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    const { status, body } = await controlCall(harness, 'POST', '/listen', { up: 'yes' });
    assert.equal(status, 400);
    assert.match(body.error, /up: true or false/);
    assert.ok((await harness.client.credentials()).length > 0, 'a refused request did not close the listener');
  });
});

test('a priority write that names no card or no number is a 400', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    const missingName = await controlCall(harness, 'POST', '/priority', { priority: 1 });
    assert.equal(missingName.status, 400);
    const missingNumber = await controlCall(harness, 'POST', '/priority', { name: 'codex-demo-a.json' });
    assert.equal(missingNumber.status, 400);
    assert.equal(await harness.client.priorityOf('codex-demo-a.json'), 0, 'a refused edit left the number alone');
  });
});

test('an edit that names an unknown card is a 404', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    const direct = await controlCall(harness, 'POST', '/priority', { name: 'codex-missing.json', priority: 1 });
    assert.equal(direct.status, 404);
    assert.match(direct.body.error, /unknown credential/);
    const refuel = await controlCall(harness, 'POST', '/refill', { name: 'codex-missing.json' });
    assert.equal(refuel.status, 404);
  });
});

test('refilling a card without a long window is a 404, not a silent no-op', async () => {
  await withHarness({ fixture: 'managedNoLongWindow' }, async (harness) => {
    const { status, body } = await controlCall(harness, 'POST', '/refill', { name: 'antigravity-demo-a.json' });
    assert.equal(status, 404);
    assert.match(body.error, /no long window/);
  });
});

test('a write-rules payload that is not a list is a 400', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    const put = await controlCall(harness, 'PUT', '/write-rules', { rules: 'nope' });
    assert.equal(put.status, 400);
    const post = await controlCall(harness, 'POST', '/write-rules', { rule: 7 });
    assert.equal(post.status, 400);
  });
});

test('an unknown control route answers 404 and the fixture handler declines it', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    const { status, body } = await controlCall(harness, 'GET', '/not-a-route');
    assert.equal(status, 404);
    assert.match(body.error, /unknown control route/);

    // The in-process contract the experience environment relies on: a route it
    // does not own comes back null so an extra route can take it first.
    assert.equal(fakeCpaControl(harness.fakeCpa, 'GET', '/not-a-route'), null);
  });
});
