import React from 'react';
import { Button } from 'antd';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { apiErrorCode } from '../../../api/client';
import {
  exitLendingManaged,
  pauseLendingManaged,
  resumeLendingManaged,
  type LendingManagedStatus,
} from '../../../api/lendingManaged';
import { Tag, type TagTone } from '../../../components/common/Tag';
import { useToast } from '../../../components/feedback';
import { useT } from '../../../i18n';
import type { LendingPool } from '../../../types/quota';
import { formatShortDateTime } from '../quotaFormat';
import { LendingRevertDialog } from '../apply/LendingRevertDialog';
import {
  isHaltedState,
  isManagedState,
  managedCardLineText,
  managedErrorText,
  managedReasonText,
  managedStateLabel,
  managedStateOf,
} from './managedCopy';
import { LendingManagedExitDialog } from './LendingManagedExitDialog';
import { LendingManagedRecords } from './LendingManagedRecords';
import { LENDING_MANAGED_QUERY_KEY, useLendingManagedList } from './useLendingManagedList';
import styles from './LendingManaged.module.css';

interface LendingManagedStatusBarProps {
  pool: LendingPool;
  /** The web master switch: with it off, "Resume" and "Retry" cannot run, but pausing and leaving can. */
  writeEnabled: boolean;
}

const STATE_TONES: Record<'running' | 'idle' | 'paused' | 'failed', TagTone> = {
  running: 'success',
  idle: 'neutral',
  paused: 'warn',
  failed: 'danger',
};

/**
 * While running, these reasons answer "why is this round not adjusting?" and belong beside the
 * next-earliest bound (PRD v1.0.3, AC-40). `joined`/`adjusted` only name how the state was reached,
 * so repeating them every round would be noise.
 */
const RUNNING_REASON_CODES = new Set(['awaiting_next_reading', 'pool_interval', 'write_busy']);

type ManagedAction = 'pause' | 'resume' | 'exit';

const ACTION_SUCCESS_KEYS: Record<ManagedAction, string> = {
  pause: 'quota.lending.managed.action_paused',
  resume: 'quota.lending.managed.action_resumed',
  exit: 'quota.lending.managed.action_exited',
};

/**
 * The one line under a managed pool's header.
 *
 * A pool that is not managed renders nothing and asks for nothing: the status object is a managed
 * provider's own read, and an unmanaged pool has no use for it.
 */
export function LendingManagedStatusBar(props: LendingManagedStatusBarProps) {
  if (!isManagedState(managedStateOf(props.pool))) return null;
  return <StatusBarBody {...props} />;
}

