import React from 'react';
import { Button } from 'antd';
import clsx from 'clsx';
import { Link } from 'react-router-dom';
import { useT } from '../../i18n';
import type { AdviceClassBlock } from '../../types/subscriptionAdvice';
import {
  cycleShortDays,
  describeAction,
  isClosed,
  staleCards,
  suggestionFigures,
  topupSide,
  type CellAction,
} from './gridModel';
import styles from './grid.module.css';

interface SuggestionProps {
  block: AdviceClassBlock;
  /** P14 owns the price panel; P12 sends the intent and the console opens it. */
  onFillPrice: () => void;
  /** The refresh control points at the OAuth workspace, where readings are refreshed. */
  refreshPath: string;
}

function sideKey(side: 'primary' | 'labor'): string {
  return side === 'primary' ? 'subscription_advice.class.primary' : 'subscription_advice.class.labor';
}

/** The control a state carries: a price gap, a stale reading, or nothing (AC-47). */
function ActionControl({ action, onFillPrice, refreshPath }: {
  action: CellAction;
  onFillPrice: () => void;
  refreshPath: string;
}) {
  const t = useT();
  if (action === 'price') {
    return (
      <span className={styles['verdict-action']}>
        <Button size="small" onClick={onFillPrice} data-advice-action="price">
          {t('subscription_advice.price_action')}
        </Button>
      </span>
    );
  }
  if (action === 'refresh') {
    return (
      <span className={styles['verdict-action']}>
        <Link to={refreshPath} className={styles['action-link']} data-advice-action="refresh">
          {t('subscription_advice.state.refresh')}
        </Link>
      </span>
    );
  }
  return null;
}

/**
 * The verdict of a judged class, or nothing.
 *
 * Four states, one per cell (AC-52). A closed class writes no top-up at all: `enough` draws
 * nothing, because the solid cell frame and the coverage bar already say it is fine and a "good"
 * label would only repeat them (AC-30). A closed `direction` is the exception the contract names
 * (§2.2): it says "enough" beside its remaining downgrade control, still without a top-up, so the
 * cell is not left blank. An open direction is a dashed block naming the side and carrying the
 * repair control; a full suggestion is a solid block with the card, quantity, spend and gain. An
 * unjudged class keeps its progress bar and its own control, so it draws nothing here either.
 */
export const Suggestion: React.FC<SuggestionProps> = ({ block, onFillPrice, refreshPath }) => {
  const t = useT();
  if (block.state === 'unknown') return null;
  const action = describeAction(block);
  if (isClosed(block)) {
    if (block.state !== 'direction') return null;
    return (
      <div className={clsx(styles.verdict, styles['verdict-direction'])} data-advice-verdict="direction">
        <div className={styles['verdict-main']}>
          <span className={styles['verdict-side']} data-advice-enough="true">
            {t('subscription_advice.state.enough')}
          </span>
          <ActionControl action={action} onFillPrice={onFillPrice} refreshPath={refreshPath} />
        </div>
      </div>
    );
  }
  if (block.state === 'enough') return null;
  if (!block.suggestion) return null;

  const stale = staleCards(block);
  const side = topupSide(block);

  if (block.state === 'direction') {
    const short = cycleShortDays(block);
    return (
      <div className={clsx(styles.verdict, styles['verdict-direction'])} data-advice-verdict="direction">
        <div className={styles['verdict-main']}>
          {side !== null && (
            <span className={styles['verdict-side']}>
              {t('subscription_advice.suggestion.topup', { side: t(sideKey(side)) })}
            </span>
          )}
          {short !== null && (
            <span className={styles['verdict-note']}>{t('subscription_advice.state.cycle_short', { days: short })}</span>
          )}
          {stale > 0 && <span className={styles['verdict-note']}>{t('subscription_advice.stale.cards', { count: stale })}</span>}
          <ActionControl action={action} onFillPrice={onFillPrice} refreshPath={refreshPath} />
        </div>
      </div>
    );
  }

  const figures = suggestionFigures(block);
  return (
    <div className={clsx(styles.verdict, styles['verdict-advice'])} data-advice-verdict="advice">
      <div className={styles['verdict-main']}>
        {side !== null && (
          <span className={styles['verdict-side']}>
            {t('subscription_advice.suggestion.topup', { side: t(sideKey(side)) })}
          </span>
        )}
        {figures?.card !== null && figures?.card !== undefined && (
          <span className={styles['verdict-card']} data-advice-card={figures.card}>
            {t('subscription_advice.suggestion.card', { name: figures.card, n: figures.quantity ?? 1 })}
          </span>
        )}
        {figures?.costUsd !== null && figures?.costUsd !== undefined && (
          <span className={styles['verdict-figure']}>
            {t('subscription_advice.suggestion.price', { amount: figures.costUsd })}
          </span>
        )}
        {figures?.gainRaw !== null && figures?.gainRaw !== undefined && (
          <span className={styles['verdict-figure']}>
            {t('subscription_advice.suggestion.gain', { amount: figures.gainRaw })}
          </span>
        )}
        {figures?.gainWeighted !== null && figures?.gainWeighted !== undefined && figures.gainWeighted !== figures.gainRaw && (
          <span className={styles['verdict-figure']}>
            {t('subscription_advice.suggestion.gain_weighted', { amount: figures.gainWeighted })}
          </span>
        )}
        <ActionControl action={action} onFillPrice={onFillPrice} refreshPath={refreshPath} />
      </div>
    </div>
  );
};
