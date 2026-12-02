import React from 'react';
import { useT } from '../../i18n';
import { Notice } from '../../components/feedback';
import { getCredentialProviderMetadata } from '../../components/common/providerMetadata';
import type { SubscriptionAdviceResponse } from '../../types/subscriptionAdvice';
import { ClassCard } from './ClassCard';
import {
  classSummary,
  coverageWindow,
  orderedClasses,
  showsBudgetNotice,
  unclassifiedLine,
} from './gridModel';
import styles from './grid.module.css';

interface ClassGridProps {
  advice: SubscriptionAdviceResponse;
  /** The refresh control points at the OAuth workspace, where readings are renewed. */
  refreshPath: string;
  /** P14 owns the price panel; the grid only sends the intent. */
  onFillPrice: () => void;
}

/**
 * The main screen's two class cells and the one line above them.
 *
 * Planning leads and labour follows (AC-43). Each cell shares one window, so their coverage bars
 * line up. Above the cells sits at most one banner - the budget overrun, which never hides or
 * blocks the suggestion it sits above (AC-46); with no budget, or one the suggestion fits, there
 * is no banner. Unclassified credentials are one line of their own, outside both card counts.
 */
export const ClassGrid: React.FC<ClassGridProps> = ({ advice, refreshPath, onFillPrice }) => {
  const t = useT();
  const classes = orderedClasses(advice);
  const window = coverageWindow(advice);
  const unclassified = unclassifiedLine(advice);
  const summary = classSummary(advice);

  const providerLabel = (provider: string) => getCredentialProviderMetadata(provider).label;

  return (
    <div className={styles.grid} data-subscription-advice-grid="true">
      {showsBudgetNotice(advice) && (
        <Notice
          tone="warning"
          description={t('subscription_advice.state.budget_exceeded')}
          className={styles['budget-notice']}
          data-testid="subscription-advice-budget"
        />
      )}
      {summary !== null && (
        <p className={styles.summary} data-advice-summary={`${summary.ready}/${summary.total}`}>
          {t('subscription_advice.state.summary', { total: summary.total, ready: summary.ready })}
        </p>
      )}
      <div className={styles.cells}>
        {classes.map((block) => (
          <ClassCard
            key={block.class}
            block={block}
            window={window}
            onFillPrice={onFillPrice}
            refreshPath={refreshPath}
          />
        ))}
      </div>
      {unclassified !== null && (
        <p className={styles.unclassified} data-advice-unclassified={unclassified.cardCount}>
          <span className={styles['unclassified-title']}>{t('subscription_advice.unclassified')}</span>
          <span className={styles['unclassified-count']}>
            {t('subscription_advice.class.card_count', { n: unclassified.cardCount })}
          </span>
          {unclassified.providers.length > 0 && (
            <span className={styles['unclassified-providers']}>
              {unclassified.providers.map(providerLabel).join(' · ')}
            </span>
          )}
        </p>
      )}
    </div>
  );
};
