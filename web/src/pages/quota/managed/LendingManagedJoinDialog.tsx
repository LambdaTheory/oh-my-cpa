import React from 'react';
import { Button, Modal } from 'antd';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { apiErrorCode } from '../../../api/client';
import {
  joinLendingManaged,
  type LendingApplyResponse,
  type LendingManagedJoinResponse,
} from '../../../api/lendingManaged';
import { useToast } from '../../../components/feedback';
import { useIsNarrowViewport } from '../../../hooks/useIsNarrowViewport';
import { useT, type TFunc } from '../../../i18n';
import type { LendingPool } from '../../../types/quota';
import {
  applyOutcomeKind,
  hasUnknownCard,
  isWrittenWithoutFailures,
} from '../apply/lendingWriteModel';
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
 * operator can check it against the page without leaving the dialog.
 */
export function LendingManagedJoinDialog({ open, provider, pools, onClose }: LendingManagedJoinDialogProps) {
  const t = useT();
  const toast = useToast();
  const isNarrow = useIsNarrowViewport();
  const queryClient = useQueryClient();
  const [result, setResult] = React.useState<LendingManagedJoinResponse | null>(null);
  const cards = React.useMemo(() => collectJoinCards(pools), [pools]);

  const invalidate = React.useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ['management-quota'] });
    void queryClient.invalidateQueries({ queryKey: ['lending-managed'] });
  }, [queryClient]);

  const mutation = useMutation({
    mutationFn: () => joinLendingManaged(provider, { configure_first: true, cards }),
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

  const isWriting = mutation.isPending;
  const close = () => {
    if (isWriting) return;
    setResult(null);
    onClose();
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
      footer={result ? (
        <Button onClick={close}>{t('common.close')}</Button>
      ) : (
        <div className={styles.actions} style={{ justifyContent: 'flex-end' }}>
          <Button block={isNarrow} onClick={close} disabled={isWriting}>{t('common.cancel')}</Button>
          <Button
            block={isNarrow}
            type="primary"
            loading={isWriting}
            onClick={() => mutation.mutate()}
            data-lending-managed-join-confirm="true"
          >
            {t('quota.lending.managed.join_confirm')}
          </Button>
        </div>
      )}
      data-lending-managed-join-dialog="true"
    >
      <p className={styles['join-empty']}>{t('quota.lending.managed.join_all_pools', { provider })}</p>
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
      {isWriting && <p className={styles.progress} data-lending-managed-join-progress="true">{t('quota.lending.managed.join_writing')}</p>}
      {result && (
        <div className={styles['join-block']} data-lending-managed-join-result="true">
          <h4 className={styles['join-heading']}>{t('quota.lending.managed.join_not_started')}</h4>
          {result.applies.length === 0 ? (
            <p className={styles['join-empty']}>{t('quota.lending.managed.apply_nothing')}</p>
          ) : (
            result.applies.map((entry) => {
              const pool = pools.find((value) => value.id === entry.pool_id);
              const kind = applyOutcomeKind(entry);
              return (
                <section
                  key={entry.pool_id}
                  data-lending-managed-join-result-pool={entry.pool_id}
                  data-lending-managed-result={kind}
                >
                  <p className={styles['join-heading']}>{pool?.plan_label ?? entry.pool_id}</p>
                  <p className={styles['result-head']} data-lending-managed-result-title={kind}>
                    {applyResultTitle(entry, t)}
                  </p>
                  <WriteResultRows cards={entry.cards} t={t} flow="apply" />
                </section>
              );
            })
          )}
        </div>
      )}
    </Modal>
  );
}
