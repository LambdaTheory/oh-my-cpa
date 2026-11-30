import { useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { requestResponse } from './client';

/**
 * The lending write contract: apply a pool's recommendation, preview a revert, revert it.
 *
 * The page never assembles a PATCH body itself. It sends the numbers it showed, and the server
 * recomputes the suggestion and writes only the priority; `target_priority` here is a check, not
 * the value written.
 */

export interface LendingApplyCardRequest {
  auth_index: string;
  /** The CPA credential file name, which is what the write addresses. */
  name: string;
  /** The number the confirmation sheet showed as "now"; `null` means "not set". */
  current_priority: number | null;
  /** The number the confirmation sheet showed as "set to". */
  target_priority: number;
}

export interface LendingApplyRequest {
  pool_id: string;
  cards: LendingApplyCardRequest[];
}

/** Stable per-card outcome; the console maps it to copy and never parses `message`. */
export type LendingWriteCardStatus =
  | 'applied'
  | 'already_applied'
  | 'skipped_changed'
  | 'skipped_advice_changed'
  | 'skipped_not_eligible'
  | 'refused'
  | 'readback_mismatch'
  | 'record_failed'
  | 'unknown'
  | 'not_attempted';

export interface LendingWriteCardResult {
  auth_index: string;
  name: string;
  /** The page's name for the card; the backend sends the CPA file name in `name` beside it. */
  display_name?: string;
  status: LendingWriteCardStatus;
  /** Read before writing; `null` means CPA had no explicit priority (equivalent to 0). */
  old_priority: number | null;
  target_priority: number;
  /** What reading back returned; `null` when the card was not written or could not be read. */
  new_priority: number | null;
  error_code: string;
  message: string;
}

export interface LendingBatchCounts {
  requested: number;
  applied: number;
  failed: number;
  skipped: number;
  not_attempted: number;
}

export interface LendingBatchRevert {
  available: boolean;
  batch_id: string;
  expires_at_ms: number;
}

/**
 * `interrupted` only appears in an adjustment record for a batch the startup sweep closed;
 * `needs_review` is a live response where cards were written but the snapshot was not recorded.
 */
export type LendingBatchResult =
  | 'success'
  | 'partial'
  | 'nothing_written'
  | 'interrupted'
  | 'needs_review';

export interface LendingWriteResponse {
  batch_id: string;
  /** Present on a revert: the batch being reverted. */
  revert_of_batch_id?: string;
  pool_id: string;
  provider: string;
  source: 'manual' | 'auto';
  result: LendingBatchResult;
  /** Batch-level reason when `result == "nothing_written"`. */
  reason_code?: string;
  counts: LendingBatchCounts;
  cards: LendingWriteCardResult[];
  /** Present when at least one card was written; `available` is what the bar keys on. */
  revert?: LendingBatchRevert | null;
}

export type LendingRevertPreviewStatus =
  | 'restore'
  | 'skipped_changed'
  | 'already_restored'
  | 'skipped_missing'
  | 'skipped_not_written'
  | 'skipped_expired';

export interface LendingRevertPreviewCard {
  auth_index: string;
  name: string;
  /** The page's name for the card; falls back to `name` when an older payload omits it. */
  display_name?: string;
  status: LendingRevertPreviewStatus;
  current_priority: number | null;
  restore_priority: number | null;
  message: string;
}

export interface LendingRevertPreview {
  batch_id: string;
  pool_id: string;
  provider: string;
  expires_at_ms: number;
  expired: boolean;
  restorable_count: number;
  cards: LendingRevertPreviewCard[];
}

async function readJson<T>(path: string, method: 'GET' | 'POST', body?: unknown): Promise<T> {
  const response = await requestResponse(path, {
    method,
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  return response.json() as Promise<T>;
}

export function applyLendingRecommendation(payload: LendingApplyRequest): Promise<LendingWriteResponse> {
  return readJson('/management/quota/lending/apply', 'POST', payload);
}

export function getLendingRevertPreview(batchId: string): Promise<LendingRevertPreview> {
  return readJson(`/management/quota/lending/batches/${encodeURIComponent(batchId)}/revert`, 'GET');
}

export function revertLendingBatch(batchId: string): Promise<LendingWriteResponse> {
  return readJson(`/management/quota/lending/batches/${encodeURIComponent(batchId)}/revert`, 'POST', {});
}

/**
 * The one query the page re-reads after a write. Both hooks invalidate it, and the caller also
 * patches the held payload with the read-back numbers so the screen agrees before the refetch
 * lands (AC-34). A refused batch invalidates too: the refusal is a switch that moved after the
 * page loaded, so the next read is what tells the page to hide its controls (AC-50).
 */
export const LENDING_QUOTA_QUERY_KEY = ['management-quota'] as const;

function reReadQuota(queryClient: QueryClient) {
  void queryClient.invalidateQueries({ queryKey: LENDING_QUOTA_QUERY_KEY });
}

export function useLendingApplyMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: applyLendingRecommendation,
    onSettled: () => reReadQuota(queryClient),
  });
}

export function useLendingRevertPreviewMutation() {
  return useMutation({ mutationFn: getLendingRevertPreview });
}

export function useLendingRevertMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: revertLendingBatch,
    onSettled: () => reReadQuota(queryClient),
  });
}
