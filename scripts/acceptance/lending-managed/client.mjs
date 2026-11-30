import { FAKE_CPA_MANAGEMENT_KEY } from '../../fake-cpa.mjs';

/**
 * Clients for the two doors a managed-write suite needs: the fake CPA's own
 * management API (reads and writes, authenticated like the real gateway) and the
 * control surface (clock, injected failures, direct edits).
 *
 * They are separate on purpose. A write through the management client is the
 * thing under test; a control edit is what "someone changed it elsewhere" looks
 * like, and the two must not be confused in an assertion.
 */

const trimBase = (value) => String(value).replace(/\/+$/, '');

const readJson = async (response) => {
  const text = await response.text();
  if (text.trim() === '') return {};
  try {
    return JSON.parse(text);
  } catch {
    return { raw: text };
  }
};

export function createFakeCpaClient({ baseURL, managementKey = FAKE_CPA_MANAGEMENT_KEY, fetchImpl = fetch } = {}) {
  if (!baseURL) throw new Error('createFakeCpaClient needs a baseURL');
  const base = trimBase(baseURL);
  const authorized = (init = {}) => ({
    ...init,
    headers: { Authorization: `Bearer ${managementKey}`, ...(init.headers ?? {}) },
  });

  const patchFields = (body) => fetchImpl(`${base}/v8/management/credentials/fields`, authorized({
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  }));

  const credentials = async () => {
    const response = await fetchImpl(`${base}/v8/management/credentials`, authorized());
    if (!response.ok) throw new Error(`credentials read returned ${response.status}: ${await response.text()}`);
    return (await readJson(response)).files ?? [];
  };

  return {
    baseURL: base,
    managementKey,
    patchFields,
    // The one write the console is allowed to make for a priority change.
    patchPriority(name, priority) {
      return patchFields({ name, priority });
    },
    credentials,
    async priorityOf(name) {
      const file = (await credentials()).find((entry) => entry.name === name);
      return file ? file.priority : undefined;
    },
  };
}

export function createLendingControl({ baseURL, fetchImpl = fetch } = {}) {
  if (!baseURL) throw new Error('createLendingControl needs a baseURL');
  const base = trimBase(baseURL);
  const call = async (method, path, body) => {
    const response = await fetchImpl(`${base}${path}`, {
      method,
      ...(body === undefined ? {} : { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
    });
    const payload = await readJson(response);
    if (!response.ok) {
      throw new Error(`${method} ${path} returned ${response.status}: ${JSON.stringify(payload)}`);
    }
    return payload;
  };

  return {
    baseURL: base,
    now: async () => (await call('GET', '/clock')).nowMS,
    advanceClock: async (advanceMs) => (await call('POST', '/clock', { advanceMs })).nowMS,
    setClock: async (nowMS) => (await call('POST', '/clock', { nowMS })).nowMS,
    resetClock: async () => (await call('POST', '/clock/reset')).nowMS,
    setPriority: (name, priority) => call('POST', '/priority', { name, priority }),
    refill: (name) => call('POST', '/refill', { name }),
    restart: async () => (await call('POST', '/restart')).restored,
    setListening: (up) => call('POST', '/listen', { up }),
    writeRules: async () => (await call('GET', '/write-rules')).rules ?? [],
    setWriteRules: async (rules) => (await call('PUT', '/write-rules', { rules })).rules ?? [],
    addWriteRule: async (rule) => (await call('POST', '/write-rules', { rule })).rules ?? [],
    clearWriteRules: async () => (await call('DELETE', '/write-rules')).rules ?? [],
    readRules: async () => (await call('GET', '/read-rules')).rules ?? [],
    setReadRules: async (rules) => (await call('PUT', '/read-rules', { rules })).rules ?? [],
    addReadRule: async (rule) => (await call('POST', '/read-rules', { rule })).rules ?? [],
    clearReadRules: async () => (await call('DELETE', '/read-rules')).rules ?? [],
    setWritePersistence: (name, durable) => call('POST', '/write-persistence', { name, durable }),
    resetWriteCounters: () => call('POST', '/write-counters/reset'),
    requests: async () => (await call('GET', '/requests')).requests ?? [],
    controlWrites: async () => (await call('GET', '/control-writes')).writes ?? [],
  };
}
