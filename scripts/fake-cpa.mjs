import http from 'node:http';
import { parse as parseYaml, stringify as stringifyYaml } from 'yaml';
import { createCpaLendingFixture } from './acceptance/lending-fixtures.mjs';

// The endpoints the client reads on /v0/management; every other one lives under
// /v8/management only. `/config.yaml` is on both: v0 returns the file as stored
// (read before a write that would convert it) and v8 its v8 rendering. The
// per-family credential lists are the only source of each key's auth index.
const V0_ENDPOINTS = new Set(['/config.yaml', '/openai-compatibility']);
const BOTH_GENERATION_ENDPOINTS = new Set(['/config.yaml']);

function isV0Endpoint(path) {
  return V0_ENDPOINTS.has(path) || /^\/[a-z0-9-]+-api-key$/.test(path);
}

// The settings a v8 credential group may carry for all of its keys.
/**
 * Whether an exclusion list hides an upstream model, by CPA's rule: case-insensitive, with `*`
 * matching any run of characters. Without it the gateway would advertise models a provider has
 * switched off, and a directory read against this fixture would accept them as available.
 */
function isModelExcluded(model, patterns) {
  return (patterns ?? []).some((pattern) => {
    const expression = String(pattern).trim().replace(/[.+?^${}()|[\]\\]/g, '\\$&').replaceAll('*', '.*');
    return new RegExp(`^${expression}$`, 'i').test(model);
  });
}

const GROUP_SHARED_FIELDS = new Set(['base-url', 'priority', 'prefix', 'proxy-url', 'headers', 'models', 'excluded-models', 'disable-cooling', 'request-retry', 'request-scoped-errors']);

// groupEntries renders a flat credential list the way CPA renders a converted
// pre-v8 file: one group per entry, without the runtime auth index.
function groupEntries(family, entries) {
  if (family === 'openai-compatibility') {
    return entries.map(({ 'api-key-entries': keys = [], ...provider }) => ({
      ...provider,
      keys: keys.map(({ 'auth-index': _runtime, ...key }) => key),
    }));
  }
  return entries.map((entry, index) => {
    const group = { name: `${family}-${index + 1}` };
    const key = {};
    for (const [field, value] of Object.entries(entry)) {
      if (field === 'auth-index') continue;
      if (GROUP_SHARED_FIELDS.has(field)) group[field] = value;
      else key[field] = value;
    }
    group.keys = [key];
    return group;
  });
}

// flattenGroups is CPA's reading of written groups: one entry per key. A key
// keeps the auth index of the entry it replaces, since CPA derives the index
// from the key's content.
function flattenGroups(family, groups, previous) {
  const indexOf = (apiKey) => previous.flatMap((entry) => [entry, ...(entry['api-key-entries'] ?? [])])
    .find((entry) => entry['api-key'] === apiKey)?.['auth-index'] ?? `${family}-${apiKey}`;
  if (family === 'openai-compatibility') {
    return (groups ?? []).map(({ keys = [], ...provider }) => ({
      ...provider,
      'api-key-entries': keys.map((key) => ({ ...key, 'auth-index': indexOf(key['api-key']) })),
    }));
  }
  return (groups ?? []).flatMap((group) => (group.keys ?? []).map((key) => {
    const entry = {};
    for (const [field, value] of Object.entries(group)) {
      if (field !== 'name' && field !== 'keys') entry[field] = value;
    }
    return { ...entry, ...key, 'auth-index': indexOf(key['api-key']) };
  }));
}

export const FAKE_CPA_MANAGEMENT_KEY = 'omc-e2e-management-key';
export const FAKE_PROVIDER_SECRET = 'omc-e2e-provider-secret';
// FAKE_SECOND_PROVIDER_SECRET belongs to the second codex entry. Providers are
// addressed positionally and a toggle writes the family's whole list, so a
// fixture with one entry cannot express a concurrent toggle of two rows - which
// is the case where one write can discard another.
export const FAKE_SECOND_PROVIDER_SECRET = 'omc-e2e-provider-secret-second';
export const FAKE_ACCOUNT_SECRET = 'omc-e2e-account-secret';
export const FAKE_CLIENT_SECRET = 'omc-e2e-client-secret';

/**
 * The inline artwork the `iflow-auth` fixture plugin publishes for its OAuth provider.
 *
 * Exported because the acceptance flows assert that a plugin-owned provider draws *this*
 * mark: "an <img> loaded" would also pass for a catalog mark, a neighbouring plugin's
 * logo, or the console's own fallback, none of which is the claim being made.
 */
export const FAKE_PLUGIN_LOGO_DATA_URL = 'data:image/svg+xml,%3Csvg xmlns=\'http://www.w3.org/2000/svg\' viewBox=\'0 0 24 24\'%3E%3Crect width=\'24\' height=\'24\' rx=\'6\' fill=\'%234F46E5\'/%3E%3Ctext x=\'12\' y=\'16\' font-size=\'9\' font-family=\'monospace\' fill=\'white\' text-anchor=\'middle\'%3EiF%3C/text%3E%3C/svg%3E';

function json(response, status, body, headers = {}) {
  response.writeHead(status, { 'Content-Type': 'application/json', 'X-CPA-Version': '8.0.2-e2e', ...headers });
  response.end(JSON.stringify(body));
}

// The quota payloads the `ollama-quota` plugin emits (implementation plan §6.1).
// The three providers differ in shape on purpose: Ollama is a USD balance beside
// 5h/7d windows, Command Code a plan plus a credits balance plus the same
// windows, and OpenCode Go windows only. Inventing a summary or subscription for
// OpenCode Go would let a front-end slot pass while rendering a value the
// upstream never sends. Reset times stay relative to the read, as every other
// fixture does, so a window is never already expired when a suite runs.
//
// `balanceOnly` is the Ollama credential that carries an api_key and no cookie:
// the plugin knows the USD balance but cannot read the windows, so the payload
// must omit `groups` rather than send empty ones. `missing` drops the optional
// halves of the other two shapes (Command Code's subscription/summary, OpenCode
// Go's rolling and monthly buckets) so the console can be checked for rendering
// absence instead of inventing a plan, a balance or a zero window.
function pluginQuotaPayload(type, { stale = false, staleReadAtMS, balanceOnly = false, missing = false } = {}) {
  const now = Date.now();
  const readAt = new Date(stale && staleReadAtMS ? staleReadAtMS : now).toISOString();
  // A stale answer is a 200 carrying the plugin's last successful reading: the
  // summary label and every bucket description say so, the read time is the
  // earlier one, and the reason rides in the description the client projects
  // into the window note. The figures themselves stay the real reading - a
  // stale payload that zeroed them would let a cached reading pass as a fresh
  // one with no quota left.
  const bucketNote = stale ? ' · upstream timeout' : '';
  const bucket = (window, remainingFraction, resetAfterMS, label, note = '') => ({
    window,
    remainingFraction,
    resetTime: new Date(now + resetAfterMS).toISOString(),
    description: stale
      ? `${label} · stale · last read at ${readAt}${note ? ` · ${note}` : ''}${bucketNote}`
      : `${label} · read at ${readAt}${note ? ` · ${note}` : ''}`,
  });
  const summary = (metric) => [{ ...metric, label: stale ? `${metric.label} · stale` : metric.label }];
  switch (type) {
    case 'ollama': {
      const payload = {
        subscription: { plan: '' },
        summary: summary({ key: 'balance', label: 'Balance', value: balanceOnly ? 8.75 : 12.34, format: 'currency', currency: 'USD' }),
      };
      if (!balanceOnly && !missing) {
        payload.groups = [{ displayName: 'Ollama', buckets: [
          bucket('5h', 0.6, 5 * 3600000, '5-hour session'),
          bucket('7d', 0.8, 7 * 86400000, 'Weekly'),
        ] }];
      }
      return payload;
    }
    case 'openai-compatible-command code': {
      const groups = [{ displayName: 'Command Code', buckets: [
        bucket('5h', 0.8, 5 * 3600000, '5-hour session'),
        bucket('7d', 0.55, 7 * 86400000, 'Weekly'),
      ] }];
      if (missing) return { groups };
      return {
        subscription: { plan: 'Pro' },
        summary: summary({ key: 'balance', label: 'Balance', value: 321, format: 'number', unit: 'credits' }),
        groups,
      };
    }
    case 'openai-compatible-opencode': {
      if (missing) {
        // C-06: the weekly bucket arrives without remainingFraction. Dropping the
        // field (rather than sending 0) proves the console renders `--` instead
        // of turning an absent figure into an empty tank.
        const withoutFraction = bucket('weekly', 0.42, 7 * 86400000, 'Weekly');
        delete withoutFraction.remainingFraction;
        return { groups: [{ displayName: 'OpenCode Go', buckets: [withoutFraction] }] };
      }
      const buckets = [
        bucket('rolling', 0.0, 3600000, 'Rolling', 'upstream reports this window rate limited'),
        bucket('weekly', 0.42, 7 * 86400000, 'Weekly'),
        bucket('monthly', 0.21, 30 * 86400000, 'Monthly'),
      ];
      return { groups: [{ displayName: 'OpenCode Go', buckets }] };
    }
    default:
      return null;
  }
}

