import React from 'react';
import { languageLocale, useI18n, useT } from '../../i18n';
import { useTimeZone } from '../../utils/TimeZoneProvider';
import { getDateTimeFormatter } from '../../utils/dateTimeFormat';
import type { AdviceClassBlock, AdviceEvidenceKind } from '../../types/subscriptionAdvice';
import {
  buildEvidence,
  evidenceLabelKey,
  type CapacityLine,
  type CycleView,
  type DemandView,
} from './evidenceModel';
import { EconomicsTable } from './EconomicsTable';
import { UnderusedRows } from './UnderusedRows';
import styles from './evidence.module.css';

interface EvidencePanelProps {
  block: AdviceClassBlock;
  /** P14 owns the price panel; a blank economics row sends the intent up (AC-49). */
  onFillPrice: () => void;
  /** "Not turned" is the only low-use reason that leaves for quota lending (AC-57). */
  lendingPath: string;
}

/** The provenance tag for a number: measured, estimated, or operator-entered (AC-6). */
function KindTag({ kind }: { kind: AdviceEvidenceKind }) {
  const t = useT();
  return (
    <span className={styles.kind} data-advice-evidence-kind={kind}>
      {t(evidenceLabelKey(kind))}
    </span>
  );
}

function CycleRow({ cycle }: { cycle: CycleView }) {
  const t = useT();
  return (
    <li className={styles.row} data-advice-cycle={cycle.endsAtMS}>
      <span className={styles['row-value']}>
        {t('subscription_advice.topped.measured', { n: cycle.n, m: cycle.m })}
      </span>
      {cycle.usedPercent !== null && (
        <span className={styles['row-key']}>{`${cycle.usedPercent}%`}</span>
      )}
      <KindTag kind="measured" />
    </li>
  );
}

function CapacityRow({ line }: { line: CapacityLine }) {
  const t = useT();
  return (
    <li className={styles.row} data-advice-capacity={line.key}>
      <span className={styles['row-key']}>{line.window}</span>
      {line.kind === 'estimated' ? (
        <>
          <span className={styles['row-value']}>{line.tokens === null ? '' : String(line.tokens)}</span>
          {line.errorPercent !== null && (
            <span className={styles.error}>{`±${line.errorPercent}%`}</span>
          )}
          <KindTag kind="estimated" />
        </>
      ) : (
        <>
          <span className={styles['row-value']}>{t('subscription_advice.capacity.no_estimate')}</span>
          {line.reasonKey !== '' && <span className={styles.muted}>{t(line.reasonKey)}</span>}
        </>
      )}
    </li>
  );
}

function DemandBlock({ demand }: { demand: DemandView }) {
  const t = useT();
  return (
    <section className={styles.section} data-advice-demand="true">
      <h4 className={styles['section-title']}>{t('subscription_advice.evidence.demand')}</h4>
      <ul className={styles.rows}>
        {demand.lines.map((line) => (
          <li className={styles.row} key={line.key} data-advice-demand-line={line.key}>
            {line.amount === null ? (
              <span className={styles.missing}>{t('subscription_advice.undetermined')}</span>
            ) : (
              <>
                <span className={styles['row-value']}>{t(line.labelKey, { amount: line.amount })}</span>
                <KindTag kind={line.kind} />
                {line.key === 'need' && (
                  <span className={styles.hint} data-advice-demand-by-usage="true">
                    {t('subscription_advice.evidence.by_usage')}
                  </span>
                )}
              </>
            )}
          </li>
        ))}
      </ul>
      {demand.missingModels && (
        <p className={styles.hint} data-advice-demand-undetermined="true">
          {t('subscription_advice.undetermined')}
        </p>
      )}
    </section>
  );
}

/**
 * The "see the evidence" panel for one class.
 *
 * Collapsed by default; opening it reads down the five blocks of 5.4 in order - per-cycle topped
 * counts, whole-window capacity, demand and held, value for money, and lightly used cards - and ends
 * on the update and validity line. Measured, estimated and operator-entered numbers each carry their
 * own tag; a number that is not known is left out rather than printed as zero. The numbers are all
 * derived from the block the main screen already shows, so toggling this panel never changes a figure
 * or a suggestion (AC-6).
 */
export const EvidencePanel: React.FC<EvidencePanelProps> = ({ block, onFillPrice, lendingPath }) => {
  const t = useT();
  const { lang } = useI18n();
  const timeZone = useTimeZone();
  const evidence = React.useMemo(() => buildEvidence(block), [block]);

  const formatTime = (value: number) => getDateTimeFormatter(languageLocale(lang), {
    timeZone,
    dateStyle: 'medium',
    timeStyle: 'short',
  }).format(value);

  return (
    <div className={styles.evidence} data-advice-evidence-panel={block.class}>
      <details className={styles.details}>
        <summary className={styles.summary} data-advice-evidence-summary={block.class}>
          {t('subscription_advice.evidence')}
        </summary>
        <div className={styles.body}>
          {evidence.cycles.length > 0 && (
            <section className={styles.section} data-advice-cycles="true">
              <h4 className={styles['section-title']}>{t('subscription_advice.evidence.cycles')}</h4>
              <ul className={styles.rows}>
                {evidence.cycles.map((cycle) => (
                  <CycleRow key={cycle.key} cycle={cycle} />
                ))}
              </ul>
            </section>
          )}

          {evidence.capacity.length > 0 && (
            <section className={styles.section} data-advice-capacity-section="true">
              <h4 className={styles['section-title']}>
                {t('subscription_advice.evidence.capacity')}
                <span className={styles.hint} data-advice-capacity-by-usage="true">
                  {t('subscription_advice.evidence.by_usage')}
                </span>
              </h4>
              <ul className={styles.rows}>
                {evidence.capacity.map((line) => (
                  <CapacityRow key={line.key} line={line} />
                ))}
              </ul>
            </section>
          )}

          <DemandBlock demand={evidence.demand} />

          <EconomicsTable economics={evidence.economics} onFillPrice={onFillPrice} />

          <UnderusedRows rows={evidence.underused} lendingPath={lendingPath} />

          <p className={styles.validity} data-advice-validity="true">
            {t('subscription_advice.evidence.validity', {
              updated: formatTime(evidence.updatedAtMS),
              valid: formatTime(evidence.validUntilMS),
            })}
          </p>
        </div>
      </details>
    </div>
  );
};
