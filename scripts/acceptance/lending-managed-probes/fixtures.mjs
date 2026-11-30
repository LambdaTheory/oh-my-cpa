/**
 * Fixtures for the managed-lending surfaces.
 *
 * The advice body reuses the shared projection so a probe cannot drift from the page it is
 * checking, and adds only the fields this phase introduced: `write_enabled`, `managed_state` and
 * `managed_reason_code`. The shared file itself stays untouched; the managed routes and the two
 * provider pools are this phase's own.
 */
import { probeLending } from '../lending-fixtures.mjs';
import { oauthManagementFixtures } from '../probes/oauthManagement.mjs';

export const MANAGED_PROVIDER = 'codex';
const HOUR = 3_600_000;

/**
 * The fields a join request may carry, per contract 5.3. The real handler decodes with
 * DisallowUnknownFields, so any extra key is a 400; the stub reproduces that so a body that only the
 * frontend believes is valid cannot pass here (the `configure_first` regression the review found was
 * invisible to every test because the stub never read the body).
 */
const JOIN_REQUEST_FIELDS = new Set(['cards']);
const JOIN_CARD_FIELDS = new Set(['pool_id', 'auth_index', 'name', 'current_priority', 'target_priority']);

/** The unknown keys a flat object carries, or the keys outside an allowlist. */
function unknownKeys(value, allowed) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  return Object.keys(value).filter((key) => !allowed.has(key));
}

/**
 * Decode a join body the way the backend does and answer per contract 5.3, or reject it the way the
 * decoder does. On success each pool named on the sheet gets one `applies[]` entry; an empty sheet
 * answers `applies: []` because nothing needed configuring.
 */
function respondJoin(request, now, clock) {
  let body;
  try {
    body = JSON.parse(request.postData() ?? '{}');
  } catch {
    return { status: 400, json: { error: 'invalid request body', code: 'invalid_request' } };
  }
  const extraTop = unknownKeys(body, JOIN_REQUEST_FIELDS);
  if (extraTop === null || extraTop.length > 0) {
    return {
      status: 400,
      json: { error: `invalid request body: unknown field "${extraTop?.[0] ?? 'body'}"`, code: 'invalid_request' },
    };
  }
  for (const card of body.cards ?? []) {
    const extraCard = unknownKeys(card, JOIN_CARD_FIELDS);
    if (extraCard === null || extraCard.length > 0) {
      return {
        status: 400,
        json: { error: `invalid request body: unknown field "${extraCard?.[0] ?? 'card'}"`, code: 'invalid_request' },
      };
    }
  }
  clock.writes.push('join');
  return { managed: managedStatus('running', now), applies: [] };
}

/** The reason code each state's bar is expected to translate, per contract 5.2. */
export const STATE_REASON = {
  running: 'joined',
  idle: 'awaiting_next_reading',
  paused: 'manual_priority_change',
  failed: 'write_failed',
};

/**
 * One provider's managed state object.
 *
 * `paused` carries the backend's supplement so the probe can see the two halves join as a
 * sentence; `idle` has neither an adjustment nor a next instant, which is what makes the bar say
 * "standing by" instead of keeping a stale promise.
 */
export function managedStatus(state, now = Date.now(), overrides = {}) {
  const base = {
    provider: MANAGED_PROVIDER,
    state,
    reason_code: overrides.reason_code ?? STATE_REASON[state] ?? '',
    reason: overrides.reason ?? '',
    reason_values: overrides.reason_values ?? {},
    since_ms: now - 2 * HOUR,
    last_adjustment: null,
    next_earliest_ms: null,
    daily_limit_reached: false,
  };
  if (state === 'running') {
    return {
      ...base,
      last_adjustment: overrides.last_adjustment === undefined
        ? {
          occurred_at_ms: now - HOUR,
          batch_id: 'probe-batch-1',
          source: 'auto',
          reason: 'The recommended order changed',
          cards: [
            { name: 'credential-01.json', old_priority: 0, new_priority: 10 },
            { name: 'credential-02.json', old_priority: 10, new_priority: 20 },
          ],
        }
        : overrides.last_adjustment,
      next_earliest_ms: overrides.next_earliest_ms ?? now + HOUR / 2,
    };
  }
  if (state === 'paused' && overrides.reason_code === undefined) {
    return {
      ...base,
      reason_values: { card_name: 'codex-b.json', current_priority: 10, last_set_priority: 20 },
    };
  }
  if (state === 'failed' && overrides.reason_code === undefined) {
    return { ...base, reason_values: { card_name: 'codex-a.json', error_code: 'readback_mismatch' } };
  }
  return base;
}

