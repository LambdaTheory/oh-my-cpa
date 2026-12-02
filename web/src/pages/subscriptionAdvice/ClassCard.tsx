import React from 'react';
import clsx from 'clsx';
import { Link } from 'react-router-dom';
import { useT } from '../../i18n';
import { getCredentialProviderMetadata } from '../../components/common/providerMetadata';
import type { AdviceClassBlock } from '../../types/subscriptionAdvice';
import { CoverageBar } from './CoverageBar';
import { Suggestion } from './Suggestion';
import {
  classCardNames,
  coverageGeometry,
  describeClassHead,
  describeReadiness,
  describeTopped,
  type CoverageGeometry,
  type CoverageWindow,
} from './gridModel';
import styles from './grid.module.css';

interface ClassCardProps {
  block: AdviceClassBlock;
  /** The response, for the window the coverage bar shares across both cells. */
  window: CoverageWindow;
  onFillPrice: () => void;
  refreshPath: string;
}

function classNameKey(block: AdviceClassBlock): string {
  return block.class === 'primary'
    ? 'subscription_advice.class.primary'
    : 'subscription_advice.class.labor';
}

/** "Codex · Claude", in the order the response lists them. */
function ProviderList({ providers }: { providers: string[] }) {
  if (providers.length === 0) return null;
  return (
    <span className={styles.providers} data-advice-providers={providers.join(',')}>
      {providers.map((provider) => getCredentialProviderMetadata(provider).label).join(' · ')}
    </span>
  );
}

/**
 * A one-line reading of why a class is not judged yet: readings stopped, a cycle still filling,
 * or no fixed-period window. A judged class writes nothing here (its verdict speaks instead).
 */
function ReadinessLine({ block, refreshPath }: { block: AdviceClassBlock; refreshPath: string }) {
  const t = useT();
  const readiness = describeReadiness(block);
  if (readiness === null) {
    // A class with no cards at all: the grid-level note, not a per-cell sentence.
    if (block.card_count === 0 && block.state === 'unknown') {
      return <p className={styles['readiness-note']} data-advice-readiness="no_cards">{t('subscription_advice.class.no_cards')}</p>;
    }
    return null;
  }
  if (readiness.kind === 'stale') {
    return (
      <div className={styles['readiness-progress']} data-advice-readiness="stale">
        <span className={styles['readiness-text']}>{t('subscription_advice.stale.days', { days: readiness.days })}</span>
        <Link to={refreshPath} className={styles['action-link']} data-advice-action="refresh">
          {t('subscription_advice.state.refresh')}
        </Link>
      </div>
    );
  }
  if (readiness.kind === 'progress') {
    // The bar fills toward one complete cycle; the day count is the whole caption (AC-8).
    return (
      <div className={styles['readiness-progress']} data-advice-readiness="progress">
        {/* The DTO gives the days remaining, not the cycle's length, so the fill marks
            direction; the day count beside it is what states the reading. */}
        <span className={styles['progress-track']} aria-hidden="true">
          <span className={styles['progress-fill']} />
        </span>
        <span className={styles['readiness-text']}>
          {t('subscription_advice.state.needs_more', { days: readiness.days })}
        </span>
      </div>
    );
  }
  return <p className={styles['readiness-note']} data-advice-readiness="no_window">{t('subscription_advice.class.no_window')}</p>;
}

/**
 * The "N of which M topped" line, between the coverage bar and the rows (AC-56). Measured and
 * estimated are separate sentences; a class with no verdict writes none.
 */
function ToppedLine({ block }: { block: AdviceClassBlock }) {
  const t = useT();
  const topped = describeTopped(block);
  if (topped === null) return null;
  return (
    <p className={styles['topped-line']} data-advice-topped="true">
      {topped.measured > 0 && (
        <span data-advice-topped-measured={topped.measured}>
          {t('subscription_advice.topped.measured', { n: topped.n, m: topped.measured })}
        </span>
      )}
      {topped.estimated > 0 && (
        <span data-advice-topped-estimated={topped.estimated}>
          {t('subscription_advice.topped.estimated', { n: topped.n, m: topped.estimated })}
        </span>
      )}
    </p>
  );
}

/** The cards the class holds, one per row, named by their credential identifier (AC-27). */
function CardRows({ block }: { block: AdviceClassBlock }) {
  const names = classCardNames(block);
  if (names.length === 0) return null;
  return (
    <ul className={styles.cards} data-advice-cards={block.class}>
      {names.map((name) => (
        <li className={styles.card} key={name} data-advice-card-name={name}>{name}</li>
      ))}
    </ul>
  );
}

/**
 * One class cell: name, providers and card count, the coverage bar, the topped line, the cards,
 * and the verdict. The frame is solid for a judged class and dashed for a direction or an
 * unjudged one, so the shape alone says whether a conclusion was reached (AC-52).
 */
export const ClassCard: React.FC<ClassCardProps> = ({ block, window, onFillPrice, refreshPath }) => {
  const t = useT();
  const head = describeClassHead(block);
  const geometry: CoverageGeometry[] = coverageGeometry(block, window);
  const isDashed = block.state === 'unknown' || block.state === 'direction';

  return (
    <section
      className={clsx(styles.cell, isDashed && styles['cell-dashed'])}
      data-advice-class={block.class}
      data-advice-state={block.state}
      data-advice-frame={isDashed ? 'dashed' : 'solid'}
    >
      <div className={styles['cell-head']}>
        <span className={styles['cell-name']}>{t(classNameKey(block))}</span>
        <ProviderList providers={head.providers} />
        <span className={styles['cell-count']}>{t('subscription_advice.class.card_count', { n: head.cardCount })}</span>
        {head.demandUndetermined && <span className={styles['cell-meta']}>{t('subscription_advice.undetermined')}</span>}
      </div>
      {block.state === 'unknown'
        ? <ReadinessLine block={block} refreshPath={refreshPath} />
        : <CoverageBar block={block} geometry={geometry} />}
      <ToppedLine block={block} />
      <CardRows block={block} />
      <Suggestion block={block} onFillPrice={onFillPrice} refreshPath={refreshPath} />
    </section>
  );
};

