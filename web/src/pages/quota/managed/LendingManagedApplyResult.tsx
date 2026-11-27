import { useT } from '../../../i18n';
import type { LendingApplyCardResult, LendingApplyResponse } from '../../../api/lendingManaged';
import { lendingPriorityText } from '../lendingAdvice';
import styles from './LendingManaged.module.css';

const RESULT_HEADLINE: Record<LendingApplyResponse['result'], string> = {
  success: 'quota.lending.managed.apply_success',
  partial: 'quota.lending.managed.apply_partial',
  nothing_written: 'quota.lending.managed.apply_nothing',
};

function cardStatusText(card: LendingApplyCardResult, t: ReturnType<typeof useT>): string {
  const key = `quota.lending.managed.card_status.${card.status}`;
  const text = t(key);
  // An unknown status is the backend's own new word; showing it is better than claiming an outcome
  // this console has not learned yet.
  return text === key ? (card.message || t('quota.lending.managed.card_status.not_attempted')) : text;
}

/**
 * What a configure-first write did, one card per line.
 *
 * The dialog that shows this is the join confirmation's result page, and the same shape serves a
 * partial manual apply: the outcome is stated first, then each card says whether it took the new
 * number and, when it did not, why. A skipped card states the number it meant to reach rather than a
 * new value it never wrote.
 */
export function LendingManagedApplyResult({ apply }: { apply: LendingApplyResponse }) {
  const t = useT();
  return (
    <section data-lending-managed-result={apply.result}>
      <p className={styles['result-head']}>{t(RESULT_HEADLINE[apply.result])}</p>
      <ul className={styles['result-list']}>
        {apply.cards.map((card) => (
          <li
            key={card.auth_index}
            className={styles['result-row']}
            data-lending-managed-result-card={card.auth_index}
            data-lending-managed-result-status={card.status}
          >
            <span className={styles['result-name']}>{card.name}</span>
            <span className={styles['result-move']}>
              {lendingPriorityText(card.old_priority ?? undefined)}
              {' → '}
              {lendingPriorityText((card.new_priority ?? card.target_priority) ?? undefined)}
            </span>
            <span className={styles['result-status']}>{cardStatusText(card, t)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