function secondPool(pool) {
  return {
    ...pool,
    id: 'codex:plus',
    plan_type: 'plus',
    plan_label: 'codex · Plus',
    cards: pool.cards.map((card, index) => ({
      ...card,
      auth_index: `plus-${card.auth_index}`,
      name: `plus-${card.name}`,
      display_name: card.display_name ? `plus-${card.display_name}` : undefined,
      tier: card.tier === undefined ? undefined : index + 1,
    })),
  };
}

/**
 * A pool with no usable advice, the only shape "standing by" occurs in (contract 5.1: idle is used
 * only when every pool under the provider has no advice). It reuses the shared no-advice pool so the
 * hold cards and their reasons stay the real projection; the old fixture reused an advised pool,
 * which is why managed-idle never showed the no-advice surface the status bar has to sit on (O-7).
 */
function standbyPool(now) {
  return probeLending('noAdvice', now).pools[0];
}

/**
 * The advice body for one managed state.
 *
 * Two pools under one provider by default: the status bar is a per-provider claim, so both have to
 * read the same state. `poolCount: 1` is for scenarios that only need the OAuth entry.
 */
export function managedOverview(state, { now = Date.now(), poolCount = 2, writeEnabled = true } = {}) {
  const first = {
    ...(state === 'idle' ? standbyPool(now) : probeLending('base', now).pools[0]),
    managed_state: state,
    managed_reason_code: STATE_REASON[state] ?? '',
    managed_eligible: true,
  };
  const pools = poolCount === 1 ? [first] : [first, secondPool(first)];
  return { generated_at_ms: now, pools, unpooled_count: 0, unpooled: [], write_enabled: writeEnabled };
}

export function managedAdjustments(now = Date.now()) {
  return {
    items: [
      {
        id: 2,
        occurred_at_ms: now - HOUR,
        completed_at_ms: now - HOUR + 2_000,
        source: 'auto',
        action: 'write',
        pool_id: 'codex:pro',
        provider: MANAGED_PROVIDER,
        auth_index: 'auth-02',
        name: 'codex-b.json',
        display_name: 'credential-02',
        old_priority: 10,
        new_priority: -10,
        reason: 'a card refilled and the order flipped',
        result: 'success',
        error_code: '',
        batch_id: 'probe-batch-2',
      },
      {
        id: 1,
        occurred_at_ms: now - 3 * HOUR,
        completed_at_ms: now - 3 * HOUR + 2_000,
        source: 'manual',
        action: 'write',
        pool_id: 'codex:pro',
        provider: MANAGED_PROVIDER,
        auth_index: 'auth-01',
        name: 'codex-a.json',
        display_name: 'credential-01',
        old_priority: 0,
        new_priority: 10,
        reason: 'joined, configured first',
        result: 'failure',
        error_code: 'readback_mismatch',
        batch_id: 'probe-batch-1',
      },
      {
        id: 3,
        occurred_at_ms: now - 4 * HOUR,
        completed_at_ms: now - 4 * HOUR + 30_000,
        source: 'auto',
        action: 'write',
        pool_id: 'codex:pro',
        provider: MANAGED_PROVIDER,
        auth_index: 'auth-03',
        name: 'codex-c.json',
        display_name: 'credential-03',
        old_priority: -10,
        new_priority: null,
        reason: 'the write timed out and the read-back did not finish',
        result: 'uncertain',
        error_code: 'unknown',
        batch_id: 'probe-batch-3',
      },
      {
        id: 4,
        occurred_at_ms: now - 5 * HOUR,
        completed_at_ms: now - 5 * HOUR + 2_000,
        source: 'manual',
        action: 'revert',
        pool_id: 'codex:pro',
        provider: MANAGED_PROVIDER,
        auth_index: 'auth-04',
        name: 'codex-d.json',
        display_name: 'credential-04',
        old_priority: 10,
        new_priority: 0,
        reason: 'undone from the revert bar',
        result: 'success',
        error_code: '',
        batch_id: 'probe-batch-4',
      },
    ],
    next_cursor: '',
  };
}

