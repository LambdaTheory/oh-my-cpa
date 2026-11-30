import type { TFunc } from '../../../i18n';
import type { LendingWriteCardResult, LendingWriteCardStatus } from '../../../api/lendingWrite';
import { lendingCardName, lendingPriorityText } from '../lendingAdvice';
import { UNKNOWN_WRITE_STATUS } from './lendingWriteModel';
import styles from './LendingApply.module.css';

/**
 * One batch's per-card result, shared by the apply and revert dialogs.
 *
 * The status code is the contract's enum; the copy is ours, so the two never depend on the
 * server's English `message`. A card that was not written still shows both numbers, because the
 * reader's next question is what it is now.
 */

export type WriteFlow = 'apply' | 'revert';

const APPLY_STATUS_KEYS: Record<LendingWriteCardStatus, string> = {
  applied: 'quota.lending.apply.card.applied',
  already_applied: 'quota.lending.apply.card.already',
  skipped_changed: 'quota.lending.apply.card.changed',
  skipped_advice_changed: 'quota.lending.apply.card.advice',
  skipped_not_eligible: 'quota.lending.apply.card.eligible',
  refused: 'quota.lending.apply.card.refused',
  readback_mismatch: 'quota.lending.apply.card.readback',
  record_failed: 'quota.lending.apply.card.record_failed',
  [UNKNOWN_WRITE_STATUS]: 'quota.lending.apply.card.unknown',
  not_attempted: 'quota.lending.apply.card.not_attempted',
};

const REVERT_STATUS_KEYS: Record<LendingWriteCardStatus, string> = {
  ...APPLY_STATUS_KEYS,
  applied: 'quota.lending.revert.card.applied',
  already_applied: 'quota.lending.revert.card.restored',
  skipped_changed: 'quota.lending.revert.card.changed',
};

/**
 * A revert result's `skipped_changed` row names the number the card holds now. The contract puts
 * that value in `old_priority`; an explicit null is CPA's "not set" and reads as 0 (F-5), while a
 * payload that simply omits the field has no number to show.
 */
function revertCurrentValue(card: LendingWriteCardResult): number | undefined {
  const value = (card as Partial<LendingWriteCardResult>).old_priority;
  if (value === undefined) return undefined;
  return value ?? 0;
}

export function writeCardStatusText(
  card: LendingWriteCardResult,
  t: TFunc,
  flow: WriteFlow,
  hasUnknown = false,
): string {
  if (hasUnknown && card.status === 'not_attempted') {
    return t('quota.lending.apply.card.not_attempted_unknown');
  }
  const key: string | undefined = (flow === 'revert' ? REVERT_STATUS_KEYS : APPLY_STATUS_KEYS)[card.status];
  // A status this console has not learned yet is the backend's own new word. Show the sentence it
  // sent rather than the literal key, which the dictionary would hand back as "undefined".
  if (!key) return card.message || t('quota.lending.apply.card.not_attempted');
  if (key === 'quota.lending.revert.card.changed') {
    return t(key, { n: lendingPriorityText(revertCurrentValue(card)) });
  }
  return t(key);
}

export function WriteResultRows({ cards, t, flow }: { cards: LendingWriteCardResult[]; t: TFunc; flow: WriteFlow }) {
  const hasUnknown = cards.some((card) => card.status === UNKNOWN_WRITE_STATUS);
  return (
    <div className={styles.rows} data-lending-result-rows="true">
      {cards.map((card) => (
        <div
          key={card.auth_index}
          className={styles.row}
          data-lending-result-card={card.auth_index}
          data-lending-result-status={card.status}
        >
          <span className={styles['row-name']}>{lendingCardName(card)}</span>
          <span className={styles.move}>
            {lendingPriorityText(card.old_priority ?? 0)}
            <span aria-hidden="true"> → </span>
            {lendingPriorityText(card.new_priority ?? undefined)}
          </span>
          <span className={styles.status}>
            {writeCardStatusText(card, t, flow, hasUnknown)}
          </span>
        </div>
      ))}
    </div>
  );
}
