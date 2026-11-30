import React from 'react';
import { Button, Modal } from 'antd';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { apiErrorCode } from '../../../api/client';
import {
  joinLendingManaged,
  type LendingApplyResponse,
  type LendingManagedJoinResponse,
} from '../../../api/lendingManaged';
import { useLendingApplyMutation } from '../../../api/lendingWrite';
import { useToast } from '../../../components/feedback';
import { useIsNarrowViewport } from '../../../hooks/useIsNarrowViewport';
import { useT, type TFunc } from '../../../i18n';
import type { LendingPool } from '../../../types/quota';
import {
  applyOutcomeKind,
  hasUnknownCard,
  isWrittenWithoutFailures,
  retryableCards,
} from '../apply/lendingWriteModel';
import { LendingRevertDialog } from '../apply/LendingRevertDialog';
import { describeWriteFailure } from '../apply/LendingApplyDialog';
import { WriteResultRows } from '../apply/LendingWriteResult';
import { collectJoinCards, findJoinCardPool, joinRowText, managedErrorText } from './managedCopy';
import styles from './LendingManaged.module.css';

interface LendingManagedJoinDialogProps {
  open: boolean;
  provider: string;
  pools: LendingPool[];
  onClose: () => void;
}

/**
 * A pool's outcome in the five categories the manual apply dialog names (AC-33, 6.3), worded with
 * that dialog's own copy so one write reads the same whichever surface started it - including the
 * uncertain batch, which must not be called a failure.
 */
function applyResultTitle(entry: LendingApplyResponse, t: TFunc): string {
  const kind = applyOutcomeKind(entry);
  if (kind === 'success') return t('quota.lending.apply.result.success_title');
  if (kind === 'unknown' || (kind === 'needs_review' && hasUnknownCard(entry))) {
    return entry.counts.applied > 0
      ? t('quota.lending.apply.result.unknown_title', {
        written: entry.counts.applied,
        next: entry.counts.applied + 1,
      })
      : t('quota.lending.apply.result.unknown_title_first');
  }
  if (kind === 'needs_review') {
    return isWrittenWithoutFailures(entry)
      ? t('quota.lending.apply.result.success_title')
      : t('quota.lending.apply.result.partial_title', {
        written: entry.counts.applied,
        next: entry.counts.applied + 1,
      });
  }
  if (kind === 'interrupted') return t('quota.lending.apply.result.interrupted_title');
  if (kind === 'partial') {
    return t('quota.lending.apply.result.partial_title', {
      written: entry.counts.applied,
      next: entry.counts.applied + 1,
    });
  }
  if (kind === 'skipped') return t('quota.lending.apply.result.skipped_title');
  return t('quota.lending.apply.result.failed_title');
}

/**
 * The confirmation that turns a provider's credentials over to OMC.
 *
 * It says, in three plain columns, what OMC will and will not do, then lists the cards the
 * configure-first step will write. The list is the same "now -> target" the pool rows show, so the
 * operator can check it against the page without leaving the dialog. When the configure-first write
 * does not start managed mode, its result page offers the same next steps the apply dialog's does
 * (AC-33 / AC-38): leave, undo what was written, retry a failed pool, or review the list again.
 */