/** A mutable clock so one scenario can change the gateway's answer between reloads. */
export function createManagedClock(state = 'running') {
  return {
    state,
    poolCount: 2,
    writeEnabled: true,
    lendingMode: 'lending',
    settings: { enabled: false, enabled_source: 'web', web_enabled: false, notification_level: 'all' },
    managedOverrides: {},
    saveBodies: [],
    writes: [],
  };
}

/**
 * The managed routes plus the shared OAuth fixtures, in dispatcher order.
 *
 * The lending route is first so the shared table's unmanaged advice never shadows it. `lendingMode`
 * controls the degraded states: `missing` omits the key, `null` sends it empty.
 */
export function managedFixtures(clock) {
  const now = Date.now();
  return [
    [
      (url, method) => method === 'GET' && url.pathname.endsWith('/management/quota'),
      () => {
        const body = {
          summary: { total_credentials: 2, healthy_count: 2, warning_count: 0, exhausted_count: 0, cooldown_count: 0, attention_count: 0 },
          quotas: oauthManagementFixtures.quota,
          total: oauthManagementFixtures.quota.length,
        };
        if (clock.lendingMode === 'lending') body.lending = managedOverview(clock.state, { now, poolCount: clock.poolCount, writeEnabled: clock.writeEnabled });
        if (clock.lendingMode === 'null') body.lending = null;
        return body;
      },
    ],
    [
      (url, method) => method === 'GET' && url.pathname.endsWith('/management/quota/lending/managed'),
      () => ({
        providers: clock.state === 'not_managed'
          ? []
          : [managedStatus(clock.state, now, clock.managedOverrides)],
      }),
    ],
    [
      (url, method) => method === 'GET' && url.pathname.endsWith('/management/quota/lending/adjustments'),
      () => managedAdjustments(now),
    ],
    [
      (url, method) => method === 'GET' && url.pathname.endsWith('/management/quota/lending/settings'),
      () => clock.settings,
    ],
    [
      (url, method) => method === 'PUT' && url.pathname.endsWith('/management/quota/lending/settings'),
      (url, method, request) => {
        const body = JSON.parse(request.postData() ?? '{}');
        clock.saveBodies.push(body);
        // The web value the operator saved is what the switch reflects back; `enabled` stays the
        // effective value, which a deployment force-on can override.
        clock.settings = {
          ...clock.settings,
          ...body,
          web_enabled: body.enabled ?? clock.settings.web_enabled,
        };
        return clock.settings;
      },
    ],
    [
      (url, method) => method === 'POST' && /\/management\/quota\/lending\/managed\/providers\/[^/]+$/.test(url.pathname),
      (url, method, request) => respondJoin(request, now, clock),
    ],
    [
      (url, method) => method === 'POST' && /\/management\/quota\/lending\/managed\/providers\/[^/]+\/pause$/.test(url.pathname),
      () => {
        clock.writes.push('pause');
        return { managed: managedStatus('paused', now) };
      },
    ],
    [
      (url, method) => method === 'POST' && /\/management\/quota\/lending\/managed\/providers\/[^/]+\/resume$/.test(url.pathname),
      () => {
        clock.writes.push('resume');
        return { managed: managedStatus('running', now) };
      },
    ],
    [
      (url, method) => method === 'DELETE' && /\/management\/quota\/lending\/managed\/providers\/[^/]+$/.test(url.pathname),
      () => {
        clock.writes.push('exit');
        return { managed: managedStatus('not_managed', now) };
      },
    ],
    [
      (url, method) => method === 'POST' && url.pathname.endsWith('/management/quota/lending/managed/pause-all'),
      () => {
        clock.writes.push('pause-all');
        return { providers: [managedStatus('paused', now)] };
      },
    ],
    ...oauthManagementFixtures.routes,
  ];
}
