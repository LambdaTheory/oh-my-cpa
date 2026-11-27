import assert from 'node:assert/strict';
import { once } from 'node:events';
import test from 'node:test';
import { startLendingHarness } from './acceptance/lending-managed/harness.mjs';
import {
  expectNoWrites,
  expectOnlyPriorityFields,
  expectPriority,
  expectWrites,
  writeBodies,
} from './acceptance/lending-managed/assertions.mjs';

// What the fake CPA has to be able to do before a managed write, its snapshot and
// undo, and a managed loop can be verified anywhere but a real gateway. Each test
// names the gateway behaviour the console meets, not the control that produces it.

async function withHarness(options, run) {
  const harness = await startLendingHarness(options);
  try {
    await run(harness);
  } finally {
    await harness.stop();
  }
}

const apiCall = async (harness, url, authIndex) => {
  const response = await fetch(`${harness.cpaURL}/v8/management/requests/api-call`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${harness.client.managementKey}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ url, auth_index: authIndex }),
  });
  assert.equal(response.status, 200);
  return (await response.json()).body;
};

const nextTurn = () => new Promise((resolve) => setImmediate(resolve));

async function untilCondition(predicate, label) {
  // An observable condition, never a fixed wait: the predicate is the fixture's
  // own write counter, which moves the moment the request is parsed.
  for (let attempt = 0; attempt < 2000; attempt += 1) {
    if (await predicate()) return;
    await nextTurn();
  }
  throw new Error(`condition never held: ${label}`);
}

test('a rule can fail one chosen write and leave the value alone', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addWriteRule({ nth: 2, respond: { status: 500, error: 'upstream error' } });
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 0)).status, 200);
    assert.equal((await harness.client.patchPriority('codex-demo-b.json', -10)).status, 500);
    assert.equal((await harness.client.patchPriority('codex-demo-c.json', -20)).status, 200);
    await expectPriority(harness.client, 'codex-demo-b.json', 0);
    await expectPriority(harness.client, 'codex-demo-c.json', -20);
    const writes = expectWrites(await harness.control.requests(), [
      { name: 'codex-demo-a.json', priority: 0 },
      { name: 'codex-demo-b.json', priority: -10 },
      { name: 'codex-demo-c.json', priority: -20 },
    ]);
    expectOnlyPriorityFields(writes.length === 0 ? writes : await harness.control.requests());
  });
});

test('a rule can reject with 400/422 or answer 404, and only for the card it names', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.setWriteRules([
      { name: 'codex-demo-a.json', respond: { status: 422, error: 'priority out of range' } },
      { name: 'codex-demo-c.json', respond: { status: 404, error: 'auth file not found' } },
    ]);
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 5)).status, 422);
    assert.equal((await harness.client.patchPriority('codex-demo-c.json', -20)).status, 404);
    assert.equal((await harness.client.patchPriority('codex-demo-b.json', -10)).status, 200);
    await expectPriority(harness.client, 'codex-demo-a.json', 0);
    await expectPriority(harness.client, 'codex-demo-b.json', -10);
    await expectPriority(harness.client, 'codex-demo-c.json', 0);
  });
});

test('a rule runs out after its attempts and the next write passes', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addWriteRule({ name: 'codex-demo-a.json', times: 2, respond: { status: 500 } });
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 3)).status, 500);
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 4)).status, 500);
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 5)).status, 200);
    await expectPriority(harness.client, 'codex-demo-a.json', 5);
    assert.deepEqual(await harness.control.writeRules(), [{ name: 'codex-demo-a.json', times: 2, remaining: 0, respond: { status: 500 } }]);
  });
});

test('a slow rule delays the answer and still applies the write', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addWriteRule({ name: 'codex-demo-a.json', delayMs: 150 });
    const startedAt = Date.now();
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 4)).status, 200);
    const elapsed = Date.now() - startedAt;
    assert.ok(elapsed >= 140, `the slow rule answered after ${elapsed}ms, expected at least 140ms`);
    await expectPriority(harness.client, 'codex-demo-a.json', 4);
  });
});

test('a hung write is abandoned by a restart and never changed the value', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addWriteRule({ name: 'codex-demo-a.json', hang: true });
    const pending = harness.client.patchPriority('codex-demo-a.json', 9);
    await untilCondition(() => harness.fakeCpa.fixture.writeCount() === 1, 'the held write arriving');
    await harness.control.restart();
    await assert.rejects(pending);
    await expectPriority(harness.client, 'codex-demo-a.json', 0);
    const writes = await harness.control.requests();
    assert.equal(writeBodies(writes).length, 1);
    assert.equal(writeBodies(writes)[0].priority, 9);
  });
});

test('a 200 that does not change the value is the "readback disagrees" disk failure', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addWriteRule({ name: 'codex-demo-a.json', skipApply: true });
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', -30)).status, 200);
    await expectPriority(harness.client, 'codex-demo-a.json', 0);
  });
});

