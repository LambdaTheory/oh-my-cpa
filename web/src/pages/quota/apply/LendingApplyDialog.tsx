import React from 'react';
import { Button, Modal, Spin } from 'antd';
import { ApiError, apiErrorCode } from '../../../api/client';
import type { LendingApplyRequest, LendingWriteResponse } from '../../../api/lendingWrite';
import { useLendingApplyMutation } from '../../../api/lendingWrite';
import { useT } from '../../../i18n';
import type { TFunc } from '../../../i18n';
import { Notice } from '../../../components/feedback';
import type { LendingPool } from '../../../types/quota';
import { lendingCardName, lendingHoldLabel, lendingPriorityText } from '../lendingAdvice';
import {
  applyOutcomeKind,
  buildApplyRequest,
  cardsBehindRetry,
  hasUnknownCard,
  isWrittenWithoutFailures,
  retryableCards,
  skippedRewriteCards,
  writableCards,
  writeFailureShape,
} from './lendingWriteModel';
import { WriteResultRows } from './LendingWriteResult';
import styles from './LendingApply.module.css';

export interface WriteFailure {
  code: string;
  title: string;
  canRetry: boolean;
}

export function describeWriteFailure(err: unknown, t: TFunc): WriteFailure {
  const shape = writeFailureShape(apiErrorCode(err), err instanceof ApiError ? err.status : 0);
  return { code: shape.code, title: t(shape.messageKey), canRetry: shape.canRetry };
}

const BATCH_REASON_KEYS: Record<string, string> = {
  advice_unavailable: 'quota.lending.apply.reason.advice_unavailable',
  gateway_unavailable: 'quota.lending.apply.reason.gateway_unavailable',
  record_unavailable: 'quota.lending.apply.reason.record_unavailable',
  advice_changed: 'quota.lending.apply.reason.advice_changed',
  none_eligible: 'quota.lending.apply.reason.none_eligible',
};

function poolLabel(pool: LendingPool, t: TFunc): string {
  return t('quota.lending.pool_label', { provider: pool.provider, plan: pool.plan_label || pool.plan_type });
}