export function createFakeCpaServer({
  managementKey = FAKE_CPA_MANAGEMENT_KEY,
  // Old gateways (before v8.0.25) never report `quota_plugin_id`, so the client
  // has to resolve the plugin through `GET /credentials/quota/providers`. The
  // fixture can emulate one for the whole server, and a single credentials read
  // can override it with `?legacy_host=0|1`. The in-process acceptance scenario
  // flips the live server between generations through `fixture.setLegacyHost`.
  legacyHost = ['1', 'true'].includes(String(process.env.FAKE_CPA_LEGACY_HOST ?? '').toLowerCase()),
  // What the quota plugin answers next: a fresh reading (`ok`), its cached 200
  // with stale markers (`stale`), or an upstream failure with no cache
  // (`rate-limit` / `upstream-error`). The scenario switches modes through
  // `fixture.setQuotaMode`; the default keeps every other suite on fresh data.
  quotaMode = 'ok',
  // A named lending-fixtures.mjs scene, or null for the default credential set.
  // omitBaseCredentials keeps the hero environment to the two cards the operator
  // is meant to see instead of mixing them with the general-purpose codex seats.
  lendingFixture = null,
  omitBaseCredentials = false,
  // Put the F-SECRET fake tokens in every scene card, so a suite can prove no
  // response carries them. Off by default: a scene's file is metadata elsewhere.
  lendingSecret = false,
  // Keep the server to the lending scene alone: no base seats and no plugin
  // credentials. The experience environment uses this so the two cards are the page.
  lendingOnly = false,
} = {}) {
  const requests = [];
  let legacyHostEnabled = legacyHost;
  let pluginQuotaMode = quotaMode;
  // Readings are taken from this clock. Scenes seed their reset instants at it,
  // so advancing the clock is what makes a window refill, the same way wall time
  // would. Both fields default to no offset: an untouched fixture answers at real
  // time.
  let clockOffsetMS = 0;
  let clockFixedMS = null;
  const nowMS = () => (clockFixedMS == null ? Date.now() + clockOffsetMS : clockFixedMS);
  const baseAuthFiles = [
    {
      id: 'auth-e2e-1', auth_index: 'auth-index-e2e-1', name: 'fixture-auth.json', type: 'codex', provider: 'codex',
      label: 'Primary fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      email: 'owner@example.test', account_type: 'oauth', account: FAKE_ACCOUNT_SECRET,
      id_token: { chatgpt_account_id: 'chatgpt-e2e-account', chatgpt_subscription_active_until: Math.floor((Date.now() - 3 * 86400000) / 1000), plan_type: 'pro' },
      success: 12, failed: 1, recent_requests: [{ time: '2026-09-01T12:00:00Z', success: 12, failed: 1 }],
      models: [{ id: 'gpt-e2e', display_name: 'GPT E2E' }], priority: 1, weight: 1, note: 'deterministic fixture',
      prefix: 'team-a', proxy_url: '', disable_cooling: false, websockets: true, using_api: false, excluded_models: [],
    },
    {
      id: 'auth-e2e-2', auth_index: 'auth-index-e2e-2', name: 'claude-fixture.json', type: 'claude', provider: 'claude',
      label: 'Claude fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      success: 8, failed: 0, models: [{ id: 'claude-3-5-sonnet', display_name: 'Claude 3.5 Sonnet' }], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-3', auth_index: 'auth-index-e2e-3', name: 'antigravity-fixture.json', type: 'antigravity', provider: 'antigravity',
      project_id: 'e2e-project', label: 'Antigravity fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      success: 5, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-4', auth_index: 'auth-index-e2e-4', name: 'kimi-fixture.json', type: 'kimi', provider: 'kimi',
      label: 'Kimi fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      success: 3, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-5', auth_index: 'auth-index-e2e-5', name: 'xai-fixture.json', type: 'xai', provider: 'xai',
      label: 'xAI fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      success: 2, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-virtual', auth_index: 'auth-index-e2e-virtual', name: 'virtual-runtime.json', type: 'codex', provider: 'codex',
      label: 'Virtual fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: true,
      success: 0, failed: 0, models: [], priority: 0, weight: 1,
    },
    // A second codex credential whose live subscription read this fixture refuses, so
    // the quota card's unverified-snapshot rendering is reached by an ordinary run
    // rather than only when a real provider read happens to fail. Its id_token window
    // is deliberately in the past, which is the state the report described.
    {
      id: 'auth-e2e-8', auth_index: 'auth-index-e2e-8', name: 'codex-snapshot-only.json', type: 'codex', provider: 'codex',
      label: 'Snapshot-only fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      email: 'snapshot@example.test', account_type: 'oauth',
      id_token: { chatgpt_account_id: 'chatgpt-e2e-snapshot', chatgpt_subscription_active_until: Math.floor((Date.now() - 3 * 86400000) / 1000), plan_type: 'plus' },
      success: 1, failed: 0, models: [{ id: 'gpt-e2e', display_name: 'GPT E2E' }], priority: 1, weight: 1,
    },
    // One credential per brand-mark path the provider filters have to draw: a
    // built-in the console's catalog carries (Devin), and one owned by a plugin
    // (the `iflow-auth` fixture below), which draws the plugin's own logo.
    {
      id: 'auth-e2e-6', auth_index: 'auth-index-e2e-6', name: 'devin-fixture.json', type: 'devin', provider: 'devin',
      label: 'Devin fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      email: 'devin-fixture@example.test', account_type: 'oauth',
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-7', auth_index: 'auth-index-e2e-7', name: 'iflow-fixture.json', type: 'iflow', provider: 'iflow',
      label: 'iFlow fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      account_type: 'oauth', success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-duplicate-a', auth_index: 'duplicate-index', name: 'duplicate-provider-a.json',
      type: 'mystery-provider', provider: 'mystery-provider', label: 'Duplicate index A', status: 'ok',
      disabled: false, unavailable: false, runtime_only: false, success: 0, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-duplicate-b', auth_index: 'duplicate-index', name: 'duplicate-provider-b.json',
      type: 'mystery-provider', provider: 'mystery-provider', label: 'Duplicate index B', status: 'ok',
      disabled: false, unavailable: false, runtime_only: false, success: 0, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-no-index', name: 'runtime-no-index.json', type: 'mystery-provider', provider: 'mystery-provider',
      label: 'Runtime without index', status: 'ok', disabled: false, unavailable: false, runtime_only: true,
      success: 0, failed: 0, models: [], priority: 0, weight: 1,
    },
  ];
  // The disk credentials the quota plugin claims, plus the shapes the acceptance
  // cases need. Their `type` strings are the plugin's supported-provider keys
  // verbatim, interior spaces included: CPA only lower-cases and trims, so a
  // "normalized" spelling would no longer match and the credential would lose its
  // quota card. The two compatible families carry a base_url because that is what
  // CPA stores for an endpoint-backed file.
  //
  // They are one switchable set because an unrelated acceptance scenario counts
  // the default twelve credentials; these extra rows push its page-one records
  // (runtime-no-index, xai) out of view. `setPluginQuotaCredentials(false)` keeps
  // the old list for those scenarios, and the quota scenario turns it back on.
  const pluginQuotaAuthFiles = [
    {
      id: 'auth-e2e-ollama', auth_index: 'auth-index-e2e-ollama', name: 'ollama-fixture.json', type: 'ollama', provider: 'ollama',
      label: 'Ollama fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      supports_quota: true, quota_provider: 'ollama', quota_plugin_id: 'ollama-quota',
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-command-code', auth_index: 'auth-index-e2e-command-code', name: 'command-code-fixture.json',
      type: 'openai-compatible-command code', provider: 'openai-compatible-command code',
      base_url: 'https://commandcode.example.test/v1',
      label: 'Command Code fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      supports_quota: true, quota_provider: 'openai-compatible-command code', quota_plugin_id: 'ollama-quota',
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-opencode', auth_index: 'auth-index-e2e-opencode', name: 'opencode-go-fixture.json',
      type: 'openai-compatible-opencode', provider: 'openai-compatible-opencode',
      base_url: 'https://opencode.example.test/v1',
      label: 'OpenCode Go fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      supports_quota: true, quota_provider: 'openai-compatible-opencode', quota_plugin_id: 'ollama-quota',
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    // An Ollama credential the plugin can answer with a balance but not with
    // windows (the api_key form has no cookie to read the usage page).
    {
      id: 'auth-e2e-ollama-key', auth_index: 'auth-index-e2e-ollama-key', name: 'ollama-key-fixture.json',
      type: 'ollama', provider: 'ollama',
      label: 'Ollama API key fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      supports_quota: true, quota_provider: 'ollama', quota_plugin_id: 'ollama-quota',
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    // Two credentials the plugin answers with a failure for every read: one
    // rate-limited (429 with Retry-After) and one upstream failure (502). They
    // start without a snapshot so the no-cache UI can be reached without first
    // erasing a successful reading.
    {
      id: 'auth-e2e-rate-limited', auth_index: 'auth-index-e2e-rate-limited', name: 'ollama-rate-limited.json',
      type: 'ollama', provider: 'ollama',
      label: 'Rate limited fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      supports_quota: true, quota_provider: 'ollama', quota_plugin_id: 'ollama-quota',
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    {
      id: 'auth-e2e-upstream-error', auth_index: 'auth-index-e2e-upstream-error', name: 'command-code-upstream-error.json',
      type: 'openai-compatible-command code', provider: 'openai-compatible-command code',
      base_url: 'https://commandcode.example.test/v1',
      label: 'Upstream error fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      supports_quota: true, quota_provider: 'openai-compatible-command code', quota_plugin_id: 'ollama-quota',
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    // A credential whose provider no enabled plugin claims. It must fail
    // resolution without a plugin POST rather than borrow another plugin.
    {
      id: 'auth-e2e-unmatched', auth_index: 'auth-index-e2e-unmatched', name: 'unmatched-provider.json',
      type: 'openai-compatible-unmatched', provider: 'openai-compatible-unmatched',
      label: 'Unmatched provider fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      supports_quota: true, quota_provider: 'openai-compatible-unmatched',
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
    // A Meta credential for the auto-refresh exclusion. It has no quota plugin;
    // the scheduler must leave it to the manual path even when its snapshot is
    // past the reset interval.
    {
      id: 'auth-e2e-meta', auth_index: 'auth-index-e2e-meta', name: 'meta-fixture.json', type: 'meta', provider: 'meta',
      label: 'Meta fixture', status: 'ok', disabled: false, unavailable: false, runtime_only: false,
      success: 1, failed: 0, models: [], priority: 1, weight: 1,
    },
  ];
  let pluginQuotaCredentialsEnabled = !lendingOnly;
  // Credentials the quota scheduler must not pick up. A suite that runs the real
  // auto-refresh loop uses this to keep a deliberately failing credential out of
  // the round, where its 429 would park the whole provider for the fixture's
  // Retry-After and race the reads the suite is asserting on.
  const disabledCredentialIndexes = new Set();
  // The lending scenes are credential sets of their own: a scenario that swaps
  // from one to another must not leave the previous scene's seats behind.
  let activeLending = lendingFixture ? createCpaLendingFixture(lendingFixture, { seedMS: nowMS(), secret: lendingSecret }) : null;
  let syncedLendingIDs = new Set();
  let authFiles = JSON.parse(JSON.stringify((omitBaseCredentials || lendingOnly) ? [] : baseAuthFiles));
  const syncPluginQuotaCredentials = () => {
    const quotaIDs = new Set(pluginQuotaAuthFiles.map((file) => file.id));
    authFiles = authFiles.filter((file) => !quotaIDs.has(file.id));
    if (pluginQuotaCredentialsEnabled) {
      authFiles.push(...JSON.parse(JSON.stringify(pluginQuotaAuthFiles)));
    }
    authFiles = authFiles.filter((file) => !syncedLendingIDs.has(file.id));
    syncedLendingIDs = new Set(activeLending ? activeLending.authFiles.map((file) => file.id) : []);
    if (activeLending) authFiles.push(...JSON.parse(JSON.stringify(activeLending.authFiles)));
    for (const file of authFiles) {
      if (disabledCredentialIndexes.has(file.auth_index)) file.disabled = true;
    }
  };
  syncPluginQuotaCredentials();

  // ---------------------------------------------------------------------------
  // Verification controls for the lending writes.
  //
  // A real gateway can fail a write, answer slowly, accept a write it drops on
  // restart, or move a window while nobody is looking. Exercising a batch write,
  // its snapshot and undo, and a managed loop against this fixture alone needs
  // each of those to be reachable on purpose, so they are controls rather than
  // scenes. None of them changes an untouched server: the clock starts at real
  // time and the rule list starts empty.
  // ---------------------------------------------------------------------------

  // One ordered rule list: the first rule whose match fits and that still has
  // attempts left answers the write. An exhausted rule drops out; `times: 0`
  // keeps a rule answering until it is cleared, which is how a suite holds the
  // write path open long enough for the console's own write-busy timeout.
  const writeRules = [];
  let writeCounter = 0;
  // The priority a card carried when the scene was seeded. A write marked
  // volatile is forgotten on restart, which is the "readback agreed, restart went
  // back" case a disk failure produces.
  let initialPriorities = new Map();
  const volatileWriteNames = new Set();
  const controlWrites = [];
  const heldWrites = new Set();
  // Read rules answer the credential-list read that follows a write: a gateway
  // that loses the card or the connection after accepting a write makes the write
  // "unknown", not "failed". `nth` is the first read after the most recent write
  // and `times` covers that many consecutive reads, so a rule can spoil the
  // readback once or twice and then let it through.
  const readRules = [];
  let hasWritten = false;
  let readsSinceWrite = 0;

  const delay = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));

  const captureInitialPriorities = () => {
    for (const file of authFiles) {
      if (initialPriorities.has(file.name)) continue;
      initialPriorities.set(file.name, {
        has: Object.prototype.hasOwnProperty.call(file, 'priority'),
        value: file.priority,
      });
    }
  };
  captureInitialPriorities();

  const matchWriteRule = (payload, target, index) => {
    for (const rule of writeRules) {
      if (rule.times !== 0 && (rule.remaining ?? 1) <= 0) continue;
      if (rule.nth != null && rule.nth !== index) continue;
      if (rule.name != null && rule.name !== payload.name) continue;
      if (rule.provider != null && ![target?.type, target?.provider].includes(rule.provider)) continue;
      if (rule.runtimeOnly != null && Boolean(target?.runtime_only) !== rule.runtimeOnly) continue;
      if (rule.fields && !rule.fields.every((field) => Object.prototype.hasOwnProperty.call(payload, field))) continue;
      if (rule.times !== 0) rule.remaining = (rule.remaining ?? rule.times ?? 1) - 1;
      return rule;
    }
    return null;
  };

  const matchReadRule = (index) => {
    for (const rule of readRules) {
      if (rule.after === 'write' && !hasWritten) continue;
      if (rule.times !== 0 && (rule.remaining ?? 1) <= 0) continue;
      if (rule.nth != null && index < rule.nth) continue;
      if (rule.times !== 0) rule.remaining = (rule.remaining ?? rule.times ?? 1) - 1;
      return rule;
    }
    return null;
  };

  const restoreAfterRestart = () => {
    const restored = [];
    for (const file of authFiles) {
      if (!file.runtime_only && !volatileWriteNames.has(file.name)) continue;
      const initial = initialPriorities.get(file.name);
      if (!initial) continue;
      if (initial.has) file.priority = initial.value;
      else delete file.priority;
      restored.push(file.name);
    }
    volatileWriteNames.clear();
    // A restart abandons requests the gateway never answered.
    for (const response of heldWrites) {
      try { response.destroy(); } catch { /* the client may already be gone */ }
    }
    heldWrites.clear();
    return restored;
  };

  const applyWriteFields = (target, payload, rule) => {
    if (!target || rule?.skipApply === true) return;
    if (payload.priority !== undefined) target.priority = payload.priority;
    if (payload.weight !== undefined) target.weight = payload.weight;
    if (payload.note !== undefined) target.note = payload.note;
    if (payload.prefix !== undefined) target.prefix = payload.prefix;
    if (payload.proxy_url !== undefined) target.proxy_url = payload.proxy_url;
    if (payload.disable_cooling !== undefined) target.disable_cooling = payload.disable_cooling;
    if (payload.websockets !== undefined) target.websockets = payload.websockets;
    if (payload.using_api !== undefined) target.using_api = payload.using_api;
    if (payload.excluded_models !== undefined) target.excluded_models = payload.excluded_models;
    if (payload.expired !== undefined) target.expired = payload.expired;
    // CPA removes the retry override on null rather than storing it.
    if (payload.request_retry === null) delete target.request_retry;
    else if (payload.request_retry !== undefined) target.request_retry = payload.request_retry;
    if (payload.request_scoped_errors !== undefined) target.request_scoped_errors = payload.request_scoped_errors;
    if (payload.model_aliases !== undefined) target.model_aliases = payload.model_aliases;
    if (rule?.volatile) volatileWriteNames.add(target.name);
  };

  let oauthModelAliases = {
    codex: [{ name: 'gpt-e2e', alias: 'gpt-e2e-preview', fork: true, 'force-mapping': false, 'display-name': 'GPT E2E Preview' }],
    claude: [{ name: 'claude-3-5-sonnet', alias: 'sonnet-latest' }],
  };
  // The stored spelling keeps its case, as a hand-edited file would; CPA applies
  // the rules lower-cased.
  let oauthExcludedModels = {
    codex: ['GPT-E2E-Legacy', 'gpt-e2e-old-*'],
  };
  // The static catalog CPA serves per OAuth channel. A channel absent here has
  // none, which CPA answers with 400.
  const CHANNEL_MODEL_DEFINITIONS = {
    codex: [
      { id: 'gpt-e2e', display_name: 'GPT E2E' },
      { id: 'gpt-e2e-legacy', display_name: 'GPT E2E Legacy' },
      { id: 'gpt-e2e-old-1', display_name: 'GPT E2E Old 1' },
      { id: 'gpt-e2e-old-2', display_name: 'GPT E2E Old 2' },
    ],
    claude: [
      { id: 'claude-3-5-sonnet', display_name: 'Claude 3.5 Sonnet' },
      { id: 'claude-3-5-haiku', display_name: 'Claude 3.5 Haiku' },
    ],
  };

  // The codex API-key list is stateful for the same reason authFiles is: the
  // provider enable/disable flow writes it and then re-reads it, so a fixture
  // that acknowledged the write without storing it could not tell a working
  // toggle from a lost one.
  const initialCodexProviders = [
    { 'api-key': FAKE_PROVIDER_SECRET, 'auth-index': 'codex-e2e', 'base-url': 'https://provider.example.test', models: [{ name: 'gpt-e2e', alias: 'gpt-e2e' }] },
    { 'api-key': FAKE_SECOND_PROVIDER_SECRET, 'auth-index': 'codex-e2e-second', 'base-url': 'https://provider-second.example.test', models: [{ name: 'gpt-e2e-second', alias: 'gpt-e2e-second' }] },
  ];
  let codexProviders = JSON.parse(JSON.stringify(initialCodexProviders));

  // The Meta Muse credential list is served so the console's family wiring is
  // observable in the browser: a family that reaches the API but not the page
  // renders as a row without its protocol label. It is stateful for the same
  // reason codex is - an acknowledged write that is not stored cannot be told
  // apart from a lost one.
  const initialMetaProviders = [
    { 'api-key': FAKE_PROVIDER_SECRET, 'auth-index': 'meta-e2e', 'base-url': 'https://api.meta.ai/v1' },
  ];
  let metaProviders = JSON.parse(JSON.stringify(initialMetaProviders));
  // The xAI list is served for the same reason, and it carries a setting the
  // console does not model (`websockets`): an edit made through the console
  // rewrites the whole list, and the stored copy is what shows that setting
  // survived it.
  const initialXAIProviders = [
    { 'api-key': FAKE_PROVIDER_SECRET, 'auth-index': 'xai-e2e', 'base-url': 'https://api.x.ai/v1', websockets: true },
  ];
  let xaiProviders = JSON.parse(JSON.stringify(initialXAIProviders));
  // The families the fixture keeps no credentials for answer an empty list, and
  // a write to one is stored like any other.
  const otherProviders = { claude: [], gemini: [], vertex: [], interactions: [], 'openai-compatibility': [] };
  const providerLists = {
    codex: { get: () => codexProviders, set: (list) => { codexProviders = list; } },
    meta: { get: () => metaProviders, set: (list) => { metaProviders = list; } },
    xai: { get: () => xaiProviders, set: (list) => { xaiProviders = list; } },
    ...Object.fromEntries(Object.keys(otherProviders).map((family) => [family, {
      get: () => otherProviders[family],
      set: (list) => { otherProviders[family] = list; },
    }])),
  };

  // The configuration is one v8 document, stateful for the same reason authFiles
  // is: the key-management page and the configuration page write single settings
  // and read the whole document back, so a fixture that acknowledged writes
  // without storing them would let a lost or misplaced setting pass unnoticed.
  // The writes follow CPA's v8 semantics: PATCH merges objects and replaces lists
  // and scalars, PUT replaces a path, DELETE removes one, and a legacy field name
  // is refused.
  let configDoc = {
    server: { host: '127.0.0.1', port: 8317 },
    observability: { logs: { debug: false, 'logging-to-file': true, 'request-log': true } },
    access: { 'api-keys': [FAKE_CLIENT_SECRET] },
    client: { codex: { 'optimize-multi-agent-v2': true } },
    upstream: { codex: { 'orphan-delegation-compatibility': true }, claude: { 'tool-search': false } },
    plugins: { enabled: true, dir: 'plugins' },
    'config-version': 8,
  };
  const V8_ROOTS = new Set(['server', 'management', 'access', 'credentials', 'routing', 'requests', 'oauth', 'multimedia', 'observability', 'plugins', 'quota-exceeded', 'api-keys', 'config-version', 'client', 'upstream']);
  const legacyRootIn = (document) => Object.keys(document ?? {}).find((key) => !V8_ROOTS.has(key));
  const isPlainObject = (value) => value !== null && typeof value === 'object' && !Array.isArray(value);
  const CODEX_BEHAVIOR_ALIASES = [
    { key: 'optimize-multi-agent-v2', root: 'client' },
    { key: 'orphan-delegation-compatibility', root: 'upstream' },
  ];
  // Normalize the submitted root before merging, so historical alias writes
  // override a previously stored canonical value, as CPA v8.0.16 does.
  const normalizeCodexBehavior = (document) => {
    const historical = document.oauth?.providers?.codex;
    if (historical !== null && !isPlainObject(historical)) return;
    for (const { key, root } of CODEX_BEHAVIOR_ALIASES) {
      if (historical !== null && !Object.hasOwn(historical, key)) continue;
      if (!isPlainObject(document[root])) document[root] = {};
      if (!isPlainObject(document[root].codex)) document[root].codex = {};
      if (!Object.hasOwn(document[root].codex, key)) document[root].codex[key] = historical === null ? null : historical[key];
      if (historical !== null) delete historical[key];
    }
    if (historical === null) delete document.oauth.providers.codex;
  };
  const syncOAuthExcludedModelsConfig = () => {
    if (!isPlainObject(configDoc.oauth)) configDoc.oauth = {};
    configDoc.oauth['excluded-models'] = structuredClone(oauthExcludedModels);
  };
  syncOAuthExcludedModelsConfig();
  const mergeConfig = (target, patch) => {
    for (const [key, value] of Object.entries(patch)) {
      if (isPlainObject(value) && isPlainObject(target[key])) mergeConfig(target[key], value);
      else target[key] = structuredClone(value);
    }
  };
  const configPathOf = (path) => {
    const parts = path.slice('/config/'.length).split('/').map(decodeURIComponent);
    const alias = CODEX_BEHAVIOR_ALIASES.find(({ key }) => parts.join('.') === `oauth.providers.codex.${key}`);
    return alias ? [alias.root, 'codex', alias.key] : parts;
  };
  const renderConfigYaml = () => stringifyYaml(configDoc);

  // Added only by the acceptance case that proves CPA's `quota_plugin_id` wins:
  // this plugin claims the same provider as `ollama-quota`, so a client that
  // resolved by provider alone could address the wrong plugin.
  const decoyQuotaPlugin = {
    id: 'decoy-quota',
    path: 'plugins/decoy-quota.so',
    configured: true,
    registered: true,
    enabled: true,
    supports_oauth: false,
    oauth_provider: '',
    supports_quota: true,
    quota_provider: 'openai-compatible-command code',
    supported_providers: ['openai-compatible-command code'],
    logo: '',
    config_fields: [],
    menus: [],
    metadata: { name: 'Decoy Quota', version: '0.3.0', author: 'fixture', github_repository: '', logo: '', config_fields: [] },
  };
  const plugins = new Map([
    ['fixture-logger', {
      id: 'fixture-logger',
      path: 'plugins/fixture-logger.so',
      configured: true,
      registered: true,
      enabled: true,
      supports_oauth: false,
      oauth_provider: '',
      supports_quota: false,
      logo: '',
      config_fields: [
        { name: 'level', type: 'enum', enum_values: ['debug', 'info', 'warn'], description: 'Minimum level written to the log.' },
        { name: 'sample-rate', type: 'number', enum_values: [], description: 'Share of requests logged.' },
        { name: 'redact-headers', type: 'array', enum_values: [], description: 'Header names removed before logging.' },
        { name: 'include-body', type: 'boolean', enum_values: [], description: 'Log request bodies.' },
      ],
      menus: [{ path: '/v0/resource/plugins/fixture-logger/console', menu: 'Logger Console', description: 'Recent requests the logger kept.' }],
      metadata: { name: 'Request Logger Plugin', version: '1.0.0', author: 'router-for-me', github_repository: 'router-for-me/fixture-logger', logo: '', config_fields: [] },
    }],
    ['iflow-auth', {
      id: 'iflow-auth',
      path: 'plugins/iflow-auth.so',
      configured: true,
      registered: true,
      enabled: true,
      supports_oauth: true,
      oauth_provider: 'iflow',
      supports_quota: false,
      logo: FAKE_PLUGIN_LOGO_DATA_URL,
      config_fields: [],
      menus: [],
      metadata: { name: 'iFlow Alliance Auth', version: '1.0.0', author: 'router-for-me', github_repository: '', logo: FAKE_PLUGIN_LOGO_DATA_URL, config_fields: [] },
    }],
    // The plugin the three quota credentials above route through. It advertises
    // the raw provider keys verbatim; `supported_providers` is what a host older
    // than v8.0.25 needs, because such a host never reports `quota_plugin_id`.
    ['ollama-quota', {
      id: 'ollama-quota',
      path: 'plugins/ollama-quota.so',
      configured: true,
      registered: true,
      enabled: true,
      supports_oauth: false,
      oauth_provider: '',
      supports_quota: true,
      quota_provider: 'ollama',
      supported_providers: ['ollama', 'openai-compatible-command code', 'openai-compatible-opencode'],
      logo: '',
      config_fields: [],
      menus: [],
      metadata: { name: 'Ollama Quota', version: '0.3.0', author: 'router-for-me', github_repository: 'router-for-me/ollama-quota', logo: '', config_fields: [] },
    }],
  ]);
  const pluginConfigs = new Map([
    ['fixture-logger', { enabled: true, level: 'info', 'sample-rate': 1, 'redact-headers': ['authorization'], 'include-body': false }],
    ['iflow-auth', { enabled: true }],
    ['ollama-quota', { enabled: true }],
  ]);
  // applyPluginConfig stores `plugins.configs.<id>` and what the plugin host
  // derives from it.
  const applyPluginConfig = (id, config) => {
    pluginConfigs.set(id, config);
    const plugin = plugins.get(id);
    if (plugin) {
      plugin.configured = true;
      if (typeof config.enabled === 'boolean') plugin.enabled = config.enabled;
    }
  };
  const storePlugins = [
    {
      store_id: 'official/fixture-limiter', source_id: 'official', source_name: 'official', source_url: 'https://registry.fake-cpa.local/plugins.json',
      id: 'fixture-limiter', name: 'Rate Limiter', description: 'In-memory client token-bucket rate limiter',
      author: 'router-for-me', version: '1.2.0', repository: 'router-for-me/fixture-limiter', install_type: 'github_release',
      auth_required: false, auth_configured: false, platforms: [{ goos: 'linux', goarch: 'amd64' }],
      logo: FAKE_PLUGIN_LOGO_DATA_URL, homepage: 'https://limiter.fake-cpa.local', license: 'MIT', tags: ['network', 'limits'],
    },
    {
      store_id: 'official/fixture-logger', source_id: 'official', source_name: 'official', source_url: 'https://registry.fake-cpa.local/plugins.json',
      id: 'fixture-logger', name: 'Request Logger Plugin', description: 'Audits and logs request metadata to internal store',
      author: 'router-for-me', version: '1.1.0', repository: 'router-for-me/fixture-logger', install_type: 'github_release',
      auth_required: false, auth_configured: false, platforms: [], logo: '', homepage: '', license: 'MIT', tags: ['logging'],
    },
    {
      store_id: 'source-community/fixture-mirror', source_id: 'source-community', source_name: 'community.fake-cpa.local', source_url: 'https://community.fake-cpa.local/registry.json',
      id: 'fixture-mirror', name: 'Community Mirror', description: 'A plugin from a third-party registry',
      author: 'someone', version: '0.3.0', repository: 'someone/fixture-mirror', install_type: 'direct',
      auth_required: true, auth_configured: false, platforms: [], logo: '', homepage: '', license: '', tags: [],
    },
  ];

  const server = http.createServer(async (request, response) => {
    const url = new URL(request.url, 'http://fake-cpa.local');
    const chunks = [];
    for await (const chunk of request) chunks.push(chunk);
    requests.push({ method: request.method, path: url.pathname, query: url.search, body: Buffer.concat(chunks).toString('utf8') });

    // Gateway reads use the live client-key list, not the management credential.
    // Project only model identities; provider configuration contains secrets.
    if (url.pathname === '/v1/models') {
      const clientKeys = configDoc.access?.['api-keys'] ?? [];
      if (!clientKeys.some((key) => typeof key === 'string' && key.trim() && request.headers.authorization === `Bearer ${key}`)) {
        json(response, 401, { error: 'unauthorized' });
        return;
      }
      if (request.method !== 'GET') {
        json(response, 405, { error: 'method not allowed' }, { Allow: 'GET' });
        return;
      }
      const modelIds = new Set();
      for (const credential of authFiles) {
        if (credential.disabled || credential.unavailable) continue;
        for (const model of credential.models ?? []) {
          if (isModelExcluded(model.id, credential.excluded_models) || isModelExcluded(model.id, oauthExcludedModels[credential.provider])) continue;
          const aliases = (oauthModelAliases[credential.provider] ?? []).filter((alias) => alias.name === model.id);
          if (aliases.length === 0 || aliases.some((alias) => alias.fork)) modelIds.add(model.id);
          for (const alias of aliases) modelIds.add(alias.alias);
        }
      }
      for (const list of Object.values(providerLists)) {
        for (const provider of list.get()) {
          if (provider.disabled) continue;
          for (const model of provider.models ?? []) {
            if (isModelExcluded(model.name, provider['excluded-models'])) continue;
            const identity = model.alias || model.name;
            modelIds.add(provider.prefix ? `${provider.prefix}/${identity}` : identity);
          }
        }
      }
      json(response, 200, { object: 'list', data: [...modelIds].filter(Boolean).sort().map((id) => ({ id, object: 'model', owned_by: 'fixture' })) });
      return;
    }

    // A plugin's own page and its assets: CPA serves these without the management key,
    // and the page reaches its plugin through absolute paths from CPA's root.
    if (request.method === 'GET' && url.pathname === '/v0/resource/plugins/fixture-logger/console') {
      response.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      response.end([
        '<!doctype html><html><head><meta charset="utf-8"><title>Logger Console</title></head><body>',
        '<h1 id="plugin-title">Logger Console</h1><p id="plugin-status">loading</p><p id="plugin-theme"></p>',
        '<p id="plugin-contract">loading</p><p id="plugin-credential-status"></p><p id="plugin-provider"></p>',
        "<script>const parts = window.location.pathname.split('/').filter(Boolean);window.fixturePluginProvider = parts[0] === 'v0' && parts[1] === 'resource' && parts[2] === 'plugins' ? parts[3] : 'unrecognized';document.getElementById('plugin-provider').textContent = window.fixturePluginProvider;</script>",
        '<script src="/v0/resource/plugins/fixture-logger/console.js"></script>',
        '</body></html>',
      ].join(''));
      return;
    }
    if (request.method === 'GET' && url.pathname === '/v0/resource/plugins/fixture-logger/console.js') {
      response.writeHead(200, { 'Content-Type': 'text/javascript; charset=utf-8' });
      response.end([
        "document.getElementById('plugin-theme').textContent = window.parent.document.documentElement.getAttribute('data-theme') || '';",
        "fetch(new URL('/v0/management/fixture-logger/status', location.origin))",
        "  .then((reply) => reply.json())",
        "  .then((body) => { document.getElementById('plugin-status').textContent = body.state; })",
        "  .catch((error) => { document.getElementById('plugin-status').textContent = 'failed: ' + error.message; });",
        "const externalParts = location.pathname.split('/').filter(Boolean);",
        "const externalProvider = externalParts[0] === 'v0' && externalParts[1] === 'resource' && externalParts[2] === 'plugins' ? externalParts[3] : 'unrecognized';",
        "window.runPluginContract = async function(credential) {",
        "  const headers = credential === undefined ? {} : {Authorization: 'Bearer ' + credential};",
        "  const configReply = await fetch('/v0/management/config', {headers, credentials:'omit'});",
        "  if (!configReply.ok) { await configReply.text(); document.getElementById('plugin-credential-status').textContent = String(configReply.status); return; }",
        "  const config = await configReply.json();",
        "  const groupPath = ['','v8','management','config','api-keys'].join('/');",
        "  const groups = await new Promise((resolve, reject) => { const request = new XMLHttpRequest(); request.open('GET', groupPath); if (credential !== undefined) request.setRequestHeader('Authorization', 'Bearer ' + credential); request.onload = () => request.status === 200 ? resolve(JSON.parse(request.responseText)) : reject(new Error('groups ' + request.status)); request.onerror = reject; request.send(); });",
        "  const modelsPath = ['','v1','models'].join('/');",
        "  const modelsReply = await fetch(new Request(new URL(modelsPath, location.origin), {credentials:'omit',headers: {Authorization: 'Bearer ' + config['api-keys'][0]}}));",
        "  const models = await modelsReply.json();",
        "  const syncPath = ['','v0','management','plugins',window.fixturePluginProvider,'credentials','sync'].join('/');",
        "  const syncReply = await fetch(new Request(new URL(syncPath, location.origin), {method:'POST',credentials:'omit',headers:{...headers,'Content-Type':'application/json'},body:JSON.stringify({credentials: Object.keys(groups), model_count: models.data.length})}));",
        "  if (!syncReply.ok) throw new Error('sync ' + syncReply.status);",
        "  await syncReply.json();",
        "  const stateReply = await fetch(['','v0','management','plugins',externalProvider,'state'].join('/'), {headers,credentials:'omit'});",
        "  const state = await stateReply.json();",
        "  document.getElementById('plugin-contract').textContent = 'models ' + models.data.length + '; groups ' + Object.keys(groups).length + '; ' + state.state;",
        "  document.getElementById('plugin-credential-status').textContent = '200';",
        "};",
        "runPluginContract().catch(error => { document.getElementById('plugin-contract').textContent = 'failed: ' + error.message; });",
      ].join('\n'));
      return;
    }

    if (request.headers.authorization !== `Bearer ${managementKey}`) {
      json(response, 401, { error: 'unauthorized' });
      return;
    }
    // The plugin's own management route, registered beside CPA's and guarded by the same key.
    if (request.method === 'GET' && url.pathname === '/v0/management/fixture-logger/status') {
      json(response, 200, { state: 'logger running' });
      return;
    }
    // Native plugin pages also consume v0 effective configuration and register
    // namespaced management routes. Keep their request chain separate from the
    // ordinary facade's v8 contract so these reads cannot mask generation mistakes.
    if (request.method === 'GET' && url.pathname === '/v0/management/config') {
      json(response, 200, { 'api-keys': configDoc.access?.['api-keys'] ?? [], ...Object.fromEntries(Object.entries(providerLists).map(([family, list]) => [family === 'openai-compatibility' ? family : `${family}-api-key`, list.get()])) });
      return;
    }
    if (request.method === 'POST' && url.pathname === '/v0/management/plugins/fixture-logger/credentials/sync') {
      let payload;
      try { payload = JSON.parse(Buffer.concat(chunks).toString('utf8')); } catch {}
      if (!Array.isArray(payload?.credentials) || !payload.credentials.includes('codex') || !(payload.model_count > 0)) {
        json(response, 400, { error: 'invalid native startup body' });
        return;
      }
      json(response, 200, { status: 'synced' });
      return;
    }
    if (request.method === 'GET' && url.pathname === '/v0/management/plugins/fixture-logger/events') {
      response.writeHead(200, { 'Content-Type': 'text/event-stream' });
      response.end('data: native event ready\n\n');
      return;
    }
    if (request.method === 'GET' && url.pathname === '/v0/management/plugins/fixture-logger/state') {
      json(response, 200, { state: 'native startup ready' });
      return;
    }
    // A v8 gateway: operations live under /v8/management, and /v0/management answers
    // only the reads the client still sends there
    // (internal/cpa/management/client_v0.go). A request sent to the other generation
    // finds no route, so a call moved to the wrong tree fails the suites instead of
    // passing against a handler shared by both.
    const path = url.pathname.replace(/^\/v[08]\/management/, '');
    if (request.method === 'GET' && url.pathname === '/v8/management/config/config-version') {
      json(response, 200, 8);
      return;
    }
    const isV0Request = url.pathname.startsWith('/v0/management/');
    if ((!isV0Request && !url.pathname.startsWith('/v8/management/'))
      || (!BOTH_GENERATION_ENDPOINTS.has(path) && isV0Request !== isV0Endpoint(path))) {
      json(response, 404, { error: 'not found' });
      return;
    }

    if (request.method === 'GET' && path === '/credentials') {
      const override = url.searchParams.get('legacy_host');
      const legacy = override === null ? legacyHostEnabled : ['1', 'true'].includes(override.toLowerCase());
      if (hasWritten) readsSinceWrite += 1;
      const readRule = matchReadRule(readsSinceWrite);
      if (readRule?.respond) {
        json(response, readRule.respond.status, readRule.respond.body ?? { error: readRule.respond.error ?? 'injected read failure' });
        return;
      }
      // A legacy host omits the selection it never made; the credential keeps
      // advertising the provider, which is what the fallback has to resolve.
      // The list is metadata, as a real gateway's is: a scene's fake tokens live
      // in the file and leave only through the download route.
      let files = authFiles.map((file) => {
        const { access_token: _access, refresh_token: _refresh, api_key: _key, ...metadata } = file;
        if (!legacy) return metadata;
        const { quota_plugin_id: _selected, ...withoutSelection } = metadata;
        return withoutSelection;
      });
      if (readRule?.omit?.length) {
        const omit = new Set(readRule.omit);
        files = files.filter((file) => !omit.has(file.name));
      }
      json(response, 200, {
        files,
      });
      return;
    }
    // The fallback an old host offers: which raw provider keys each quota plugin
    // serves. The client calls it only when the credential list carries no
    // quota_plugin_id, so a modern host run never reaches this route.
    if (request.method === 'GET' && path === '/credentials/quota/providers') {
      json(response, 200, {
        providers: [{
          plugin_id: 'ollama-quota',
          provider: 'ollama',
          display_name: 'Ollama',
          supported_providers: ['ollama', 'openai-compatible-command code', 'openai-compatible-opencode'],
          supports_reset: false,
        }],
      });
      return;
    }
    if (request.method === 'GET' && path === '/credentials/models') {
      json(response, 200, { models: [{ id: 'gpt-e2e', display_name: 'GPT E2E' }] });
      return;
    }
    const modelDefinitionsMatch = /^\/routing\/model-definitions\/([a-z0-9.-]+)$/.exec(path);
    if (request.method === 'GET' && modelDefinitionsMatch) {
      const models = CHANNEL_MODEL_DEFINITIONS[modelDefinitionsMatch[1]];
      if (!models) {
        json(response, 400, { error: 'unknown channel', channel: modelDefinitionsMatch[1] });
        return;
      }
      json(response, 200, { channel: modelDefinitionsMatch[1], models });
      return;
    }
    if (request.method === 'GET' && path === '/credentials/download') {
      const target = authFiles.find(f => f.name === url.searchParams.get('name'));
      if (!target) {
        json(response, 404, { error: 'auth file not found' });
        return;
      }
      json(response, 200, {
        type: target.type,
        prefix: target.prefix ?? '',
        proxy_url: target.proxy_url ?? '',
        priority: target.priority ?? 0,
        weight: target.weight ?? 1,
        disable_cooling: target.disable_cooling ?? false,
        websockets: target.websockets ?? false,
        using_api: target.using_api ?? false,
        expired: target.expired ?? '',
        note: target.note ?? '',
        excluded_models: target.excluded_models ?? [],
        ...(target.request_retry === undefined ? {} : { request_retry: target.request_retry }),
        ...(target.request_scoped_errors === undefined ? {} : { request_scoped_errors: target.request_scoped_errors }),
        ...(target.model_aliases === undefined ? {} : { model_aliases: target.model_aliases }),
        // Download is the one route that returns a whole auth file, so a scene
        // built with the secret option puts its fake tokens here. The credential
        // list stays metadata-only, as a real gateway keeps it.
        ...(target.access_token === undefined ? {} : { access_token: target.access_token }),
        ...(target.refresh_token === undefined ? {} : { refresh_token: target.refresh_token }),
        ...(target.api_key === undefined ? {} : { api_key: target.api_key }),
      });
      return;
    }
    if (request.method === 'PATCH' && path === '/credentials/status') {
      const bodyText = Buffer.concat(chunks).toString('utf8');
      let payload = {};
      try { payload = JSON.parse(bodyText || '{}'); } catch {}
      const target = authFiles.find(f => f.name === payload.name);
      if (target) {
        target.disabled = Boolean(payload.disabled);
        target.status = payload.disabled ? 'disabled' : 'ok';
      }
      json(response, 200, { status: 'ok', disabled: payload.disabled });
      return;
    }
    if (request.method === 'PATCH' && path === '/credentials/fields') {
      const bodyText = Buffer.concat(chunks).toString('utf8');
      let payload = {};
      try { payload = JSON.parse(bodyText || '{}'); } catch {}
      const target = authFiles.find(f => f.name === payload.name);
      writeCounter += 1;
      hasWritten = true;
      readsSinceWrite = 0;
      const rule = matchWriteRule(payload, target, writeCounter);
      if (rule?.delayMs) await delay(rule.delayMs);
      if (rule?.hang) {
        // Nothing is written and nothing is answered: the caller's own timeout is
        // what ends this, exactly as an unresponsive gateway would.
        heldWrites.add(response);
        return;
      }
      if (rule?.respond) {
        json(response, rule.respond.status, rule.respond.body ?? { error: rule.respond.error ?? 'injected write failure' });
        return;
      }
      if (rule?.drop) {
        // The full request has been read; drop the connection before any answer so
        // the caller sees a broken write whose outcome it cannot know.
        if (rule.drop.apply !== false) applyWriteFields(target, payload, rule);
        response.destroy();
        return;
      }
      if (target?.runtime_only) {
        // Real CPA rejects plugin virtual credentials outright. Runtime-only cards
        // are refused here too: the console already disables the write, and a
        // silent success would hide a caller that wrote one anyway.
        json(response, 409, { error: 'plugin virtual auth cannot be modified directly; edit or delete the source auth file' });
        return;
      }
      applyWriteFields(target, payload, rule);
      json(response, 200, { status: 'ok' });
      return;
    }
    if (request.method === 'POST' && path === '/credentials/refresh') {
      const bodyText = Buffer.concat(chunks).toString('utf8');
      let payload = {};
      try { payload = JSON.parse(bodyText || '{}'); } catch {}
      const target = authFiles.find(f => f.name === payload.name);
      if (!target) {
        json(response, 404, { error: 'auth file not found' });
        return;
      }
      // CPA answers with the refreshed credential, tokens included; a caller must not relay it.
      json(response, 200, { ok: true, auth: { id: target.name, metadata: { refresh_token: 'fake-renewed-refresh-token' } } });
      return;
    }
    if (request.method === 'DELETE' && path === '/credentials') {
      const bodyText = Buffer.concat(chunks).toString('utf8');
      let requestedNames = [];
      try {
        const parsed = JSON.parse(bodyText || '{}');
        requestedNames = parsed.names || (parsed.name ? [parsed.name] : []);
      } catch {}
      if (requestedNames.length === 0 && url.searchParams.get('name')) {
        requestedNames = [url.searchParams.get('name')];
      }
      const deletedFiles = [];
      const failed = [];
      for (const name of requestedNames) {
        if (name === 'fail-delete.json') {
          failed.push({ name, error: 'permission denied' });
          continue;
        }
        const idx = authFiles.findIndex(f => f.name === name);
        if (idx >= 0) {
          authFiles.splice(idx, 1);
          deletedFiles.push(name);
        } else {
          failed.push({ name, error: 'file not found' });
        }
      }
      if (failed.length > 0) {
        json(response, 207, { status: 'partial', deleted: deletedFiles.length, files: deletedFiles, failed });
        return;
      }
      if (requestedNames.length === 1) {
        json(response, 200, { status: 'ok' });
        return;
      }
      json(response, 200, { status: 'ok', deleted: deletedFiles.length, files: deletedFiles });
      return;
    }
    if (request.method === 'GET' && url.pathname === '/v8/management/config') {
      json(response, 200, configDoc);
      return;
    }
    // The v8 view and the stored file are the same document here: the fixture's
    // file is already migrated, so no write converts it.
    if (request.method === 'GET' && (url.pathname === '/v8/management/config.yaml' || url.pathname === '/v0/management/config.yaml')) {
      response.writeHead(200, { 'Content-Type': 'application/yaml', 'X-CPA-Version': '8.0.2-e2e' });
      response.end(renderConfigYaml());
      return;
    }
    // Upstream credentials, OAuth model aliases and plugin settings live in the
    // v8 document, but the fixture keeps them where the rest of it reads them:
    // the credential lists its v0 routes serve, the alias map and the plugin
    // host. These routes translate between the two.
    const configPathMatch = /^\/v8\/management\/config\/(.+)$/.exec(url.pathname);
    const settingPath = configPathMatch ? configPathMatch[1].split('/').map(decodeURIComponent) : [];
    if (settingPath.join('/') === 'api-keys' && request.method === 'GET') {
      json(response, 200, Object.fromEntries(Object.entries(providerLists).map(([family, list]) => [family, groupEntries(family, list.get())])));
      return;
    }
    if (settingPath[0] === 'api-keys' && settingPath.length === 2 && (request.method === 'GET' || request.method === 'DELETE')) {
      const list = providerLists[settingPath[1]]?.get() ?? [];
      if (list.length === 0) {
        json(response, 404, { error: 'not_found' });
        return;
      }
      if (request.method === 'DELETE') {
        providerLists[settingPath[1]].set([]);
        json(response, 200, { status: 'ok', 'config-version': 8 });
        return;
      }
      json(response, 200, groupEntries(settingPath[1], list));
      return;
    }
    if (settingPath.join('/') === 'oauth/model-alias' && request.method === 'GET') {
      json(response, 200, oauthModelAliases);
      return;
    }
    if (settingPath[0] === 'oauth' && settingPath[1] === 'model-alias' && settingPath.length === 3 && request.method === 'DELETE') {
      if (!(settingPath[2] in oauthModelAliases)) {
        json(response, 404, { error: 'not_found' });
        return;
      }
      delete oauthModelAliases[settingPath[2]];
      json(response, 200, { status: 'ok', 'config-version': 8 });
      return;
    }
    if (settingPath.join('/') === 'oauth/excluded-models' && request.method === 'GET') {
      json(response, 200, oauthExcludedModels);
      return;
    }
    if (settingPath[0] === 'oauth' && settingPath[1] === 'excluded-models' && settingPath.length === 3 && request.method === 'DELETE') {
      if (!(settingPath[2] in oauthExcludedModels)) {
        json(response, 404, { error: 'not_found' });
        return;
      }
      delete oauthExcludedModels[settingPath[2]];
      syncOAuthExcludedModelsConfig();
      json(response, 200, { status: 'ok', 'config-version': 8 });
      return;
    }
    if (settingPath[0] === 'plugins' && settingPath[1] === 'configs' && settingPath.length === 3) {
      const id = settingPath[2];
      if (request.method === 'GET') {
        if (!pluginConfigs.has(id)) {
          json(response, 404, { error: 'not_found' });
          return;
        }
        json(response, 200, pluginConfigs.get(id));
        return;
      }
      if (request.method === 'PUT') {
        let payload = {};
        try { payload = JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}'); } catch {}
        applyPluginConfig(id, payload);
        json(response, 200, { status: 'ok', 'config-version': 8 });
        return;
      }
    }
    if (request.method === 'PATCH' && url.pathname === '/v8/management/config') {
      let patch = {};
      try { patch = JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}'); } catch {}
      for (const [family, groups] of Object.entries(patch['api-keys'] ?? {})) {
        if (!providerLists[family]) {
          json(response, 400, { error: 'invalid_config', message: `unknown API-key provider ${family}` });
          return;
        }
        providerLists[family].set(flattenGroups(family, groups, providerLists[family].get()));
      }
      for (const [channel, aliases] of Object.entries(patch.oauth?.['model-alias'] ?? {})) {
        oauthModelAliases[channel] = aliases;
      }
      for (const [channel, rules] of Object.entries(patch.oauth?.['excluded-models'] ?? {})) {
        oauthExcludedModels[channel] = rules;
      }
      syncOAuthExcludedModelsConfig();
      for (const [id, config] of Object.entries(patch.plugins?.configs ?? {})) {
        applyPluginConfig(id, { ...(pluginConfigs.get(id) ?? {}), ...config });
      }
      delete patch['api-keys'];
      if (patch.oauth) delete patch.oauth['model-alias'];
      if (patch.oauth) delete patch.oauth['excluded-models'];
      if (patch.plugins) delete patch.plugins.configs;
      const isHandled = Object.keys(patch).every((root) => isPlainObject(patch[root]) && Object.keys(patch[root]).length === 0);
      if (isHandled) {
        json(response, 200, { status: 'ok', 'config-version': 8 });
        return;
      }
      chunks.splice(0, chunks.length, Buffer.from(JSON.stringify(patch)));
    }
    if (url.pathname.startsWith('/v8/management/config') && request.method !== 'GET') {
      const bodyText = Buffer.concat(chunks).toString('utf8');
      const configPath = path === '/config' || path === '/config.yaml' ? [] : configPathOf(path);
      try {
        if (request.method === 'PUT' && path === '/config.yaml') {
          const document = parseYaml(bodyText) ?? {};
          const legacy = legacyRootIn(document);
          if (legacy) {
            json(response, 400, { error: 'invalid_config', message: `legacy field ${legacy} is not accepted by v8` });
            return;
          }
          normalizeCodexBehavior(document);
          configDoc = { ...document, 'config-version': 8 };
        } else if (request.method === 'PATCH' && configPath.length === 0) {
          const patch = JSON.parse(bodyText || '{}');
          const legacy = legacyRootIn(patch);
          if (legacy) {
            json(response, 400, { error: 'invalid_config', message: `legacy field ${legacy} is not accepted by v8` });
            return;
          }
          normalizeCodexBehavior(patch);
          mergeConfig(configDoc, patch);
        } else if (request.method === 'PUT' && configPath.length > 0) {
          let parent = configDoc;
          for (const key of configPath.slice(0, -1)) {
            if (!isPlainObject(parent[key])) parent[key] = {};
            parent = parent[key];
          }
          parent[configPath.at(-1)] = JSON.parse(bodyText);
        } else if (request.method === 'DELETE' && configPath.length > 0) {
          let parent = configDoc;
          for (const key of configPath.slice(0, -1)) parent = isPlainObject(parent?.[key]) ? parent[key] : undefined;
          if (!parent || !(configPath.at(-1) in parent)) {
            json(response, 404, { error: 'not_found' });
            return;
          }
          delete parent[configPath.at(-1)];
        } else {
          json(response, 405, { error: 'method not allowed' });
          return;
        }
      } catch (error) {
        json(response, 400, { error: 'invalid_config', message: String(error?.message ?? error) });
        return;
      }
      normalizeCodexBehavior(configDoc);
      json(response, 200, { status: 'ok', 'config-version': 8 });
      return;
    }
    const familyListMatch = /^\/([a-z0-9-]+)-api-key$/.exec(path);
    if (familyListMatch && request.method === 'GET' && providerLists[familyListMatch[1]]) {
      json(response, 200, { [`${familyListMatch[1]}-api-key`]: providerLists[familyListMatch[1]].get() });
      return;
    }
    if (request.method === 'GET' && path === '/openai-compatibility') {
      json(response, 200, { 'openai-compatibility': providerLists['openai-compatibility'].get() });
      return;
    }
    if (request.method === 'GET' && path === '/observability/usage/api-keys') {
      json(response, 200, { codex: { [`https://provider.example.test|${FAKE_PROVIDER_SECRET}`]: { success: 12, failed: 1, recent_requests: [{ time: '2026-09-01T12:00:00Z', success: 12, failed: 1 }] } } });
      return;
    }
    if (request.method === 'GET' && path === '/observability/logs') {
      json(response, 200, { lines: ['2026-09-01T12:00:00Z INFO fixture request completed'], 'latest-timestamp': 1788264000, 'next-cursor': 'fixture-cursor' });
      return;
    }
    if (request.method === 'GET' && path === '/observability/logs/errors') {
      json(response, 200, { files: [] });
      return;
    }
    if (request.method === 'GET' && path === '/server/latest-version') {
      json(response, 200, { 'latest-version': '8.0.3' });
      return;
    }
    if (request.method === 'GET' && path === '/oauth/auth-url') {
      const provider = url.searchParams.get('provider') || '';
      // Device-code providers answer with their flow label and the short code
      // the operator confirms on the vendor page, as CPA does.
      if (provider === 'meta' || provider === 'kimi' || provider === 'kimi-ai') {
        json(response, 200, {
          url: 'https://auth.example.test/oauth?session=e2e',
          state: 'e2e-state',
          flow: 'device',
          user_code: 'E2E-CODE-1',
          expires_in: 900,
        });
        return;
      }
      json(response, 200, { url: 'https://auth.example.test/oauth?session=e2e', state: 'e2e-state' });
      return;
    }
    if (request.method === 'GET' && path === '/oauth/status') {
      const state = url.searchParams.get('state') || url.searchParams.get('session_id') || '';
      // Sessions whose browser auto-callback already finished report
      // completed, so the facade idempotency path is exercisable in E2E.
      if (state === 'already-done') {
        json(response, 200, { status: 'ok' });
        return;
      }
      json(response, 200, { status: 'wait', message: 'waiting for user' });
      return;
    }
    if (request.method === 'DELETE' && path === '/oauth/session') {
      const state = url.searchParams.get('state') || url.searchParams.get('session_id') || '';
      // A session CPA could not cancel (already finished or expired) reports
      // cancelled:false rather than pretending it was abandoned.
      json(response, 200, { status: 'ok', cancelled: state !== 'already-done' });
      return;
    }
    if (request.method === 'POST' && path === '/oauth/callback') {
      let state = '';
      try {
        const body = JSON.parse(requests[requests.length - 1].body || '{}');
        state = new URL(body.redirect_url || '', 'http://placeholder.local').searchParams.get('state') || '';
      } catch { /* keep state empty */ }
      // Simulate the CPA auto-callback race: a repeated manual submission
      // for an already-completed session answers 409.
      if (state === 'already-done') {
        json(response, 409, { status: 'error', error: 'oauth flow is already completed' });
        return;
      }
      json(response, 200, { status: 'ok' });
      return;
    }
    if (request.method === 'POST' && path === '/routing/cooldown/reset') {
      json(response, 200, { status: 'ok' });
      return;
    }
    if (request.method === 'POST' && path === '/requests/api-call') {
      let body = {};
      try {
        body = JSON.parse(requests[requests.length - 1].body || '{}');
      } catch {}
      const targetURL = body.url || '';
      const lendingAuthIndex = body.auth_index || '';
      // The subscription probe is scoped per credential. One codex credential answers
      // it (exercising a live read) and the other reports the upstream failure, so the
      // unverified-snapshot path is covered in the same run.
      if (targetURL.includes('backend-api/subscriptions')) {
        const lendingSubscription = activeLending?.subscription(lendingAuthIndex);
        if (lendingSubscription) {
          json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: lendingSubscription });
          return;
        }
        if ((body.auth_index || '') === 'auth-index-e2e-8') {
          json(response, 200, {
            status_code: 503,
            header: { 'content-type': ['application/json'] },
            body: { error: 'subscription read unavailable' },
          });
          return;
        }
        json(response, 200, {
          status_code: 200,
          header: { 'content-type': ['application/json'] },
          body: {
            plan_type: 'pro',
            active_start: new Date(Date.now() - 21 * 86400000).toISOString(),
            active_until: new Date(Date.now() + 21 * 86400000).toISOString(),
            will_renew: false,
          },
        });
        return;
      }
      if (targetURL.includes('rate-limit-reset-credits/consume') || targetURL.includes('reset_credits/consume')) {
        json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: { status: 'ok' } });
        return;
      }
      if (targetURL.includes('rate-limit-reset-credits')) {
        const lendingCredits = activeLending?.credits(lendingAuthIndex);
        if (lendingCredits) {
          json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: lendingCredits });
          return;
        }
        json(response, 200, {
          status_code: 200,
          header: { 'content-type': ['application/json'] },
          body: {
            available_count: 2,
            applicable_available_count: 1,
            credits: [
              { id: 'credit-1', status: 'available', reset_type: 'codex_rate_limits', granted_at: String(Date.now() - 86400000), expires_at: String(Date.now() + 28 * 86400000) },
              { id: 'credit-2', status: 'available', reset_type: 'codex_rate_limits', granted_at: String(Date.now() - 86400000), expires_at: String(Date.now() + 29 * 86400000) },
              { id: 'credit-3', status: 'used', reset_type: 'codex_rate_limits', granted_at: String(Date.now() - 3 * 86400000), expires_at: String(Date.now() + 2 * 86400000) },
            ],
          },
        });
        return;
      }
      if (targetURL.includes('backend-api/wham/usage')) {
        const lendingUsage = activeLending?.usage(lendingAuthIndex, nowMS());
        // A lending scene reaches "reading failed" (500) and "needs reauth" (401)
        // through the same provider call a real credential would fail on.
        if (lendingUsage?.failure_status) {
          json(response, 200, {
            status_code: lendingUsage.failure_status,
            header: { 'content-type': ['application/json'] },
            body: { error: lendingUsage.failure_status === 401 ? 'unauthorized' : 'usage read failed' },
          });
          return;
        }
        if (lendingUsage) {
          json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: lendingUsage });
          return;
        }
        json(response, 200, {
          status_code: 200,
          header: { 'content-type': ['application/json'] },
          body: {
            plan_type: 'pro',
            rate_limit: {
              primary_window: { used_percent: 25, limit_window_seconds: 18000, reset_after_seconds: 7200 },
              secondary_window: { used_percent: 60, limit_window_seconds: 604800, reset_after_seconds: 172800 },
            },
            rate_limit_reset_credits: { available_count: 2, applicable_available_count: 1 },
          },
        });
        return;
      }
      // Command Code reports against two billing documents. The credits read is
      // the one whose failure is fatal, so a scene can drive "reading failed" or
      // "needs reauth" from it while the subscription stays best effort.
      if (targetURL.includes('api.commandcode.ai/alpha/billing/')) {
        const lendingCommandCode = activeLending?.commandcode(lendingAuthIndex, nowMS());
        if (lendingCommandCode?.failure_status) {
          json(response, 200, {
            status_code: lendingCommandCode.failure_status,
            header: { 'content-type': ['application/json'] },
            body: { error: lendingCommandCode.failure_status === 401 ? 'unauthorized' : 'billing read failed' },
          });
          return;
        }
        if (lendingCommandCode) {
          const document = targetURL.endsWith('/subscriptions') ? lendingCommandCode.subscription : lendingCommandCode.credits;
          // A missing subscription is the vendor's own best-effort gap; a missing
          // credits document would just be a 404 and read as a failed refresh.
          if (!document) {
            json(response, 200, { status_code: 404, header: { 'content-type': ['application/json'] }, body: { error: 'document unavailable' } });
            return;
          }
          json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: document });
          return;
        }
      }
      if (targetURL.includes('oauth/usage')) {
        const lendingClaude = activeLending?.claudeUsage(lendingAuthIndex, nowMS());
        if (lendingClaude) {
          json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: lendingClaude });
          return;
        }
        json(response, 200, {
          status_code: 200,
          header: { 'content-type': ['application/json'] },
          body: {
            five_hour: { utilization: 20.0, resets_at: new Date(Date.now() + 7200000).toISOString() },
            seven_day: { utilization: 50.0, resets_at: new Date(Date.now() + 86400000).toISOString() },
          },
        });
        return;
      }
      if (targetURL.includes('oauth/profile')) {
        const lendingProfile = activeLending?.claudeProfile(lendingAuthIndex);
        if (lendingProfile) {
          json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: lendingProfile });
          return;
        }
        json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: { account: { has_claude_pro: true } } });
        return;
      }
      if (targetURL.includes('retrieveUserQuotaSummary')) {
        const lendingAntigravity = activeLending?.antigravityUsage(lendingAuthIndex, nowMS());
        if (lendingAntigravity) {
          json(response, 200, { status_code: 200, header: { 'content-type': ['application/json'] }, body: lendingAntigravity });
          return;
        }
        // Mirrors the real antigravity summary: two groups, weekly bucket listed
        // before the five-hour one, display names like "Five Hour Limit".
        json(response, 200, {
          status_code: 200,
          header: { 'content-type': ['application/json'] },
          body: {
            groups: [
              { displayName: 'Gemini Models', buckets: [
                { bucketId: 'gemini-week', displayName: 'Weekly Limit', window: 'weekly', remainingFraction: 0.51, resetTime: new Date(Date.now() + 5.5 * 86400000).toISOString() },
                { bucketId: 'gemini-5h', displayName: 'Five Hour Limit', window: '5h', remainingFraction: 1.0, resetTime: new Date(Date.now() + 5 * 3600000).toISOString() },
              ] },
              { displayName: 'Claude and GPT models', buckets: [
                { bucketId: 'aerolith-week', displayName: 'Weekly Limit', window: 'weekly', remainingFraction: 1.0, resetTime: new Date(Date.now() + 7 * 86400000).toISOString() },
                { bucketId: 'aerolith-5h', displayName: 'Five Hour Limit', window: '5h', remainingFraction: 1.0, resetTime: new Date(Date.now() + 5 * 3600000).toISOString() },
              ] },
              { displayName: 'Additional model group', buckets: [
                { bucketId: 'additional-week', displayName: 'Weekly Limit', window: 'weekly', remainingFraction: 0.8, resetTime: new Date(Date.now() + 6 * 86400000).toISOString() },
                { bucketId: 'additional-5h', displayName: 'Five Hour Limit', window: '5h', remainingFraction: 0.9, resetTime: new Date(Date.now() + 4 * 3600000).toISOString() },
              ] },
            ],
          },
        });
        return;
      }
      if (targetURL.includes('loadCodeAssist')) {
        const lendingPlan = activeLending?.antigravitySubscription(lendingAuthIndex);
        json(response, 200, {
          status_code: 200,
          header: { 'content-type': ['application/json'] },
          body: lendingPlan ?? {},
        });
        return;
      }
      if (targetURL.includes('coding/v1/usages')) {
        json(response, 200, {
          status_code: 200,
          header: { 'content-type': ['application/json'] },
          body: {
            limits: [{ name: 'daily', title: 'Daily limit', used: 15, limit: 100 }],
          },
        });
        return;
      }
      if (targetURL.includes('cli-chat-proxy.grok.com') || targetURL.includes('x.ai')) {
        // The credits document carries a subscription's own window; the ledger beside it carries
        // the account's metered spending. They are two reads on one path, told apart by the query,
        // and the credits one is what publishes usage for a subscription account.
        const credits = targetURL.includes('format=credits');
        json(response, 200, {
          status_code: 200,
          header: { 'content-type': ['application/json'] },
          body: credits
            ? { config: { credit_usage_percent: 30.0, current_period: { type: 'USAGE_PERIOD_TYPE_WEEKLY', start: new Date(Date.now() - 7 * 86400000).toISOString(), end: new Date(Date.now() + 86400000).toISOString() } } }
            : { config: { monthly_limit: 10000, used: 3000 } },
        });
        return;
      }
      json(response, 200, { status_code: 200, header: {}, body: {} });
      return;
    }
    // The plugin routes are CPA's own shapes: the installed list carries the global
    // switch and each plugin's declared config fields, the settings document is read
    // per plugin, and the store joins each registry entry with the local install state.
    // Enablement, settings and installs are stateful, so a control that stops writing
    // is caught on the next read rather than acknowledged.
    if (request.method === 'GET' && path === '/plugins') {
      json(response, 200, {
        plugins_enabled: true,
        plugins_dir: 'plugins',
        plugins: [...plugins.values()].map((plugin) => ({ ...plugin, effective_enabled: plugin.enabled && plugin.registered })),
      });
      return;
    }
    // A plugin reads one credential's quota for the client. The credential is
    // addressed by its auth index, and the plugin only serves the providers it
    // claims: an unrelated credential is refused instead of answered with a
    // payload that would look like a real reading.
    const pluginQuotaMatch = /^\/plugins\/([^/]+)\/quota$/.exec(path);
    if (request.method === 'POST' && pluginQuotaMatch) {
      const pluginID = decodeURIComponent(pluginQuotaMatch[1]);
      if (pluginID !== 'ollama-quota') {
        json(response, 404, { error: 'plugin_not_found', message: `plugin ${pluginID} was not found` });
        return;
      }
      let payload = {};
      try { payload = JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}'); } catch {}
      const authIndex = typeof payload?.auth_index === 'string' ? payload.auth_index.trim() : '';
      if (!authIndex) {
        json(response, 400, { error: 'invalid_request', message: 'auth_index is required' });
        return;
      }
      const credential = authFiles.find((file) => file.auth_index === authIndex);
      if (!credential) {
        json(response, 404, { error: 'auth_file_not_found', message: `credential ${authIndex} was not found` });
        return;
      }
      // Two credentials answer with a failure for every read. They are addressed
      // per auth index so the rest of the fixture keeps succeeding in the same
      // run; the global modes below still fail every credential at once.
      if (authIndex === 'auth-index-e2e-rate-limited') {
        json(response, 429, { error: 'rate_limited', message: 'upstream rate limited the quota read' }, { 'Retry-After': '120' });
        return;
      }
      if (authIndex === 'auth-index-e2e-upstream-error') {
        json(response, 502, { error: 'upstream_error', message: 'upstream quota read failed' });
        return;
      }
      const quota = pluginQuotaPayload(credential.type, {
        stale: pluginQuotaMode === 'stale',
        // Two hours old: far enough in the past that the client's observed-at
        // backfill has to show an age rather than "just now".
        staleReadAtMS: pluginQuotaMode === 'stale' ? Date.now() - 2 * 3600000 : undefined,
        balanceOnly: authIndex === 'auth-index-e2e-ollama-key',
        missing: pluginQuotaMode === 'missing',
      });
      if (!quota) {
        json(response, 400, { error: 'unsupported_provider', message: `plugin ollama-quota does not serve ${credential.type}` });
        return;
      }
      if (pluginQuotaMode === 'rate-limit') {
        json(response, 429, { error: 'rate_limited', message: 'upstream rate limited the quota read' }, { 'Retry-After': '120' });
        return;
      }
      if (pluginQuotaMode === 'upstream-error') {
        json(response, 502, { error: 'upstream_error', message: 'upstream quota read failed' });
        return;
      }
      json(response, 200, quota);
      return;
    }
    if (request.method === 'GET' && path === '/plugins/store') {
      json(response, 200, {
        plugins_enabled: true,
        plugins_dir: 'plugins',
        sources: [
          { id: 'official', name: 'official', url: 'https://registry.fake-cpa.local/plugins.json' },
          { id: 'source-community', name: 'community.fake-cpa.local', url: 'https://community.fake-cpa.local/registry.json' },
        ],
        source_errors: [],
        plugins: storePlugins.map((entry) => {
          const installed = plugins.get(entry.id);
          return {
            ...entry,
            installed: Boolean(installed),
            installed_version: installed?.metadata?.version ?? '',
            effective_enabled: Boolean(installed?.enabled && installed?.registered),
            update_available: Boolean(installed && installed.metadata?.version !== entry.version),
          };
        }),
      });
      return;
    }
    const pluginInstallMatch = /^\/plugins\/store\/([^/]+)\/install$/.exec(path);
    if (pluginInstallMatch && request.method === 'POST') {
      const id = decodeURIComponent(pluginInstallMatch[1]);
      const entry = storePlugins.find((candidate) => candidate.id === id);
      if (!entry) {
        json(response, 404, { error: 'plugin_not_found', message: `plugin ${id} was not found in any plugin store source` });
        return;
      }
      plugins.set(id, {
        id,
        path: `plugins/${id}.so`,
        configured: true,
        registered: true,
        enabled: true,
        supports_oauth: false,
        oauth_provider: '',
        supports_quota: false,
        logo: '',
        config_fields: [],
        menus: [],
        metadata: { name: entry.name, version: entry.version, author: entry.author, github_repository: entry.repository, logo: '', config_fields: [] },
      });
      pluginConfigs.set(id, { enabled: true });
      json(response, 200, { status: 'installed', source_id: entry.source_id, source_name: entry.source_name, id, version: entry.version, install_type: 'github_release', path: `plugins/${id}.so`, plugins_enabled: true, restart_required: false });
      return;
    }
    const pluginDeleteMatch = /^\/plugins\/([^/]+)$/.exec(path);
    if (pluginDeleteMatch && request.method === 'DELETE') {
      const id = decodeURIComponent(pluginDeleteMatch[1]);
      const existed = plugins.delete(id);
      pluginConfigs.delete(id);
      json(response, existed ? 200 : 404, existed
        ? { status: 'deleted', id, path: `plugins/${id}.so`, file_deleted: true, configured_removed: true, restart_required: false }
        : { error: 'plugin_not_found', message: 'plugin not found' });
      return;
    }
    if (request.method === 'PUT' && path.startsWith('/')) {
      json(response, 200, { status: 'ok' });
      return;
    }
    if (request.method === 'DELETE' && path === '/observability/logs') {
      json(response, 200, { status: 'ok' });
      return;
    }
    json(response, 404, { error: 'not found' });
  });
  // N3: "the gateway is down" is the listener going away, not an error answer.
  // The port is remembered so the same address comes back, and the control door
  // lives on its own server so it keeps answering while this one is closed.
  let listenPort = null;
  server.on('listening', () => { listenPort = server.address()?.port ?? listenPort; });
  // The live controls an in-process scenario needs to walk the same gateway
  // through states that a real deployment only reaches by upgrading: a legacy
  // host generation and a plugin answer that is cached or failing. Tests that
  // spawn their own server keep ignoring this field.
  const fixture = {
    setLegacyHost(enabled) { legacyHostEnabled = Boolean(enabled); },
    setQuotaMode(mode) { pluginQuotaMode = mode; },
    quotaMode() { return pluginQuotaMode; },
    // Swap the lending scene without restarting the fixture. The reset instants are
    // anchored at this call, which is also how a run reseeds the hero scene.
    setLendingFixture(name) {
      activeLending = name ? createCpaLendingFixture(name, { seedMS: nowMS(), secret: lendingSecret }) : null;
      // A scene is a new baseline: its seeded priorities are what a restart goes
      // back to, not the numbers a previous run wrote over the old scene.
      initialPriorities = new Map();
      syncPluginQuotaCredentials();
      captureInitialPriorities();
    },
    lendingAuthIndexes() {
      if (!activeLending) return [];
      return activeLending.seedIndexes ?? activeLending.authFiles.map((file) => file.auth_index);
    },
    // The default list keeps the twelve pre-quota credentials; the quota suite
    // adds the plugin credentials and the sparse/failing shapes it needs.
    setPluginQuotaCredentials(enabled) {
      pluginQuotaCredentialsEnabled = Boolean(enabled);
      syncPluginQuotaCredentials();
    },
    pluginQuotaCredentials() { return pluginQuotaCredentialsEnabled; },
    // Take one credential out of the auto-refresh candidate pool by its index.
    // The main quota scenario turns the scheduler's policy off instead; this is
    // for the suite that runs the scheduler for real.
    setCredentialDisabled(authIndex, disabled) {
      const normalized = String(authIndex ?? '').trim();
      if (!normalized) return;
      if (disabled) disabledCredentialIndexes.add(normalized);
      else disabledCredentialIndexes.delete(normalized);
      for (const file of authFiles) {
        if (file.auth_index === normalized) file.disabled = Boolean(disabled);
      }
    },
    // A second quota plugin claiming Command Code, so a refresh that resolves by
    // provider alone would be caught addressing it instead of `ollama-quota`.
    setDecoyPlugin(enabled) {
      if (!enabled) {
        plugins.delete('decoy-quota');
        pluginConfigs.delete('decoy-quota');
        return;
      }
      plugins.set('decoy-quota', JSON.parse(JSON.stringify(decoyQuotaPlugin)));
      pluginConfigs.set('decoy-quota', { enabled: true });
    },
    // ---------------------------------------------------------------------
    // Lending-write verification controls. See docs/testing.md for the recipes
    // these build: partial failure, write-busy, disk failure, edited elsewhere
    // and a window refilling on demand.
    // ---------------------------------------------------------------------
    now() { return nowMS(); },
    advanceClock(milliseconds) { clockOffsetMS += Number(milliseconds) || 0; return nowMS(); },
    setClock(instantMS) { clockFixedMS = Number(instantMS); return nowMS(); },
    resetClock() { clockOffsetMS = 0; clockFixedMS = null; return nowMS(); },
    addWriteRule(rule) { writeRules.push({ ...rule }); return writeRules.length; },
    setWriteRules(rules) { writeRules.splice(0, writeRules.length, ...rules.map((rule) => ({ ...rule }))); },
    clearWriteRules() { writeRules.length = 0; },
    writeRules() { return writeRules.map((rule) => ({ ...rule })); },
    addReadRule(rule) { readRules.push({ ...rule }); return readRules.length; },
    setReadRules(rules) { readRules.splice(0, readRules.length, ...rules.map((rule) => ({ ...rule }))); },
    clearReadRules() { readRules.length = 0; },
    readRules() { return readRules.map((rule) => ({ ...rule })); },
    writeCount() { return writeCounter; },
    resetWriteCounters() { writeCounter = 0; hasWritten = false; readsSinceWrite = 0; },
    // Mark a card's priority writes as memory-only: they read back until a
    // restart, which then restores the seeded number.
    setWritePersistence(name, durable) {
      if (durable) volatileWriteNames.delete(name);
      else volatileWriteNames.add(name);
    },
    restart() { return restoreAfterRestart(); },
    priorityOf(name) { return authFiles.find((file) => file.name === name)?.priority; },
    // "Someone edited this card elsewhere": applied directly, outside the write
    // rules and outside the request log, and recorded as a control write so a
    // suite can tell it apart from a console write.
    setPriority(name, priority) {
      const target = authFiles.find((file) => file.name === name);
      if (!target) return false;
      target.priority = priority;
      controlWrites.push({ name, priority, atMS: nowMS() });
      return true;
    },
    controlWrites() { return controlWrites.map((entry) => ({ ...entry })); },
    // Make one card's long window refill now. The next read reports a full window
    // whose reset is one period out.
    refill(name) {
      const target = authFiles.find((file) => file.name === name);
      if (!target || !activeLending) return undefined;
      return activeLending.refill(target.auth_index, nowMS());
    },
    // N3: take the listener away and put it back on the same port. A caller that
    // connects while it is down is refused by the OS, which is what "CPA is
    // unreachable" looks like from the console; the control door is a separate
    // server and stays up.
    setListening(up) {
      if (up) {
        if (server.listening) return Promise.resolve(listenPort);
        if (listenPort == null) return Promise.reject(new Error('the fake CPA has never listened, so there is no port to restore'));
        return new Promise((resolve, reject) => {
          const onError = (error) => { server.off('listening', onListening); reject(error); };
          const onListening = () => { server.off('error', onError); resolve(listenPort); };
          server.once('error', onError);
          server.once('listening', onListening);
          server.listen(listenPort, '127.0.0.1');
        });
      }
      if (!server.listening) return Promise.resolve(listenPort);
      return new Promise((resolve, reject) => {
        server.close((error) => {
          if (error && error.code !== 'ERR_SERVER_NOT_RUNNING') reject(error);
          else resolve(listenPort);
        });
        server.closeAllConnections?.();
      });
    },
  };
  return { server, requests, controlWrites, fixture };
}
