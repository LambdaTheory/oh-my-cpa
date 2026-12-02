import React from 'react';
import { useT } from '../../i18n';
import type { AdviceClassBlock } from '../../types/subscriptionAdvice';
import type { CoverageGeometry } from './gridModel';
import styles from './grid.module.css';

/**
 * The span's class, named literally so the CSS-module checker can see each key. A computed
 * `styles[`span-${kind}`]` would be invisible to that gate.
 */
const SPAN_CLASS: Record<CoverageGeometry['kind'], string> = {
  covered: styles['span-covered'],
  gap: styles['span-gap'],
  labor_covers: styles['span-labor-covers'],
};

interface CoverageBarProps {
  block: AdviceClassBlock;
  geometry: CoverageGeometry[];
}

/**
 * The class's coverage over the shared window, one span per stretch.
 *
 * A gap is the one thing the bar calls attention to, so it carries the danger tint and a hatch; a
 * stretch labour covers stays on the accent side and is named, because it is not a gap however
 * much it looks like one at a glance (AC-44). Estimated stretches are hatched finer than measured
 * ones, so "estimated" is never drawn as "measured" (AC-34).
 */
export const CoverageBar: React.FC<CoverageBarProps> = ({ block, geometry }) => {
  const t = useT();
  if (geometry.length === 0) return null;

  return (
    <div className={styles.coverage} data-advice-coverage={block.class}>
      {geometry.map((piece, index) => {
        // Only "labour covers" is worth words on the bar: a red stretch states itself, and a
        // covered one is the default the bar would otherwise have to say twice (AC-30, AC-44).
        const label = piece.kind === 'labor_covers'
          ? t('subscription_advice.coverage_label.labor_covers')
          : null;
        const evidence = piece.evidence === 'estimated'
          ? t('subscription_advice.estimated')
          : piece.evidence === 'operator'
            ? t('subscription_advice.operator')
            : t('subscription_advice.measured');
        // The visual label stays off a covered or gap stretch (AC-33); the spoken name carries it
        // instead, so the bar is not a colour-only signal.
        const spoken = piece.kind === 'labor_covers'
          ? t('subscription_advice.coverage_label.labor_covers')
          : piece.kind === 'gap'
            ? t('subscription_advice.coverage_label.gap')
            : t('subscription_advice.coverage_label.covered');
        return (
          <span
            key={`${piece.kind}-${index}`}
            className={SPAN_CLASS[piece.kind]}
            data-advice-span={piece.kind}
            data-advice-evidence={piece.evidence}
            style={{ left: `${piece.left}%`, width: `${piece.width}%` }}
            role="img"
            aria-label={`${spoken} · ${evidence}`}
          >
            {label !== null && piece.width >= 16 && <span className={styles['span-label']}>{label}</span>}
          </span>
        );
      })}
    </div>
  );
};