test('a 200 that a restart forgets is the "readback agrees, restart went back" disk failure', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addWriteRule({ name: 'codex-demo-a.json', volatile: true });
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', -30)).status, 200);
    await expectPriority(harness.client, 'codex-demo-a.json', -30);
    assert.deepEqual(await harness.control.restart(), ['codex-demo-a.json']);
    await expectPriority(harness.client, 'codex-demo-a.json', 0);
  });
});

test('a durable write survives a restart, and persistence can be withdrawn per card', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 7)).status, 200);
    await harness.control.restart();
    await expectPriority(harness.client, 'codex-demo-a.json', 7);

    await harness.control.setWritePersistence('codex-demo-b.json', false);
    assert.equal((await harness.client.patchPriority('codex-demo-b.json', -10)).status, 200);
    await expectPriority(harness.client, 'codex-demo-b.json', -10);
    await harness.control.restart();
    await expectPriority(harness.client, 'codex-demo-b.json', 0);
  });
});

test('a runtime-only card refuses a write with 409 and keeps its number', async () => {
  await withHarness({ fixture: 'managedRuntimeOnly' }, async (harness) => {
    const refused = await harness.client.patchPriority('codex-runtime-demo.json', 15);
    assert.equal(refused.status, 409);
    assert.match((await refused.json()).error, /cannot be modified directly/);
    await expectPriority(harness.client, 'codex-runtime-demo.json', 0);
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 15)).status, 200);
    await expectPriority(harness.client, 'codex-demo-a.json', 15);
  });
});

test('the clock starts at real time and a past refill instant rolls the window', async () => {
  await withHarness({ fixture: 'managedFlip' }, async (harness) => {
    const before = await harness.control.now();
    assert.ok(Math.abs(before - Date.now()) < 5_000, `the default clock is ${before}, wall time ${Date.now()}`);
    const initial = (await apiCall(harness, 'https://chatgpt.com/backend-api/wham/usage', 'auth-lend-flip-a')).rate_limit.secondary_window;
    assert.equal(initial.used_percent, 45);

    await harness.control.advanceClock(1.6 * 86_400_000);
    const rolled = (await apiCall(harness, 'https://chatgpt.com/backend-api/wham/usage', 'auth-lend-flip-a')).rate_limit.secondary_window;
    assert.equal(rolled.used_percent, 0, 'a window past its refill instant comes back with a cleared usage');
    assert.equal(rolled.reset_at - initial.reset_at, 604_800, 'the refill instant moves forward one period');
    assert.ok(rolled.reset_at * 1000 > await harness.control.now());

    const untouched = (await apiCall(harness, 'https://chatgpt.com/backend-api/wham/usage', 'auth-lend-flip-b')).rate_limit.secondary_window;
    assert.equal(untouched.used_percent, 40, 'a window that has not refilled keeps its reading');
    assert.equal(untouched.reset_at, initial.reset_at + 1.5 * 86_400);
  });
});

test('one card can be refilled now without moving the others', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    const before = (await apiCall(harness, 'https://chatgpt.com/backend-api/wham/usage', 'auth-lend-batch-c')).rate_limit.secondary_window;
    const refilled = await harness.control.refill('codex-demo-c.json');
    assert.equal(refilled.authIndex, 'auth-lend-batch-c');
    const after = (await apiCall(harness, 'https://chatgpt.com/backend-api/wham/usage', 'auth-lend-batch-c')).rate_limit.secondary_window;
    assert.equal(after.used_percent, 0);
    assert.equal(after.reset_after_seconds, 604_800);
    assert.ok(after.reset_at > before.reset_at, 'the forced refill moves the instant forward');
    const sibling = (await apiCall(harness, 'https://chatgpt.com/backend-api/wham/usage', 'auth-lend-batch-d')).rate_limit.secondary_window;
    assert.equal(sibling.used_percent, 65);
  });
});

test('a direct edit changes the number without entering the write log', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.client.patchPriority('codex-demo-a.json', 1);
    await harness.control.setPriority('codex-demo-a.json', 33);
    await expectPriority(harness.client, 'codex-demo-a.json', 33);
    expectWrites(await harness.control.requests(), [{ name: 'codex-demo-a.json', priority: 1 }]);
    const controlWrites = await harness.control.controlWrites();
    assert.equal(controlWrites.length, 1);
    assert.equal(controlWrites[0].name, 'codex-demo-a.json');
    assert.equal(controlWrites[0].priority, 33);
  });
});

test('nothing is written when a suite clears the log and the rules', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.clearWriteRules();
    await harness.control.resetWriteCounters();
    const requests = await harness.control.requests();
    expectNoWrites(requests);
    assert.equal(harness.fakeCpa.fixture.writeCount(), 0);
  });
});

