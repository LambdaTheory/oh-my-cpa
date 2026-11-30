import assert from 'node:assert/strict';

/**
 * Assertions a managed-write suite makes about what reached the gateway.
 *
 * A write log (the fake CPA's `requests`) is the evidence: the console may only
 * send `name` and `priority`, in the order the plan chose, and "nothing happened"
 * has to be provable too. Readback is asserted through the gateway's own
 * credential list, never through the fixture's memory, so a write that was
 * accepted but not stored is caught.
 */

export function writeBodies(requests = []) {
  return requests
    .filter((entry) => entry.method === 'PATCH' && /\/credentials\/fields$/.test(entry.path))
    .map((entry) => {
      try {
        return JSON.parse(entry.body || '{}');
      } catch {
        return {};
      }
    });
}

export function expectWriteCount(requests, expected) {
  const writes = writeBodies(requests);
  assert.equal(
    writes.length,
    expected,
    `expected ${expected} credential write(s), saw ${writes.length}: ${JSON.stringify(writes)}`,
  );
  return writes;
}

export function expectWrites(requests, expected) {
  const writes = expectWriteCount(requests, expected.length);
  assert.deepEqual(
    writes.map(({ name, priority }) => ({ name, priority })),
    expected.map(({ name, priority }) => ({ name, priority })),
  );
  return writes;
}

export function expectNoWrites(requests) {
  return expectWriteCount(requests, 0);
}

export function expectOnlyPriorityFields(requests) {
  for (const [index, write] of writeBodies(requests).entries()) {
    assert.deepEqual(
      Object.keys(write).sort(),
      ['name', 'priority'],
      `write ${index + 1} carried ${Object.keys(write).join(', ')}; a priority change may only send name and priority`,
    );
  }
}

export async function expectPriority(client, name, expected) {
  const file = (await client.credentials()).find((entry) => entry.name === name);
  assert.ok(file, `credential ${name} is not on the roster`);
  assert.equal(file.priority, expected, `credential ${name} reads back ${file.priority}, expected ${expected}`);
}

export function expectControlWrite(controlWrites, expected) {
  const writes = controlWrites.map(({ name, priority }) => ({ name, priority }));
  assert.deepEqual(writes, expected.map(({ name, priority }) => ({ name, priority })));
}
