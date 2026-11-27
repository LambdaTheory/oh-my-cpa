import React from 'react';
import { Button, Modal, Spin } from 'antd';
import type { LendingRevertPreview, LendingWriteResponse } from '../../../api/lendingWrite';
import {
  getLendingRevertPreview,
  useLendingRevertMutation,
} from '../../../api/lendingWrite';
import { useT } from '../../../i18n';
import { Notice } from '../../../components/feedback';
import { lendingPriorityText } from '../lendingAdvice';
import { applyOutcomeKind, hasUnknownCard, isWrittenWithoutFailures } from './lendingWriteModel';
import { describeWriteFailure, type WriteFailure } from './LendingApplyDialog';
import { WriteResultRows } from './LendingWriteResult';
import styles from './LendingApply.module.css';

const PREVIEW_STATUS_KEYS: Record<string, string> = {
  skipped_changed: 'quota.lending.revert.card.changed',
  already_restored: 'quota.lending.revert.card.restored',
  skipped_missing: 'quota.lending.revert.card.missing',
  skipped_not_written: 'quota.lending.revert.card.not_written',
  skipped_expired: 'quota.lending.revert.card.expired',
};

interface LendingRevertDialogProps {
  batchId: string | null;
  open: boolean;
  onClose: () => void;
  onReverted: (response: LendingWriteResponse) => void;
}

/**
 * The revert confirmation and its result.
 *
 * The preview is fetched when the dialog opens, because whether a card may be restored is a
 * question only the server can answer at that instant: someone may have changed a card after this
 * page was drawn. A card that moved is named with its value and left alone; the dialog never
 * offers to overwrite it.
 */
