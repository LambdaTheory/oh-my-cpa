import React from 'react';
import { Link } from 'react-router-dom';
import { useT } from '../../i18n';
import type { UnderusedView } from './evidenceModel';
import styles from './evidence.module.css';

interface UnderusedRowsProps {
  rows: UnderusedView[];
  /** Only "not turned" takes the departure control; it leads to the lending page (AC-57). */
  lendingPath: string;
}

/**
 * The lightly used cards, one row each: the end-of-period percentages, one reason label and one data
 * point.
 *
 * Every reason is written out - disabled, no quota, cooling, failed, not turned, not called, or
 * undetermined - so "lightly used" never collapses into a single vague word (5.15, AC-57). The row
 * never says a card can be stopped or the subscription reduced. Only "not turned" carries the lending
 * link; the button is a departure control, not a recommendation to drop the card.
 */
export const UnderusedRows: React.FC<UnderusedRowsProps> = ({ rows, lendingPath }) => {
  const t = useT();
  if (rows.length === 0) return null;

  return (
    <section className={styles.section} data-advice-underused="true">
      <h4 className={styles['section-title']}>{t('subscription_advice.evidence.underused')}</h4>
      <ul className={styles.rows}>
        {rows.map((row) => (
          <li
            key={row.authIndex}
            className={styles['underused-row']}
            data-advice-underused-card={row.authIndex}
            data-advice-underused-reason={row.reason}
          >
            <span className={styles['row-value']}>
              {row.authIndex}
              {' · '}
              {t('subscription_advice.underused.uses', { uses: row.usesText })}
            </span>
            <span className={styles.reason} data-advice-underused-label={row.reason}>
              {t(row.reasonKey)}
            </span>
            <span className={styles.detail}>{row.detail}</span>
            {row.lendingLink && (
              <Link to={lendingPath} className={styles['lending-link']} data-advice-underused-lending={row.authIndex}>
                {t('subscription_advice.vacuum.go_lending')}
              </Link>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
};
