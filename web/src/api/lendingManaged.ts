import { requestResponse } from './client';
import type {
  LendingWriteCardResult,
  LendingWriteCardStatus,
  LendingWriteResponse,
} from './lendingWrite';
import type { LendingManagedState } from '../types/quota';

/**
 * The managed-lending endpoints from the second-phase contract, section 5.
 *
 * The page renders advice from the existing `GET /management/quota` response; only the status bar's
 * "last adjustment" and "next earliest" need the managed state object, and the settings page needs
 * the two settings fields. Each function returns the wire shape unchanged so a caller cannot mistake
 * a field for one the backend does not send.
 */

export type LendingManagedSwitchSource = 'web' | 'env_force_on' | 'env_force_off';
export type LendingManagedNotificationLevel = 'all' | 'pause_failure';

export interface LendingManagedAdjustmentCard {
  name: string;
  old_priority: number | null;
  new_priority: number | null;
}

export interface LendingManagedLastAdjustment {
  occurred_at_ms: number;
  batch_id: string;
  /** Who wrote it: the loop itself, or an operator button. */
  source: 'manual' | 'auto';
  /** The batch's own sentence, for the records list; the bar shows the card moves instead. */
  reason: string;
  cards: LendingManagedAdjustmentCard[];
}

/**
 * The numbers a reason code's sentence needs, per contract 5.1. The backend omits fields the
 * reason does not use, so every member is optional.
 */
export interface LendingManagedReasonValues {
  card_name?: string;
  auth_index?: string;
  current_priority?: number | null;
  last_set_priority?: number | null;
  target_priority?: number | null;
  daily_count?: number;
  /** `daily_limit` only: the configured cap that stopped the card, omitted by a payload stored before it travelled with the pause. */
  daily_limit?: number;
  error_code?: string;
}

/** One provider's managed state, exactly as `GET /management/quota/lending/managed` returns it. */
export interface LendingManagedStatus {
  provider: string;
  state: LendingManagedState;
  reason_code: string;
  reason: string;
  reason_values?: LendingManagedReasonValues;
  since_ms: number;
  last_adjustment: LendingManagedLastAdjustment | null;
  next_earliest_ms: number | null;
  daily_limit_reached: boolean;
}

export interface LendingManagedListResponse {
  providers: LendingManagedStatus[];
}

/**
 * One card in a join request; `name` is the CPA file name the gateway addresses, not the display
 * name. The card names the pool it belongs to because one join covers several pools (contract 5.3);
 * a join always configures first, so there is no request-level switch for it.
 */
export interface LendingManagedCardRequest {
  pool_id: string;
  auth_index: string;
  name: string;
  current_priority: number | null;
  target_priority: number;
}

export interface LendingManagedJoinRequest {
  cards: LendingManagedCardRequest[];
}

/**
 * Contract 5.3 says a join's `applies[]` entry has the batch-response shape from 2.2, so this is
 * that one type rather than a copy that can drift when a result class is added.
 */
export type LendingApplyCardStatus = LendingWriteCardStatus;
export type LendingApplyCardResult = LendingWriteCardResult;
export type LendingApplyResponse = LendingWriteResponse;

export interface LendingManagedJoinResponse {
  managed: LendingManagedStatus;
  /**
   * One entry per pool the configure-first step actually attempted, in order. A provider may have
   * several pools, so this is a list; an empty list means no card needed writing.
   */
  applies: LendingApplyResponse[];
}

export interface LendingManagedExitResponse {
  managed: LendingManagedStatus;
}

export interface LendingAdjustmentItem {
  id: number;
  occurred_at_ms: number;
  completed_at_ms: number;
  source: 'manual' | 'auto';
  action: 'write' | 'revert';
  pool_id: string;
  provider: string;
  auth_index: string;
  name: string;
  display_name?: string;
  old_priority: number | null;
  new_priority: number | null;
  reason: string;
  /** `in_progress` is a stored attempt whose batch is still running (contract, record projection). */
  result: 'success' | 'failure' | 'uncertain' | 'in_progress';
  error_code: string;
  batch_id: string;
}

export interface LendingAdjustmentsPage {
  items: LendingAdjustmentItem[];
  next_cursor: string;
}

export interface LendingAdjustmentsQuery {
  limit?: number;
  cursor?: string;
  source?: 'manual' | 'auto';
  provider?: string;
  pool_id?: string;
}

export interface LendingManagedSettings {
  enabled: boolean;
  enabled_source: LendingManagedSwitchSource;
  /** The web-saved value: with a deployment force-on, `enabled` is true while this stays false. */
  web_enabled: boolean;
  notification_level: LendingManagedNotificationLevel;
}

async function readJson<T>(path: string, init: RequestInit = {}): Promise<T> {
  const response = await requestResponse(path, init);
  return (await response.json()) as T;
}

function writeJson<T>(path: string, method: 'POST' | 'PUT' | 'DELETE', body?: unknown): Promise<T> {
  return readJson<T>(path, body === undefined
    ? { method }
    : { method, body: JSON.stringify(body) });
}

const MANAGED_PATH = '/management/quota/lending/managed';

export function fetchLendingManaged(): Promise<LendingManagedListResponse> {
  return readJson<LendingManagedListResponse>(MANAGED_PATH);
}

export function joinLendingManaged(provider: string, body: LendingManagedJoinRequest): Promise<LendingManagedJoinResponse> {
  return writeJson<LendingManagedJoinResponse>(
    `${MANAGED_PATH}/providers/${encodeURIComponent(provider)}`,
    'POST',
    body,
  );
}

export function exitLendingManaged(provider: string): Promise<LendingManagedExitResponse> {
  return writeJson<LendingManagedExitResponse>(
    `${MANAGED_PATH}/providers/${encodeURIComponent(provider)}`,
    'DELETE',
  );
}

export function pauseLendingManaged(provider: string): Promise<LendingManagedExitResponse> {
  return writeJson<LendingManagedExitResponse>(
    `${MANAGED_PATH}/providers/${encodeURIComponent(provider)}/pause`,
    'POST',
  );
}

export function resumeLendingManaged(provider: string): Promise<LendingManagedExitResponse> {
  return writeJson<LendingManagedExitResponse>(
    `${MANAGED_PATH}/providers/${encodeURIComponent(provider)}/resume`,
    'POST',
  );
}

export function pauseAllLendingManaged(): Promise<LendingManagedListResponse> {
  return writeJson<LendingManagedListResponse>(`${MANAGED_PATH}/pause-all`, 'POST');
}

export function fetchLendingAdjustments(query: LendingAdjustmentsQuery = {}): Promise<LendingAdjustmentsPage> {
  const search = new URLSearchParams();
  if (query.limit !== undefined) search.set('limit', String(query.limit));
  if (query.cursor) search.set('cursor', query.cursor);
  if (query.source) search.set('source', query.source);
  if (query.provider) search.set('provider', query.provider);
  if (query.pool_id) search.set('pool_id', query.pool_id);
  const suffix = search.size > 0 ? `?${search.toString()}` : '';
  return readJson<LendingAdjustmentsPage>(`/management/quota/lending/adjustments${suffix}`);
}

export function fetchLendingManagedSettings(): Promise<LendingManagedSettings> {
  return readJson<LendingManagedSettings>('/management/quota/lending/settings');
}

export function saveLendingManagedSettings(
  settings: Pick<LendingManagedSettings, 'enabled' | 'notification_level'>,
): Promise<LendingManagedSettings> {
  return writeJson<LendingManagedSettings>('/management/quota/lending/settings', 'PUT', settings);
}