test('the per-provider scene reads back one pool each for Codex, Claude and Command Code', async () => {
  await withHarness({ fixture: 'managedProviders' }, async (harness) => {
    const files = await harness.client.credentials();
    const byProvider = (provider) => files.filter((file) => file.provider === provider).map((file) => file.name).sort();
    assert.deepEqual(byProvider('codex'), ['codex-demo-a.json', 'codex-demo-b.json']);
    assert.deepEqual(byProvider('claude'), ['claude-demo-a.json', 'claude-demo-b.json']);
    assert.deepEqual(byProvider('commandcode'), ['commandcode-demo-a.json', 'commandcode-demo-b.json']);

    const claude = await apiCall(harness, 'https://api.anthropic.com/api/oauth/usage', 'auth-lend-providers-cl-a');
    assert.equal(claude.seven_day.utilization, 20);
    const profile = await apiCall(harness, 'https://api.anthropic.com/api/oauth/profile', 'auth-lend-providers-cl-a');
    assert.equal(profile.account.has_claude_pro, true);

    const credits = await apiCall(harness, 'https://api.commandcode.ai/alpha/billing/credits', 'auth-lend-providers-cc-a');
    assert.equal(credits.windowLimits.weekly.used, 14);
    const subscription = await apiCall(harness, 'https://api.commandcode.ai/alpha/billing/subscriptions', 'auth-lend-providers-cc-a');
    assert.equal(subscription.data.planId, 'individual-goat');
  });
});

test('an antigravity scene can carry a plan but no long window', async () => {
  await withHarness({ fixture: 'managedNoLongWindow' }, async (harness) => {
    const plan = await apiCall(harness, 'https://daily-cloudcode-pa.googleapis.com/v1internal:loadCodeAssist', 'auth-lend-antigravity-ag-a');
    assert.equal(plan.currentTier.id, 'g1-pro-tier');
    const usage = await apiCall(harness, 'https://daily-cloudcode-pa.googleapis.com/v1internal:retrieveUserQuotaSummary', 'auth-lend-antigravity-ag-a');
    const buckets = usage.groups.flatMap((group) => group.buckets);
    assert.deepEqual(buckets.map((bucket) => bucket.window), ['5h']);
  });
});

test('a restart also abandons a held control request so a server can close', async () => {
  const harness = await startLendingHarness({ fixture: 'managedBatch' });
  await harness.control.addWriteRule({ name: 'codex-demo-a.json', hang: true });
  const pending = harness.client.patchPriority('codex-demo-a.json', 2);
  await untilCondition(() => harness.fakeCpa.fixture.writeCount() === 1, 'the held write arriving');
  await harness.stop();
  await assert.rejects(pending);
});

test('a drop rule applies the write and still breaks the connection', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addWriteRule({ nth: 1, drop: { apply: true } });
    await assert.rejects(harness.client.patchPriority('codex-demo-a.json', 5));
    await expectPriority(harness.client, 'codex-demo-a.json', 5);
    expectWrites(await harness.control.requests(), [{ name: 'codex-demo-a.json', priority: 5 }]);
  });
});

test('a drop rule leaves the value alone when it breaks the connection', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addWriteRule({ nth: 1, drop: { apply: false } });
    await assert.rejects(harness.client.patchPriority('codex-demo-a.json', 5));
    await expectPriority(harness.client, 'codex-demo-a.json', 0);
  });
});

test('a read rule fails the first credential-list read after a write', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addReadRule({ after: 'write', nth: 1, respond: { status: 500 } });
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 3)).status, 200);
    const failed = await fetch(`${harness.cpaURL}/v8/management/credentials`, {
      headers: { Authorization: `Bearer ${harness.client.managementKey}` },
    });
    assert.equal(failed.status, 500);
    const files = await harness.client.credentials();
    assert.ok(files.some((file) => file.name === 'codex-demo-a.json'));
  });
});

test('a read rule leaves one card out of the list for a set number of reads', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addReadRule({ after: 'write', nth: 1, times: 2, omit: ['codex-demo-d.json'] });
    assert.equal((await harness.client.patchPriority('codex-demo-a.json', 3)).status, 200);
    const read = async () => (await fetch(`${harness.cpaURL}/v8/management/credentials`, {
      headers: { Authorization: `Bearer ${harness.client.managementKey}` },
    })).json();
    assert.equal((await read()).files.some((file) => file.name === 'codex-demo-d.json'), false);
    assert.equal((await read()).files.some((file) => file.name === 'codex-demo-d.json'), false);
    assert.equal((await read()).files.some((file) => file.name === 'codex-demo-d.json'), true);
  });
});

test('read rules can be listed, replaced and cleared over the control door', async () => {
  await withHarness({ fixture: 'managedBatch' }, async (harness) => {
    await harness.control.addReadRule({ after: 'write', nth: 1, respond: { status: 502 } });
    assert.equal((await harness.control.readRules()).length, 1);
    await harness.control.setReadRules([{ after: 'write', nth: 2, respond: { status: 503 } }]);
    assert.deepEqual((await harness.control.readRules()).map((rule) => rule.nth), [2]);
    await harness.control.clearReadRules();
    assert.equal((await harness.control.readRules()).length, 0);
  });
});