export function LendingManagedJoinDialog({ open, provider, pools, onClose }: LendingManagedJoinDialogProps) {
  const t = useT();
  const toast = useToast();
  const isNarrow = useIsNarrowViewport();
  const queryClient = useQueryClient();
  const [result, setResult] = React.useState<LendingManagedJoinResponse | null>(null);
  // A retry on the result page is a plain apply, never a second join: PRD 6.3 says a configure-first
  // retry that succeeds must not turn managed mode on by itself, and the apply path simply cannot.
  const [retry, setRetry] = React.useState<{ poolId: string; response: LendingApplyResponse } | null>(null);
  const [revertBatchId, setRevertBatchId] = React.useState<string | null>(null);
  const cards = React.useMemo(() => collectJoinCards(pools), [pools]);
  const applyMutation = useLendingApplyMutation();
  // A ref, not `isPending`: two clicks can land before the first mutation's state reaches a render,
  // and the second request would be refused as already-managed with an error toast (F-16).
  const isJoiningRef = React.useRef(false);

  const invalidate = React.useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ['management-quota'] });
    void queryClient.invalidateQueries({ queryKey: ['lending-managed'] });
  }, [queryClient]);

  const mutation = useMutation({
    mutationFn: () => joinLendingManaged(provider, { cards }),
    onSettled: () => {
      isJoiningRef.current = false;
    },
    onSuccess: (response) => {
      // The backend only leaves `not_managed` when every attempted pool wrote in full; a partial
      // run keeps the provider unmanaged and hands back the per-pool batches.
      const started = response.managed?.state !== 'not_managed';
      invalidate();
      if (started) {
        toast.success(t('quota.lending.managed.join_started'));
        setResult(null);
        onClose();
        return;
      }
      setResult(response);
    },
    onError: (error) => {
      const code = apiErrorCode(error);
      if (code === 'lending_disabled') {
        toast.warning(t('quota.lending.managed.master_switch_off_notice'));
        invalidate();
        onClose();
        return;
      }
      if (code === 'lending_already_managed') {
        toast.warning(t('quota.lending.managed.already_managed'));
        invalidate();
        onClose();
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

  const isWriting = mutation.isPending || applyMutation.isPending;
  const join = () => {
    if (isJoiningRef.current) return;
    isJoiningRef.current = true;
    mutation.mutate();
  };
  const close = () => {
    if (isWriting) return;
    setResult(null);
    setRetry(null);
    onClose();
  };
  const reviewAgain = () => {
    invalidate();
    setResult(null);
    setRetry(null);
  };
  const retryEntry = async (entry: LendingApplyResponse) => {
    const retryable = retryableCards(entry);
    if (retryable.length === 0) return;
    try {
      const response = await applyMutation.mutateAsync({
        pool_id: entry.pool_id,
        cards: retryable.map((card) => ({
          auth_index: card.auth_index,
          name: card.name,
          // Same rule as the apply retry: the page shows 0 for an unset priority (AC-20), so the
          // retry sends 0 rather than the null the write endpoint refuses.
          current_priority: card.old_priority ?? 0,
          target_priority: card.target_priority,
        })),
      });
      setRetry({ poolId: entry.pool_id, response });
    } catch (error) {
      toast.error(describeWriteFailure(error, t).title, { error });
    }
  };

  const poolLabel = (poolId: string) => pools.find((pool) => pool.id === poolId)?.plan_label ?? poolId;
  // A retry replaces only the batch it re-ran; the other pools keep the result they already showed.
  const entries = React.useMemo(() => {
    if (!result) return [];
    if (!retry) return result.applies;
    return result.applies.map((entry) => (entry.pool_id === retry.poolId ? retry.response : entry));
  }, [result, retry]);
  const retryTarget = entries.find((entry) => retryableCards(entry).length > 0) ?? null;
  const revertTarget = entries.find((entry) => entry.revert?.available === true) ?? null;
  const revertSourceId = revertTarget?.revert?.batch_id ?? null;
  const hasWritten = entries.some((entry) => {
    const kind = applyOutcomeKind(entry);
    return kind !== 'skipped' && kind !== 'nothing';
  });

  const footer = (() => {
    if (isWriting) return null;
    if (!result) {
      return (
        <div className={styles.actions} style={{ justifyContent: 'flex-end' }}>
          <Button block={isNarrow} onClick={close}>{t('common.cancel')}</Button>
          <Button
            block={isNarrow}
            type="primary"
            loading={mutation.isPending}
            disabled={mutation.isPending}
            onClick={join}
            data-lending-managed-join-confirm="true"
          >
            {t('quota.lending.managed.join_confirm')}
          </Button>
        </div>
      );
    }
    return (
      <div className={styles.actions} style={{ justifyContent: 'flex-end' }}>
        {hasWritten && (
          <Button block={isNarrow} onClick={close}>{t('quota.lending.apply.result.leave')}</Button>
        )}
        {revertSourceId && (
          <Button block={isNarrow} onClick={() => setRevertBatchId(revertSourceId)}>
            {t('quota.lending.apply.result.revert_written')}
          </Button>
        )}
        {retryTarget && (
          <Button block={isNarrow} type="primary" onClick={() => { void retryEntry(retryTarget); }}>
            {t(applyOutcomeKind(retryTarget) === 'unknown' || hasUnknownCard(retryTarget)
              ? 'quota.lending.apply.result.retry_this'
              : 'quota.lending.apply.result.retry_one')}
          </Button>
        )}
        <Button block={isNarrow} onClick={reviewAgain}>{t('quota.lending.apply.result.review')}</Button>
      </div>
    );
  })();

  const renderPoolResult = (entry: LendingApplyResponse) => {
    const kind = applyOutcomeKind(entry);
    return (
      <section
        key={entry.pool_id}
        data-lending-managed-join-result-pool={entry.pool_id}
        data-lending-managed-result={kind}
      >
        <p className={styles['join-heading']}>{poolLabel(entry.pool_id)}</p>
        <p className={styles['result-head']} data-lending-managed-result-title={kind}>
          {applyResultTitle(entry, t)}
        </p>
        <WriteResultRows cards={entry.cards} t={t} flow="apply" />
      </section>
    );
  };

  return (
    <Modal
      open={open}
      title={t('quota.lending.managed.join_title', { provider })}
      onCancel={close}
      closable={!isWriting}
      mask={{ closable: false }}
      keyboard={!isWriting}
      destroyOnHidden
      width={isNarrow ? '100%' : 680}
      footer={footer}
      data-lending-managed-join-dialog="true"
    >
      <p className={styles['join-empty']}>{t('quota.lending.managed.join_all_pools', { provider })}</p>
      {!result && (
        <>
          <div className={styles['join-columns']}>
            <section>
              <h4 className={styles['join-column-title']}>{t('quota.lending.managed.will_title')}</h4>
              <p className={styles['join-column-body']}>{t('quota.lending.managed.will_body')}</p>
            </section>
            <section>
              <h4 className={styles['join-column-title']}>{t('quota.lending.managed.wont_title')}</h4>
              <p className={styles['join-column-body']}>{t('quota.lending.managed.wont_body')}</p>
            </section>
            <section>
              <h4 className={styles['join-column-title']}>{t('quota.lending.managed.anytime_title')}</h4>
              <p className={styles['join-column-body']}>{t('quota.lending.managed.anytime_body')}</p>
            </section>
          </div>
          <div className={styles['join-block']}>
            <h4 className={styles['join-heading']}>{t('quota.lending.managed.configure_title')}</h4>
            {cards.length === 0 ? (
              <p className={styles['join-empty']}>{t('quota.lending.managed.configure_none')}</p>
            ) : (
              <ul className={styles['join-list']}>
                {cards.map((card) => {
                  const pool = findJoinCardPool(pools, card.auth_index);
                  return (
                    <li key={card.auth_index} className={styles['join-row']} data-lending-managed-join-card={card.auth_index}>
                      {pool ? joinRowText(pool, card.auth_index, t) : card.name}
                    </li>
                  );
                })}
              </ul>
            )}
          </div>
        </>
      )}
      {isWriting && (
        <p className={styles.progress} data-lending-managed-join-progress="true">{t('quota.lending.managed.join_writing')}</p>
      )}
      {result && (
        <div className={styles['join-block']} data-lending-managed-join-result="true">
          <h4 className={styles['join-heading']}>{t('quota.lending.managed.join_not_started')}</h4>
          {entries.length === 0 ? (
            <p className={styles['join-empty']}>{t('quota.lending.managed.apply_nothing')}</p>
          ) : (
            entries.map(renderPoolResult)
          )}
        </div>
      )}
      {revertBatchId && (
        <LendingRevertDialog
          batchId={revertBatchId}
          open
          onClose={() => setRevertBatchId(null)}
          onReverted={invalidate}
        />
      )}
    </Modal>
  );
}
