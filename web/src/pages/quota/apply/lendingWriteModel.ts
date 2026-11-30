import type { LendingCard, LendingOverview, LendingPool } from '../../../types/quota';
import type {
  LendingApplyRequest,
  LendingWriteCardResult,
  LendingWriteCardStatus,
  LendingWriteResponse,
} from '../../../api/lendingWrite';

/**
 * What the page writes, and how a write changes what the page already holds.
 *
 * Kept free of React so the conditions, the request body and the post-write projection can be
 * asserted without a browser. The backend still owns every number; this module only moves the
 * values it read back into the payload the page is showing.
 */

/** OMC may write this pool on its own; the manual control hides until the loop is stopped. */
export function isPoolManagedActive(pool: LendingPool): boolean {
  return pool.managed_state === 'running' || pool.managed_state === 'idle';
}

/** The cards "Set from advice" would write: a change is needed and this console can make it. */
export function writableCards(pool: LendingPool): LendingCard[] {
  return pool.cards.filter((card) => (
    card.role === 'suggested'
    && card.needs_change === true
    && card.can_edit_priority
    && card.priority_known
    && card.suggested_priority != null
  ));
}

/** Whether the pool's title row shows "Set from advice" (AC-30, 6.2's state table). */
export function canApplyPool(pool: LendingPool, writeEnabled: boolean | undefined): boolean {
  return writeEnabled === true
    && pool.state !== 'no_advice'
    && !isPoolManagedActive(pool)
    && writableCards(pool).length > 0;
}

export type SkippedRewriteReason = 'hold' | 'unknown' | 'cannot_edit';

export interface SkippedRewriteCard {
  card: LendingCard;
  reason: SkippedRewriteReason;
}

/**
 * The cards the confirmation sheet folds away: everything not written that is not simply already
 * right. A card whose suggestion equals its current number is not listed at all - its absence is
 * the statement that it needs nothing - while a held, unreadable or unwritable card keeps its
 * reason visible (AC-31, 同 12).
 */
export function skippedRewriteCards(pool: LendingPool): SkippedRewriteCard[] {
  const skipped: SkippedRewriteCard[] = [];
  for (const card of pool.cards) {
    // A hold card is always listed: "held" is why it is not written, not a statement that its
    // number is already right. The already-right cards are the only ones whose absence speaks.
    if (card.role === 'hold') skipped.push({ card, reason: 'hold' });
    else if (card.needs_change === false) continue;
    else if (card.needs_change !== true) skipped.push({ card, reason: 'unknown' });
    else if (!card.can_edit_priority) skipped.push({ card, reason: 'cannot_edit' });
  }
  return skipped;
}

/** The request body for a pool: page order, the numbers the reader is looking at. */
export function buildApplyRequest(pool: LendingPool): LendingApplyRequest {
  return {
    pool_id: pool.id,
    cards: writableCards(pool).map((card) => ({
      auth_index: card.auth_index,
      name: card.name,
      // Every card here has a known priority, and the page shows an unset one as 0 (AC-20). Sending
      // null for "the number is missing from the payload" would be a pre-check the write endpoint
      // reads as "not set" on one side and refuses on the other, so the sheet sends the shown number.
      current_priority: card.priority ?? 0,
      target_priority: card.suggested_priority as number,
    })),
  };
}

/**
 * The contract's status for "the write may or may not have landed, and reading it back failed".
 * The copy map and the outcome both key off this one name, so a contract rename is one line here.
 */
export const UNKNOWN_WRITE_STATUS = 'unknown' as const satisfies LendingWriteCardStatus;

/**
 * The five user-facing result shapes (AC-33 v1.0.1, 6.3) plus two server-side branches:
 * `needs_review` keeps the half-written buttons and adds a record warning, and `interrupted`
 * appears only in a stored adjustment record.
 */
export type ApplyOutcomeKind =
  | 'success'
  | 'partial'
  | 'unknown'
  | 'needs_review'
  | 'interrupted'
  | 'nothing'
  | 'skipped';

export function hasUnknownCard(response: LendingWriteResponse): boolean {
  return response.cards.some((card) => card.status === UNKNOWN_WRITE_STATUS);
}

export function isCardInEffect(card: LendingWriteCardResult): boolean {
  return card.status === 'applied' || card.status === 'already_applied';
}

export function isCardFailed(card: LendingWriteCardResult): boolean {
  return card.status === 'refused' || card.status === 'readback_mismatch' || card.status === 'record_failed';
}

/** True when something was written and nothing failed, was left unattempted or is uncertain. */
export function isWrittenWithoutFailures(response: LendingWriteResponse): boolean {
  if (hasUnknownCard(response)) return false;
  if (response.cards.some((card) => isCardFailed(card) || card.status === 'not_attempted')) return false;
  return response.cards.some(isCardInEffect);
}

export function applyOutcomeKind(response: LendingWriteResponse): ApplyOutcomeKind {
  if (response.result === 'needs_review') return 'needs_review';
  if (response.result === 'interrupted') return 'interrupted';
  if (hasUnknownCard(response)) return 'unknown';
  const isInEffect = response.cards.some(isCardInEffect);
  const isFailed = response.cards.some(isCardFailed);
  const isStopped = response.cards.some((card) => card.status === 'not_attempted');
  // A batch that only skipped cards during the pre-write check still reads as written: nothing
  // failed, so "写了一半" would overstate it (PRD v1.0.2, Q-6).
  if (isFailed || isStopped) return isInEffect ? 'partial' : 'nothing';
  if (isInEffect) return 'success';
  if (response.cards.some((card) => card.status.startsWith('skipped_'))) return 'skipped';
  return response.counts.failed > 0 ? 'nothing' : 'skipped';
}

