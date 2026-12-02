import React from 'react';
import { Button } from 'antd';
import { useT } from '../../i18n';
import type { EconomicsRowView, EconomicsView } from './evidenceModel';
import styles from './evidence.module.css';

interface EconomicsTableProps {
  economics: EconomicsView;
  /** P14 owns the price panel; the table only sends the intent for a blank row (AC-49). */
  onFillPrice: () => void;
}

/**
 * The grant's unit and period, written beside the amount so "300" never floats alone (AC-15, AC-49).
 * Dollars read as "$"; every other unit keeps the vendor's own word.
 */
function grantText(row: EconomicsRowView): string | null {
  if (row.grant === null) return null;
  const body = row.grantUnit === 'usd' ? `$${row.grant}` : `${row.grant} ${row.grantUnit}`;
  return row.grantPeriod === '' ? body : `${body} · ${row.grantPeriod}`;
}

/** A granted figure with its unit; dollars read as "$", every other unit keeps the vendor's word. */
function unitText(amount: string, unit: string): string {
  return unit === 'usd' ? `$${amount}` : `${amount} ${unit}`;
}

/** The granted amount alone, with its unit but not its period, for the "raw balance" line. */
function grantAmount(row: EconomicsRowView): string {
  if (row.grant === null) return '';
  return unitText(row.grant, row.grantUnit);
}

/**
 * The weighted value, in the same unit and period as the raw balance beside it, so "加权 30" never
 * floats without the "$" that tells the operator what 30 is (AC-61).
 */
function weightedAmount(row: EconomicsRowView, weighted: string): string {
  const body = unitText(weighted, row.grantUnit);
  return row.grantPeriod === '' ? body : `${body} · ${row.grantPeriod}`;
}

function TpsCell({ row }: { row: EconomicsRowView }) {
  const t = useT();
  if (row.tps.length === 0) return null;
  return (
    <>
      {row.tps.map((sample, index) => (
        <span className={styles.tps} key={`${sample.model}-${sample.tps}`} data-advice-tps={sample.tps}>
          {`${sample.model} · ${sample.tps} TPS`}
          {index === 0 && (
            <span className={styles['tps-hint']}>{t('subscription_advice.evidence.tps_hint')}</span>
          )}
        </span>
      ))}
    </>
  );
}

/**
 * The class's value-for-money table: one row per card, ordered by effective ratio, with the card the
 * top-up would buy from marked.
 *
 * The granted amount (raw, as the operator entered it) and the effective ratio (which folds in the
 * quality factor) sit in separate columns and are never merged - a subjective factor must not read as
 * a vendor figure (AC-61). A row missing its price or grant keeps its blanks, carries the fill control
 * and is not ranked; when a granted unit has no official conversion the whole table is left unordered
 * and says so (AC-49). TPS rides beside its card as a clue only; it never moves the order (AC-50).
 */
export const EconomicsTable: React.FC<EconomicsTableProps> = ({ economics, onFillPrice }) => {
  const t = useT();
  if (economics.rows.length === 0) return null;

  return (
    <section className={styles.section} data-advice-economics="true">
      <h4 className={styles['section-title']}>{t('subscription_advice.evidence.economics')}</h4>
      {economics.unitMismatch && (
        <p className={styles.hint} data-advice-economics-mismatch="true">
          {t('subscription_advice.downgrade.unit_mismatch')}
        </p>
      )}
      <table className={styles.table}>
        <thead>
          <tr>
            <th scope="col">{t('subscription_advice.economics.card')}</th>
            <th scope="col">{t('subscription_advice.economics.spend_grant')}</th>
            <th scope="col">{t('subscription_advice.economics.ratio')}</th>
            <th scope="col">{t('subscription_advice.economics.quality')}</th>
            <th scope="col">{t('subscription_advice.economics.effective')}</th>
          </tr>
        </thead>
        <tbody>
          {economics.rows.map((row) => (
            <tr
              key={row.authIndex}
              data-advice-economics-row={row.authIndex}
              data-selected={row.selected ? 'true' : 'false'}
            >
              <td data-label={t('subscription_advice.economics.card')}>
                <span className={styles['card-name']} data-advice-economics-card={row.authIndex}>
                  {row.authIndex}
                </span>
                <TpsCell row={row} />
              </td>
              <td data-label={t('subscription_advice.economics.spend_grant')}>
                {row.price === null || row.grant === null ? (
                  <span className={styles['cell-button']}>
                    <Button size="small" onClick={onFillPrice} data-advice-economics-fill={row.authIndex}>
                      {t('subscription_advice.price_action')}
                    </Button>
                  </span>
                ) : (
                  <span className={styles.weighted}>
                    <span className={styles['row-value']} data-advice-economics-spend={row.authIndex}>
                      {`$${row.price} → ${grantText(row) ?? ''}`}
                    </span>
                    <span className={styles.muted} data-advice-economics-raw={row.authIndex}>
                      {t('subscription_advice.demand.raw', { amount: grantAmount(row) })}
                    </span>
                    {row.weightedGrant !== null && row.weightedGrant !== row.grant && (
                      <span className={styles.muted} data-advice-economics-weighted={row.authIndex}>
                        {t('subscription_advice.suggestion.gain_weighted', { amount: weightedAmount(row, row.weightedGrant) })}
                      </span>
                    )}
                  </span>
                )}
              </td>
              <td data-label={t('subscription_advice.economics.ratio')}>
                {row.ratio === null ? <span className={styles.missing}>—</span> : <span className={styles['row-value']}>{row.ratio}</span>}
              </td>
              <td data-label={t('subscription_advice.economics.quality')}>
                {row.quality === null ? <span className={styles.missing}>—</span> : <span className={styles['row-value']}>{row.quality}</span>}
              </td>
              <td data-label={t('subscription_advice.economics.effective')}>
                {row.effective === null ? <span className={styles.missing}>—</span> : <span className={styles['row-value']}>{row.effective}</span>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
};