export function LendingRevertDialog({ batchId, open, onClose, onReverted }: LendingRevertDialogProps) {
  const t = useT();
  const revert = useLendingRevertMutation();
  const [step, setStep] = React.useState<'loading' | 'confirm' | 'writing' | 'result'>('loading');
  const [preview, setPreview] = React.useState<LendingRevertPreview | null>(null);
  const [failure, setFailure] = React.useState<WriteFailure | null>(null);
  const [response, setResponse] = React.useState<LendingWriteResponse | null>(null);

  const loadPreview = React.useCallback(async (id: string) => {
    setFailure(null);
    setPreview(null);
    setResponse(null);
    setStep('loading');
    try {
      const result = await getLendingRevertPreview(id);
      setPreview(result);
      setStep('confirm');
    } catch (err: unknown) {
      setFailure(describeWriteFailure(err, t));
      setStep('result');
    }
  }, [t]);

  React.useEffect(() => {
    if (!open || !batchId) return;
    void loadPreview(batchId);
  }, [open, batchId, loadPreview]);

  const run = async () => {
    if (!batchId) return;
    setFailure(null);
    setStep('writing');
    try {
      const result = await revert.mutateAsync(batchId);
      setResponse(result);
      onReverted(result);
    } catch (err: unknown) {
      setFailure(describeWriteFailure(err, t));
    } finally {
      setStep('result');
    }
  };

  const outcome = response ? applyOutcomeKind(response) : null;
  const title = (() => {
    if (step === 'result' && response) {
      if (outcome === 'success') return t('quota.lending.revert.result.success');
      if (outcome === 'unknown' || (outcome === 'needs_review' && hasUnknownCard(response))) {
        return response.counts.applied > 0
          ? t('quota.lending.revert.result.unknown_title', {
            restored: response.counts.applied,
            next: response.counts.applied + 1,
          })
          : t('quota.lending.revert.result.unknown_title_first');
      }
      if (outcome === 'needs_review') {
        return isWrittenWithoutFailures(response)
          ? t('quota.lending.revert.result.success')
          : t('quota.lending.revert.result.partial', { restored: response.counts.applied });
      }
      if (outcome === 'interrupted') return t('quota.lending.apply.result.interrupted_title');
      if (outcome === 'partial') {
        return t('quota.lending.revert.result.partial', { restored: response.counts.applied });
      }
      return t('quota.lending.revert.result.failed');
    }
    return t('quota.lending.revert.title');
  })();

  const canRestore = Boolean(preview && !preview.expired && preview.restorable_count > 0);

  const footer = (() => {
    if (step === 'loading' || step === 'writing') return null;
    if (failure) {
      return [
        <Button key="close" onClick={onClose}>{t('common.close')}</Button>,
        failure.canRetry && batchId ? (
          <Button key="retry" type="primary" onClick={() => { void loadPreview(batchId); }}>
            {t('quota.lending.apply.result.retry')}
          </Button>
        ) : null,
      ];
    }
    if (step === 'confirm') {
      return [
        <Button key="cancel" onClick={onClose}>{t('common.cancel')}</Button>,
        canRestore ? (
          <Button key="revert" type="primary" onClick={() => { void run(); }}>
            {t('quota.lending.revert.confirm')}
          </Button>
        ) : null,
      ];
    }
    if (outcome === 'partial' || outcome === 'unknown' || outcome === 'needs_review') {
      return [
        <Button key="leave" onClick={onClose}>{t('quota.lending.apply.result.leave')}</Button>,
        batchId ? (
          <Button key="retry" type="primary" onClick={() => { void loadPreview(batchId); }}>
            {t(response && hasUnknownCard(response)
              ? 'quota.lending.apply.result.retry_this'
              : 'quota.lending.apply.result.retry_one')}
          </Button>
        ) : null,
      ];
    }
    return [
      <Button key="close" onClick={onClose}>{t('common.close')}</Button>,
      response && outcome !== 'success' && batchId ? (
        <Button key="retry" type="primary" onClick={() => { void loadPreview(batchId); }}>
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
      data-lending-revert-dialog={step}
    >
      {step === 'loading' && (
        <div className={styles.writing} role="status" aria-live="polite">
          <Spin />
        </div>
      )}
      {step === 'writing' && (
        <div className={styles.writing} role="status" aria-live="polite" data-lending-revert-writing="true">
          <Spin />
          <span>{t('quota.lending.revert.writing')}</span>
        </div>
      )}
      {step === 'result' && failure && (
        <Notice tone="error" title={failure.title} data-testid="lending-revert-failure" />
      )}
      {step === 'result' && response && !failure && (
        <>
          {outcome === 'needs_review' && (
            <p className={styles.note} data-lending-revert-needs-review="true">
              {t('quota.lending.apply.result.needs_review_note')}
            </p>
          )}
          <WriteResultRows cards={response.cards} t={t} flow="revert" />
        </>
      )}
      {step === 'confirm' && preview && (
        <>
          {preview.expired ? (
            <Notice tone="info" title={t('quota.lending.revert.expired')} />
          ) : preview.restorable_count === 0 ? (
            <Notice tone="info" title={t('quota.lending.revert.nothing')} />
          ) : null}
          <div className={styles.rows} data-lending-revert-list="true">
            {preview.cards.map((card) => (
              <div
                key={card.auth_index}
                className={styles.row}
                data-lending-revert-row={card.auth_index}
                data-lending-revert-status={card.status}
              >
                <span className={styles['row-name']} title={card.name}>{card.name}</span>
                {card.status === 'restore' ? (
                  <span className={styles.move}>
                    {lendingPriorityText(card.current_priority ?? undefined)}
                    <span aria-hidden="true"> → </span>
                    {lendingPriorityText(card.restore_priority ?? undefined)}
                  </span>
                ) : (
                  <span className={styles.status}>
                    {PREVIEW_STATUS_KEYS[card.status]
                      ? t(PREVIEW_STATUS_KEYS[card.status], {
                        n: lendingPriorityText(card.current_priority ?? undefined),
                      })
                      : ''}
                  </span>
                )}
              </div>
            ))}
          </div>
        </>
      )}
    </Modal>
  );
}

interface LendingRevertBarProps {
  poolId: string;
  batchId: string;
  count?: number;
  source?: 'manual' | 'auto';
  onRevert: (batchId: string) => void;
}

/** The one line under a pool right after a write: what was just set, and the way back from it. */
export function LendingRevertBar({ poolId, batchId, count, source, onRevert }: LendingRevertBarProps) {
  const t = useT();
  return (
    <div
      className={styles['revert-bar']}
      data-lending-revert-bar={poolId}
      data-lending-revert-source={source ?? 'manual'}
    >
      <button type="button" className={styles['revert-link']} onClick={() => onRevert(batchId)}>
        {source === 'auto'
          ? t('quota.lending.revert.bar_auto')
          : count == null
            ? t('quota.lending.revert.bar_plain')
            : t('quota.lending.revert.bar', { n: count })}
      </button>
    </div>
  );
}