function FoldedSkipped({ pool }: { pool: LendingPool }) {
  const t = useT();
  const [isOpen, setIsOpen] = React.useState(false);
  const skipped = skippedRewriteCards(pool);
  if (skipped.length === 0) return null;
  return (
    <div className={styles.fold} data-lending-skipped-fold="true">
      <button
        type="button"
        className={styles['fold-toggle']}
        aria-expanded={isOpen}
        onClick={() => setIsOpen((open) => !open)}
        data-lending-skipped-toggle="true"
      >
        {t('quota.lending.apply.skipped_toggle', { n: skipped.length })}
      </button>
      {isOpen && (
        <div className={styles['fold-body']} data-lending-skipped-body="true">
          {skipped.map(({ card, reason }) => (
            <div key={card.auth_index} className={styles.row} data-lending-skipped-card={card.auth_index}>
              <span className={styles['row-name']}>{lendingCardName(card)}</span>
              <span className={styles.status}>
                {reason === 'hold'
                  ? lendingHoldLabel(card.primary_reason, t)
                  : t(reason === 'unknown' ? 'quota.lending.card.unknown' : 'quota.lending.card.cannot_edit')}
              </span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

interface LendingApplyDialogProps {
  pool: LendingPool;
  open: boolean;
  onClose: () => void;
  onApplied: (response: LendingWriteResponse) => void;
  onRevert: (batchId: string) => void;
}

/**
 * The confirmation, the wait and the result of one pool's recommendation.
 *
 * Nothing is written before "Write": the sheet restates the numbers the cards already show, and
 * the request carries those numbers so the server can refuse a stale list. While the batch runs
 * the dialog cannot be dismissed, which is what stops a second click from starting a second write.
 */
export function LendingApplyDialog({ pool, open, onClose, onApplied, onRevert }: LendingApplyDialogProps) {
  const t = useT();
  const mutation = useLendingApplyMutation();
  const [step, setStep] = React.useState<'confirm' | 'writing' | 'result'>('confirm');
  const [response, setResponse] = React.useState<LendingWriteResponse | null>(null);
  const [failure, setFailure] = React.useState<WriteFailure | null>(null);
  const [lastPayload, setLastPayload] = React.useState<LendingApplyRequest | null>(null);
  const [retriedBehind, setRetriedBehind] = React.useState<number | null>(null);

  React.useEffect(() => {
    if (!open) return;
    setStep('confirm');
    setResponse(null);
    setFailure(null);
    setLastPayload(null);
    setRetriedBehind(null);
  }, [open]);

  const cards = writableCards(pool);
  const initialPayload = buildApplyRequest(pool);

  const run = async (payload: LendingApplyRequest, behind?: number | null) => {
    if (behind !== undefined) setRetriedBehind(behind);
    setLastPayload(payload);
    setFailure(null);
    setStep('writing');
    try {
      const result = await mutation.mutateAsync(payload);
      setResponse(result);
      onApplied(result);
    } catch (err: unknown) {
      setFailure(describeWriteFailure(err, t));
    } finally {
      setStep('result');
    }
  };

  const outcome = response ? applyOutcomeKind(response) : null;
  const title = (() => {
    if (step === 'result' && response) {
      if (outcome === 'success') {
        // A retry that leaves nothing unwritten closes the batch as written; "this one is in
        // effect" would leave the reader wondering about cards that are not there (PRD v1.0.3, 6.3).
        if (retriedBehind == null || retriedBehind === 0) {
          return t('quota.lending.apply.result.success_title');
        }
        return t(retriedBehind === 1
          ? 'quota.lending.apply.result.retry_done_one'
          : 'quota.lending.apply.result.retry_done_other', { n: retriedBehind });
      }
      if (outcome === 'unknown' || (outcome === 'needs_review' && hasUnknownCard(response))) {
        return response.counts.applied > 0
          ? t('quota.lending.apply.result.unknown_title', {
            written: response.counts.applied,
            next: response.counts.applied + 1,
          })
          : t('quota.lending.apply.result.unknown_title_first');
      }
      if (outcome === 'needs_review') {
        return isWrittenWithoutFailures(response)
          ? t('quota.lending.apply.result.success_title')
          : t('quota.lending.apply.result.partial_title', {
            written: response.counts.applied,
            next: response.counts.applied + 1,
          });
      }
      if (outcome === 'interrupted') return t('quota.lending.apply.result.interrupted_title');
      if (outcome === 'partial') {
        return t('quota.lending.apply.result.partial_title', {
          written: response.counts.applied,
          next: response.counts.applied + 1,
        });
      }
      if (outcome === 'skipped') return t('quota.lending.apply.result.skipped_title');
      return t('quota.lending.apply.result.failed_title');
    }
    return t('quota.lending.apply.title', { pool: poolLabel(pool, t) });
  })();

  const footer = (() => {
    if (step === 'writing') return null;
    if (step === 'confirm') {
      return [
        <Button key="cancel" onClick={onClose}>{t('common.cancel')}</Button>,
        <Button key="confirm" type="primary" onClick={() => { void run(initialPayload, null); }}>
          {t('quota.lending.apply.confirm')}
        </Button>,
      ];
    }
    if (failure) {
      return [
        <Button key="close" onClick={onClose}>{t('common.close')}</Button>,
        failure.canRetry && lastPayload ? (
          <Button key="retry" type="primary" onClick={() => { void run(lastPayload); }}>
            {t('quota.lending.apply.result.retry')}
          </Button>
        ) : null,
      ];
    }
    if (!response) return null;
    if (outcome === 'success') {
      const hasSkipped = response.cards.some((card) => card.status.startsWith('skipped_'));
      return [
        <Button key="done" onClick={onClose}>{t('quota.lending.apply.result.done')}</Button>,
        response.revert?.available ? (
          <Button key="revert" onClick={() => onRevert(response.batch_id)}>
            {t('quota.lending.apply.result.revert')}
          </Button>
        ) : null,
        hasSkipped ? (
          <Button key="review" onClick={onClose}>{t('quota.lending.apply.result.review')}</Button>
        ) : null,
      ];
    }
    if (outcome === 'partial' || outcome === 'unknown' || outcome === 'needs_review') {
      const retry = retryableCards(response);
      return [
        <Button key="leave" onClick={onClose}>{t('quota.lending.apply.result.leave')}</Button>,
        response.revert?.available ? (
          <Button key="revert" onClick={() => onRevert(response.batch_id)}>
            {t('quota.lending.apply.result.revert_written')}
          </Button>
        ) : null,
        retry.length > 0 ? (
          <Button
            key="retry"
            type="primary"
            onClick={() => {
              const behind = retry.length === 1 ? cardsBehindRetry(response, retry[0]) : null;
              void run({
                pool_id: pool.id,
                cards: retry.map((card) => ({
                  auth_index: card.auth_index,
                  name: card.name,
                  // Retry names the number the page shows as "now"; a card whose priority was never
                  // set reads as 0 (AC-20), and the write endpoint rejects a null pre-check value.
                  current_priority: card.old_priority ?? 0,
                  target_priority: card.target_priority,
                })),
              }, behind);
            }}
          >
            {t(outcome === 'unknown' || hasUnknownCard(response)
              ? 'quota.lending.apply.result.retry_this'
              : 'quota.lending.apply.result.retry_one')}
          </Button>
        ) : null,
      ];
    }
    if (outcome === 'skipped') {
      return [<Button key="review" type="primary" onClick={onClose}>{t('quota.lending.apply.result.review')}</Button>];
    }
    return [
      <Button key="close" onClick={onClose}>{t('quota.lending.apply.result.close')}</Button>,
      lastPayload ? (
        <Button key="retry" type="primary" onClick={() => { void run(lastPayload); }}>
          {t('quota.lending.apply.result.retry')}
        </Button>
      ) : null,
    ];
  })();

  return (
    <Modal
      open={open}
      title={title}
      footer={footer}
      width={560}
      className={styles.dialog}
      onCancel={step === 'writing' ? undefined : onClose}
      closable={step !== 'writing'}
      mask={{ closable: step !== 'writing' }}
      keyboard={step !== 'writing'}
      data-lending-apply-dialog={step}
      data-lending-apply-pool={pool.id}
    >
      {step === 'confirm' && (
        <>
          <p className={styles.lead} data-lending-apply-summary="true">
            {t(cards.length === 1 ? 'quota.lending.apply.write_one' : 'quota.lending.apply.write_other', { n: cards.length })}
          </p>
          <div className={styles.rows} data-lending-apply-list="true">
            {cards.map((card) => (
              <div key={card.auth_index} className={styles.row} data-lending-apply-row={card.auth_index}>
                <span className={styles['row-name']}>{lendingCardName(card)}</span>
                <span className={styles.move}>
                  {lendingPriorityText(card.priority)}
                  <span aria-hidden="true"> → </span>
                  {lendingPriorityText(card.suggested_priority)}
                </span>
              </div>
            ))}
          </div>
          <FoldedSkipped pool={pool} />
          <p className={styles.note}>{t('quota.lending.evidence.after')}</p>
          <p className={styles.note}>{t('quota.lending.apply.snapshot')}</p>
        </>
      )}
      {step === 'writing' && (
        <div className={styles.writing} role="status" aria-live="polite" data-lending-apply-writing="true">
          <Spin />
          <span>{t((lastPayload?.cards.length ?? cards.length) === 1
            ? 'quota.lending.apply.writing_one'
            : 'quota.lending.apply.writing_other', { n: lastPayload?.cards.length ?? cards.length })}</span>
        </div>
      )}
      {step === 'result' && failure && (
        <Notice tone="error" title={failure.title} data-testid="lending-apply-failure" />
      )}
      {step === 'result' && response && !failure && (
        <>
          {response.result === 'nothing_written' && response.reason_code && BATCH_REASON_KEYS[response.reason_code] && (
            <p className={styles.lead}>{t(BATCH_REASON_KEYS[response.reason_code])}</p>
          )}
          {outcome === 'needs_review' && (
            <p className={styles.note} data-lending-apply-needs-review="true">
              {t('quota.lending.apply.result.needs_review_note')}
            </p>
          )}
          {outcome === 'partial' && (
            <p className={styles.note} data-lending-apply-order-note="true">
              {t('quota.lending.apply.result.order_note')}
            </p>
          )}
          <WriteResultRows cards={response.cards} t={t} flow="apply" />
        </>
      )}
    </Modal>
  );
}
