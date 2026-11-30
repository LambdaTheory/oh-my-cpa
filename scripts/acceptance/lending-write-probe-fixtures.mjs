import { probeLending } from './lending-fixtures.mjs';

const REVERT_WINDOW_MS = 7 * 86_400_000;

function recount(pool) {
  pool.needs_change_count = pool.cards.filter((card) => (
    card.role === 'suggested' && card.needs_change === true
  )).length;
}

/**
 * The lending page's write surface for one browser probe.
 *
 * The advisory fixture stays the single source of the numbers; this wrapper adds the contract's
 * write fields and two stateful endpoints, so one page session can apply, read back and revert
 * against a mock that remembers what it wrote. The read-only fixture is deliberately not changed:
 * S9 owns it, and the advisory states must stay identical whether or not writing is enabled.
 */
export function createLendingWriteProbe(options = {}) {
  const now = options.now ?? Date.now();
  const batchId = options.batchId ?? 'batch-probe-1';
  const revertId = options.revertId ?? 'batch-probe-revert';
  let writeEnabled = options.writeEnabled ?? true;
  let managedState = options.managedState;
  let payload = null;
  let batch = null;
  let gate = null;
  let refusal = null;
  let unknownApply = false;

  const decorate = () => {
    payload.write_enabled = writeEnabled;
    for (const pool of payload.pools) {
      if (managedState) pool.managed_state = managedState;
      else delete pool.managed_state;
      if (batch && batch.poolId === pool.id) {
        pool.revert_batch_id = batch.id;
        pool.revert_expires_at_ms = batch.expiresAt;
        pool.revert_card_count = batch.cards.length;
        pool.revert_available = true;
      } else {
        delete pool.revert_batch_id;
        delete pool.revert_expires_at_ms;
        delete pool.revert_card_count;
        delete pool.revert_available;
      }
    }
    return payload;
  };

  const reset = (state = 'base') => {
    payload = probeLending(state, now);
    batch = null;
    gate = null;
    refusal = null;
    unknownApply = false;
    return decorate();
  };

  reset(options.state ?? 'base');

  /** Hold the next apply until `releaseApply`, so the writing state is observable, not timed. */
  const holdApply = () => {
    let release;
    const promise = new Promise((resolve) => { release = resolve; });
    gate = { promise };
    return () => { gate = null; release(); };
  };

  /** Refuse the next write at the batch level, before it mutates anything. */
  const failNext = (code, status = 409) => { refusal = { code, status }; };

  /**
   * Make the next apply land in the contract's "uncertain" shape: the first card may or may not
   * have been written and cannot be read back, and the cards behind it are not attempted.
   */
  const unknownNextApply = () => { unknownApply = true; };

  const apply = async (body) => {
    if (refusal) {
      const { code, status } = refusal;
      refusal = null;
      return { status, json: { code, error: code } };
    }
    if (gate) {
      const { promise } = gate;
      gate = null;
      await promise;
    }
    const pool = payload.pools.find((entry) => entry.id === body.pool_id);
    if (!pool) return { status: 404, json: { code: 'pool_not_found', error: 'pool_not_found' } };
    const displayNameOf = (authIndex) => (
      pool.cards.find((candidate) => candidate.auth_index === authIndex)?.display_name
    );
    if (unknownApply) {
      unknownApply = false;
      const [first, ...rest] = body.cards;
      if (!first) return { status: 400, json: { code: 'invalid_request', error: 'invalid_request' } };
      return {
        batch_id: 'batch-probe-unknown',
        pool_id: pool.id,
        provider: pool.provider,
        source: 'manual',
        result: 'nothing_written',
        counts: { requested: body.cards.length, applied: 0, failed: 1, skipped: 0, not_attempted: rest.length },
        cards: [
          {
            auth_index: first.auth_index,
            name: first.name,
            display_name: displayNameOf(first.auth_index),
            status: 'unknown',
            old_priority: first.current_priority,
            target_priority: first.target_priority,
            new_priority: null,
            error_code: 'unknown',
            message: '',
          },
          ...rest.map((entry) => ({
            auth_index: entry.auth_index,
            name: entry.name,
            display_name: displayNameOf(entry.auth_index),
            status: 'not_attempted',
            old_priority: entry.current_priority,
            target_priority: entry.target_priority,
            new_priority: null,
            error_code: '',
            message: '',
          })),
        ],
        revert: null,
      };
    }
    const cards = body.cards.map((entry) => {
      const card = pool.cards.find((candidate) => candidate.auth_index === entry.auth_index);
      if (card) {
        card.priority = entry.target_priority;
        card.priority_known = true;
        card.priority_is_default = entry.target_priority === 0;
        if (card.suggested_priority === entry.target_priority) card.needs_change = false;
      }
      return {
        auth_index: entry.auth_index,
        name: entry.name,
        display_name: displayNameOf(entry.auth_index),
        status: 'applied',
        old_priority: entry.current_priority,
        target_priority: entry.target_priority,
        new_priority: entry.target_priority,
        error_code: '',
        message: '',
      };
    });
    recount(pool);
    batch = {
      id: batchId,
      poolId: pool.id,
      expiresAt: now + REVERT_WINDOW_MS,
      cards: body.cards.map((entry) => ({ ...entry })),
    };
    decorate();
    return {
      batch_id: batchId,
      pool_id: pool.id,
      provider: pool.provider,
      source: 'manual',
      result: 'success',
      counts: { requested: cards.length, applied: cards.length, failed: 0, skipped: 0, not_attempted: 0 },
      cards,
      revert: { available: true, batch_id: batchId, expires_at_ms: batch.expiresAt },
    };
  };

  const preview = (id) => {
    if (!batch || batch.id !== id) {
      return { status: 404, json: { code: 'lending_batch_not_found', error: 'lending_batch_not_found' } };
    }
    const pool = payload.pools.find((entry) => entry.id === batch.poolId);
    return {
      batch_id: batch.id,
      pool_id: batch.poolId,
      provider: payload.pools.find((pool) => pool.id === batch.poolId)?.provider ?? 'codex',
      expires_at_ms: batch.expiresAt,
      expired: false,
      restorable_count: batch.cards.length,
      cards: batch.cards.map((card) => ({
        auth_index: card.auth_index,
        name: card.name,
        display_name: pool?.cards.find((candidate) => candidate.auth_index === card.auth_index)?.display_name,
        status: 'restore',
        current_priority: card.target_priority,
        restore_priority: card.current_priority,
        message: '',
      })),
    };
  };

  const revert = (id) => {
    if (!batch || batch.id !== id) {
      return { status: 404, json: { code: 'lending_batch_not_found', error: 'lending_batch_not_found' } };
    }
    const done = batch;
    const pool = payload.pools.find((entry) => entry.id === done.poolId);
    const cards = done.cards.map((entry) => {
      const card = pool.cards.find((candidate) => candidate.auth_index === entry.auth_index);
      if (card) {
        card.priority = entry.current_priority;
        card.priority_known = true;
        card.priority_is_default = entry.current_priority === 0;
        card.needs_change = card.suggested_priority === entry.current_priority ? false : true;
      }
      return {
        auth_index: entry.auth_index,
        name: entry.name,
        display_name: pool?.cards.find((candidate) => candidate.auth_index === entry.auth_index)?.display_name,
        status: 'applied',
        old_priority: entry.target_priority,
        target_priority: entry.current_priority,
        new_priority: entry.current_priority,
        error_code: '',
        message: '',
      };
    });
    recount(pool);
    batch = null;
    decorate();
    return {
      batch_id: revertId,
      revert_of_batch_id: done.id,
      pool_id: pool.id,
      provider: pool.provider,
      source: 'manual',
      result: 'success',
      counts: { requested: cards.length, applied: cards.length, failed: 0, skipped: 0, not_attempted: 0 },
      cards,
      revert: null,
    };
  };

  return {
    reset,
    holdApply,
    failNext,
    unknownNextApply,
    apply,
    preview,
    revert,
    lending: () => payload,
    setWriteEnabled(value) { writeEnabled = value; return decorate(); },
    setManagedState(value) { managedState = value; return decorate(); },
  };
}