/** The bar itself: four states, the actions each allows, and the records fold. */
function StatusBarBody({ pool, writeEnabled }: LendingManagedStatusBarProps) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [isRecordsOpen, setIsRecordsOpen] = React.useState(false);
  const [isExitOpen, setIsExitOpen] = React.useState(false);
  const [revertBatchId, setRevertBatchId] = React.useState<string | null>(null);
  const managedQuery = useLendingManagedList();
  const status: LendingManagedStatus | undefined = managedQuery.data?.providers
    .find((entry) => entry.provider === pool.provider);
  // The managed list is per provider, the pool carries the same state; preferring the list keeps
  // every pool of one provider saying the same thing even if a pool payload lagged a refresh.
  const state = status?.state ?? managedStateOf(pool);

  const mutation = useMutation({
    mutationFn: (action: ManagedAction) => {
      if (action === 'pause') return pauseLendingManaged(pool.provider);
      if (action === 'resume') return resumeLendingManaged(pool.provider);
      return exitLendingManaged(pool.provider);
    },
    onSuccess: (_response, action) => {
      void queryClient.invalidateQueries({ queryKey: ['management-quota'] });
      void queryClient.invalidateQueries({ queryKey: LENDING_MANAGED_QUERY_KEY });
      void queryClient.invalidateQueries({ queryKey: ['lending-managed-adjustments', pool.provider] });
      toast.success(t(ACTION_SUCCESS_KEYS[action]));
      if (action === 'exit') setIsExitOpen(false);
    },
    onError: (error) => {
      const code = apiErrorCode(error);
      if (code === 'lending_disabled' || code === 'lending_not_managed') {
        toast.warning(managedErrorText(code, t) ?? t('quota.lending.managed.action_failed'));
        void queryClient.invalidateQueries({ queryKey: ['management-quota'] });
        void queryClient.invalidateQueries({ queryKey: LENDING_MANAGED_QUERY_KEY });
        return;
      }
      const text = managedErrorText(code, t);
      if (text) {
        toast.warning(text);
        return;
      }
      toast.error(t('quota.lending.managed.action_failed'), { error });
    },
  });

  // Every hook runs before this point: the bar's visibility follows the state, but a conditional
  // return above the mutation would change the hook order when a provider drops out of the list.
  if (!isManagedState(state)) return null;

  const isBusy = mutation.isPending;
  const last = status?.last_adjustment;
  const reasonCode = status?.reason_code ?? pool.managed_reason_code;
  const reasonText = isHaltedState(state) || (state === 'running' && RUNNING_REASON_CODES.has(reasonCode ?? ''))
    ? managedReasonText(reasonCode, status?.reason_values, writeEnabled, t)
    : undefined;
  // The newest reading is the bar's answer to "what did it last change". Before the first
  // adjustment there is no such answer, and an empty "Last: none" row would be noise (PRD 6.4).
  const lastText = last
    ? t('quota.lending.managed.last', {
      time: formatShortDateTime(last.occurred_at_ms),
      cards: last.cards.map((card) => managedCardLineText({
        // `last_adjustment.cards[]` carries only the CPA file name; the pool's own cards know the
        // name the page shows, so look it up and fall back to the file name when this pool has no
        // such card (contract 5.1, F-3).
        name: pool.cards.find((entry) => entry.name === card.name)?.display_name || card.name,
        oldPriority: card.old_priority,
        newPriority: card.new_priority,
      }, t)).join(t('quota.lending.list_separator')),
    })
    : null;

  return (
    <section className={styles.bar} data-lending-managed-bar={state} data-lending-managed-provider={pool.provider}>
      <div className={styles['bar-head']}>
        <Tag tone={STATE_TONES[state]} data-lending-managed-state-label={state}>
          {managedStateLabel(state, t)}
        </Tag>
        <span className={styles['bar-summary']}>
          {state === 'idle' ? t('quota.lending.managed.idle_note') : (
            <>
              {state === 'running' && lastText && <span className={styles.moves}>{lastText}</span>}
              {state === 'running' && status?.next_earliest_ms != null && (
                <span>
                  {lastText ? ' · ' : null}
                  {t('quota.lending.managed.next_earliest', { time: formatShortDateTime(status.next_earliest_ms) })}
                </span>
              )}
              {reasonText && (
                <span data-lending-managed-reason={reasonCode}>
                  {state === 'running' && (lastText || status?.next_earliest_ms != null) ? ' · ' : null}
                  {reasonText}
                </span>
              )}
            </>
          )}
        </span>
      </div>
      <div className={styles['bar-actions']}>
        <Button
          size="small"
          onClick={() => setIsRecordsOpen((open) => !open)}
          aria-expanded={isRecordsOpen}
          data-lending-managed-action="records"
        >
          {t('quota.lending.managed.records')}
        </Button>
        {(state === 'running' || state === 'idle') && (
          <Button
            size="small"
            disabled={isBusy}
            onClick={() => mutation.mutate('pause')}
            data-lending-managed-action="pause"
          >
            {t('quota.lending.managed.pause')}
          </Button>
        )}
        {state === 'paused' && (
          <Button
            size="small"
            disabled={!writeEnabled || isBusy}
            onClick={() => mutation.mutate('resume')}
            data-lending-managed-action="resume"
          >
            {t('quota.lending.managed.resume')}
          </Button>
        )}
        {state === 'failed' && (
          <Button
            size="small"
            disabled={!writeEnabled || isBusy}
            onClick={() => mutation.mutate('resume')}
            data-lending-managed-action="retry"
          >
            {t('quota.lending.managed.retry')}
          </Button>
        )}
        {state === 'failed' && writeEnabled && pool.revert_available && pool.revert_batch_id && (
          <Button
            size="small"
            disabled={isBusy}
            onClick={() => setRevertBatchId(pool.revert_batch_id ?? null)}
            data-lending-managed-action="revert"
          >
            {t('quota.lending.managed.revert_last')}
          </Button>
        )}
        <Button
          size="small"
          disabled={isBusy}
          onClick={() => setIsExitOpen(true)}
          data-lending-managed-action="exit"
        >
          {t('quota.lending.managed.exit')}
        </Button>
      </div>
      {isRecordsOpen && <LendingManagedRecords provider={pool.provider} />}
      <LendingManagedExitDialog
        open={isExitOpen}
        provider={pool.provider}
        isExiting={isBusy}
        onCancel={() => { if (!isBusy) setIsExitOpen(false); }}
        onConfirm={() => mutation.mutate('exit')}
      />
      {revertBatchId && (
        <LendingRevertDialog
          batchId={revertBatchId}
          open
          onClose={() => setRevertBatchId(null)}
          onReverted={() => {
            void queryClient.invalidateQueries({ queryKey: ['management-quota'] });
            void queryClient.invalidateQueries({ queryKey: LENDING_MANAGED_QUERY_KEY });
          }}
        />
      )}
    </section>
  );
}