/** How many later cards in the batch a one-card retry leaves untouched (PRD v1.0.2, Q-24). */
export function cardsBehindRetry(
  response: LendingWriteResponse,
  retried: LendingWriteCardResult,
): number {
  const index = response.cards.findIndex((card) => card.auth_index === retried.auth_index);
  if (index < 0) return 0;
  return response.cards.slice(index + 1).filter((card) => !isCardInEffect(card)).length;
}

export interface WriteFailureShape {
  code: string;
  /** The copy key for the refusal; the dialog localizes it. */
  messageKey: string;
  canRetry: boolean;
}

/**
 * A refused batch as the reader's next step, not as an HTTP status.
 *
 * A batch-level refusal wrote nothing, so every retryable branch can re-send the same list.
 * `lending_disabled` and `lending_managed_active` are races with a switch that moved after the
 * page loaded: the honest response is to re-read, not to offer the same click again (AC-50).
 */
export function writeFailureShape(code: string, status: number): WriteFailureShape {
  switch (code) {
    case 'write_busy':
      return { code, messageKey: 'quota.lending.apply.error.busy', canRetry: true };
    case 'lending_batch_busy':
      return { code, messageKey: 'quota.lending.apply.error.batch_busy', canRetry: true };
    case 'lending_disabled':
      return { code, messageKey: 'quota.lending.apply.error.disabled', canRetry: false };
    case 'lending_managed_active':
      return { code, messageKey: 'quota.lending.apply.error.managed_active', canRetry: false };
    case 'lending_record_failed':
      return { code, messageKey: 'quota.lending.apply.error.record_failed', canRetry: true };
    case 'revert_expired':
      return { code, messageKey: 'quota.lending.revert.expired', canRetry: false };
    case 'revert_not_allowed':
    case 'lending_batch_not_found':
      return { code, messageKey: 'quota.lending.apply.error.batch_gone', canRetry: false };
    case 'invalid_request':
      return { code, messageKey: 'quota.lending.apply.error.invalid', canRetry: false };
    default:
      return status === 0
        ? { code, messageKey: 'quota.lending.apply.error.network', canRetry: true }
        : { code, messageKey: 'quota.lending.apply.error.unknown', canRetry: true };
  }
}

/** The cards a retry should send again: the one attempted failure, or all of a fresh attempt. */
export function retryableCards(response: LendingWriteResponse): LendingWriteCardResult[] {
  return response.cards.filter((card) => (
    card.status === 'refused'
    || card.status === 'readback_mismatch'
    || card.status === 'record_failed'
    || card.status === UNKNOWN_WRITE_STATUS
  ));
}

function withWrittenPriority(card: LendingCard, newPriority: number | null): LendingCard {
  if (newPriority == null) return card;
  return {
    ...card,
    priority: newPriority,
    priority_known: true,
    priority_is_default: false,
    needs_change: card.suggested_priority === newPriority ? false : card.needs_change,
  };
}

function countedPool(pool: LendingPool): LendingPool {
  const needsChangeCount = pool.cards.filter((card) => (
    card.role === 'suggested' && card.needs_change === true
  )).length;
  return { ...pool, needs_change_count: needsChangeCount };
}

/**
 * Fold a batch's read-back numbers into the overview the page is showing.
 *
 * Only a card that is in effect moves, so a refused or skipped row keeps its old value and its
 * "set it" link. `already_applied` moves too: a retry may learn that the earlier uncertain write
 * did land, and the held payload must not keep showing the old number until the refetch lands.
 * The pool's revert fields come from the response, which is what makes the bar appear without a
 * second request (AC-34).
 */
export function mergeApplyIntoOverview(
  overview: LendingOverview | null | undefined,
  response: LendingWriteResponse,
): LendingOverview | null | undefined {
  if (!overview) return overview;
  const written = new Map<string, number | null>();
  for (const card of response.cards) {
    if (card.status === 'applied' || card.status === 'already_applied') {
      written.set(card.auth_index, card.new_priority);
    }
  }
  if (written.size === 0 && !response.revert) return overview;
  return {
    ...overview,
    pools: overview.pools.map((pool) => {
      if (pool.id !== response.pool_id) return pool;
      const cards = pool.cards.map((card) => (
        written.has(card.auth_index) ? withWrittenPriority(card, written.get(card.auth_index) ?? null) : card
      ));
      const revert = response.revert;
      return countedPool({
        ...pool,
        cards,
        ...(revert
          ? {
            revert_batch_id: revert.batch_id,
            revert_expires_at_ms: revert.expires_at_ms,
            revert_available: revert.available,
            revert_source: 'manual',
          }
          : {}),
      });
    }),
  };
}

/** Fold a revert's read-back numbers into the overview; the revert bar disappears on refetch. */
export function mergeRevertIntoOverview(
  overview: LendingOverview | null | undefined,
  response: LendingWriteResponse,
): LendingOverview | null | undefined {
  if (!overview) return overview;
  const written = new Map<string, number | null>();
  for (const card of response.cards) {
    if (card.status === 'applied' || card.status === 'already_applied') {
      written.set(card.auth_index, card.new_priority);
    }
  }
  if (written.size === 0) return overview;
  return {
    ...overview,
    pools: overview.pools.map((pool) => {
      if (pool.id !== response.pool_id) return pool;
      return countedPool({
        ...pool,
        cards: pool.cards.map((card) => (
          written.has(card.auth_index) ? withWrittenPriority(card, written.get(card.auth_index) ?? null) : card
        )),
      });
    }),
  };
}

