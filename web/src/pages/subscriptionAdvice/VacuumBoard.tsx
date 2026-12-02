import React from 'react';
import { Link } from 'react-router-dom';
import { Segmented } from 'antd';
import { useT } from '../../i18n';
import type { AdviceClass, SubscriptionAdviceVacuumResponse } from '../../types/subscriptionAdvice';
import { OAUTH_MANAGEMENT_PATH, QUOTA_LENDING_PATH } from '../../types/quotaLendingMount';
import {
  axisTicks,
  dayLabel,
  segmentClassKey,
  todayLeft,
  vacuumAxis,
  vacuumClasses,
  vacuumEmpty,
  VACUUM_RANGES,
  type LayeredSegment,
  type SegmentClassKey,
  type SpanGeometry,
  type UsableStep,
  type VacuumAction,
  type VacuumClassView,
} from './vacuumModel';
import styles from './vacuum.module.css';

/** The block's phone breakpoint (AC-40): the shell narrows at 900, a phone is 640, this block 760. */
const VACUUM_NARROW_QUERY = '(max-width: 760px)';

function matchesNarrow(): boolean {
  return typeof window !== 'undefined' && window.matchMedia(VACUUM_NARROW_QUERY).matches;
}

function useTrulyNarrow(): boolean {
  const [isNarrow, setIsNarrow] = React.useState(matchesNarrow);
  React.useEffect(() => {
    const query = window.matchMedia(VACUUM_NARROW_QUERY);
    const onChange = () => setIsNarrow(query.matches);
    query.addEventListener('change', onChange);
    onChange();
    return () => query.removeEventListener('change', onChange);
  }, []);
  return isNarrow;
}

const SEGMENT_STYLE: Record<SegmentClassKey, string> = {
  'seg-available': styles['seg-available'],
  'seg-exhausted': styles['seg-exhausted'],
  'seg-estimated': styles['seg-estimated'],
  'seg-rolling': styles['seg-rolling'],
};

interface VacuumBoardProps {
  /** The wire response for the current horizon. */
  data: SubscriptionAdviceVacuumResponse;
  /** The chosen horizon; seven is the default the control states by its value (AC-32). */
  range: number;
  onRangeChange: (range: 7 | 30) => void;
}

function classNameKey(className: AdviceClass): string {
  return className === 'primary'
    ? 'subscription_advice.class.primary'
    : 'subscription_advice.class.labor';
}

/**
 * The quota vacuum block: one shared timeline under the two class cells, drawn per class.
 *
 * It is a block on the same page, not a second page (AC-31): no navigation, no page header, no
 * legend or lead-in sentence - only the units, dates and ticks the picture needs to be read (AC-30).
 * The judgements are made in `vacuumModel.ts`; this file places them.
 */
export const VacuumBoard: React.FC<VacuumBoardProps> = ({ data, range, onRangeChange }) => {
  const t = useT();
  const isNarrow = useTrulyNarrow();
  // The horizon is the reader's pick, not the one baked into the response: switching 7 <-> 30 must
  // re-scale the axis, its ticks, the today line and the last date, even before the endpoint answers
  // the chosen window (AC-32).
  const axis = React.useMemo(() => vacuumAxis(data, range), [data, range]);
  const classes = React.useMemo(() => vacuumClasses(data, axis), [data, axis]);
  const ticks = axisTicks(axis, isNarrow);
  const nowLeft = todayLeft(axis);
  // On a phone showing a month, a two-day band is a dozen pixels wide: a date caption cannot sit
  // inside it without printing over its neighbours, so the band keeps its dates in its title and
  // accessible name instead of as visible text (AC-30, AC-40).
  const dense = isNarrow && axis.days > 14;

  if (vacuumEmpty(data)) {
    return (
      <section className={styles.board} data-vacuum="board">
        <div className={styles.head}>
          <span className={styles.title}>{t('subscription_advice.vacuum.title')}</span>
        </div>
        <p className={styles.empty} data-vacuum-empty="true">{t('subscription_advice.empty_title')}</p>
      </section>
    );
  }

  return (
    <section
      className={styles.board}
      data-vacuum="board"
      data-vacuum-range={range}
      data-vacuum-narrow={isNarrow ? 'true' : 'false'}
      data-vacuum-dense={dense ? 'true' : 'false'}
    >
      <div className={styles.head}>
        <span className={styles.title}>{t('subscription_advice.vacuum.title')}</span>
        <Segmented<7 | 30>
          className={styles.range}
          size="small"
          value={range === 30 ? 30 : 7}
          onChange={(value) => onRangeChange(value === 30 ? 30 : 7)}
          options={VACUUM_RANGES.map((days) => ({
            value: days as 7 | 30,
            label: t(days === 30 ? 'subscription_advice.vacuum.range_30' : 'subscription_advice.vacuum.range_7'),
          }))}
        />
      </div>
      <div className={styles.axis} aria-hidden="true">
        {ticks.map((tick) => (
          <span
            key={tick.atMS}
            className={styles.tick}
            style={{ left: `${tick.left}%`, transform: tickShift(tick.left) }}
            data-vacuum-tick={tick.label}
          >
            {tick.label}
          </span>
        ))}
        <span className={styles['axis-today']} style={{ left: `${nowLeft}%` }} data-vacuum-today={dayLabel(axis.todayMS)}>
          {t('subscription_advice.vacuum.today')}
        </span>
      </div>
      <div className={styles.timeline}>
        {classes.map((entry) => (
          <ClassBlock key={entry.className} entry={entry} nowLeft={nowLeft} dense={dense} />
        ))}
      </div>
    </section>
  );
};

/** Keep the first and last date label inside the plot instead of clipping half of it (AC-40). */
function tickShift(left: number): string {
  if (left <= 0.5) return 'translateX(0)';
  if (left >= 99.5) return 'translateX(-100%)';
  return 'translateX(-50%)';
}

function ClassBlock({ entry, nowLeft, dense }: { entry: VacuumClassView; nowLeft: number; dense: boolean }) {
  const t = useT();
  const quiet = !entry.hasStuckCard && !entry.readingsAbsent;

  return (
    <section
      className={styles.class}
      data-vacuum-class={entry.className}
      data-vacuum-quiet={quiet || entry.readingsAbsent ? 'true' : 'false'}
    >
      <div className={styles['class-head']}>
        <span className={styles['class-name']}>{t(classNameKey(entry.className))}</span>
        <span className={styles['class-count']}>{t('subscription_advice.class.card_count', { n: entry.cardCount })}</span>
      </div>
      {entry.readingsAbsent
        ? (
          <div className={styles.stale} data-vacuum-stale="true">
            <span>{t('subscription_advice.alert.stale')}</span>
            <Link to={OAUTH_MANAGEMENT_PATH} className={styles['action-link']} data-vacuum-action="refresh">
              {t('subscription_advice.state.refresh')}
            </Link>
          </div>
        )
        : quiet
          ? (
            // No card is stuck, so the class folds down to the one row that says how many still
            // work, over the same shared axis (AC-33).
            <div className={styles.rows} data-vacuum-quiet-note="true">
              <UsableRow steps={entry.usable} cardCount={entry.cardCount} narrow={dense} />
            </div>
          )
          : (
            <div className={styles.body}>
              <div className={styles.rows}>
                {entry.lanes.map((lane) => (
                  <LaneRow
                    key={lane.authIndex}
                    name={lane.authIndex}
                    state={lane.state}
                    evidence={lane.evidence}
                    segments={lane.segments}
                  />
                ))}
                <UsableRow steps={entry.usable} cardCount={entry.cardCount} narrow={dense} />
              </div>
              {/* The gap and cover bands run over every row of the class, not just one (AC-33, AC-44). */}
              <div className={styles.overlay} aria-hidden="true">
                <span className={styles['today-line']} style={{ left: `${nowLeft}%` }} />
                {entry.gaps.map((gap, index) => <GapBand key={`gap-${index}`} gap={gap} dense={dense} />)}
                {entry.laborCovers.map((cover, index) => (
                  <CoverBand key={`cover-${index}`} cover={cover} dense={dense} />
                ))}
              </div>
            </div>
          )}
      <Actions actions={entry.actions} className={entry.className} />
    </section>
  );
}

function LaneRow({ name, state, evidence, segments }: {
  name: string;
  state: string;
  evidence: 'measured' | 'estimated' | 'stale' | null;
  segments: LayeredSegment[];
}) {
  const t = useT();
  return (
    <div className={styles.lane} data-vacuum-lane={name}>
      <span className={styles['lane-label']}>
        <span className={styles['lane-name']}>{name}</span>
        {/* The word a measured or estimated stretch is labelled with (AC-34); a stale row has no
            bar to attach a word to. */}
        {(evidence === 'measured' || evidence === 'estimated') && (
          <span className={styles['lane-tag']}>
            {t(evidence === 'measured' ? 'subscription_advice.measured' : 'subscription_advice.estimated')}
          </span>
        )}
      </span>
      <span className={styles.track} data-vacuum-lane-state={state}>
        {segments.map((segment, index) => (
          <React.Fragment key={`${segment.kind}-${index}`}>
            <span
              className={SEGMENT_STYLE[segmentClassKey(segment.kind)]}
              style={{ left: `${segment.left}%`, width: `${segment.width}%` }}
              data-vacuum-segment={segment.kind}
              data-vacuum-evidence={segment.isEstimated ? 'estimated' : 'measured'}
            >
              {segment.label !== '' && !segment.labelAfter && (
                <span className={styles['segment-label']}>{segment.label}</span>
              )}
            </span>
            {segment.label !== '' && (
              <span
                className={styles['reset-line']}
                style={{ left: `${segment.left + segment.width}%` }}
                data-vacuum-reset={segment.label}
              />
            )}
            {segment.label !== '' && segment.labelAfter && (
              <span
                className={styles['segment-label-after']}
                style={{ left: `${segment.left + segment.width}%` }}
              >
                {segment.label}
              </span>
            )}
          </React.Fragment>
        ))}
      </span>
    </div>
  );
}

/**
 * "N of the class's cards are still usable, M of them through this stretch" (AC-56). N is the
 * class's card count and M the sample that holds over the stretch, so the row reads N/M and the
 * number moves as the step line changes. A stretch too narrow for a bare count keeps the compact
 * "M/N" and leans on its title for the full sentence, rather than dropping the number (AC-40).
 */
function UsableRow({ steps, cardCount, narrow }: { steps: UsableStep[]; cardCount: number; narrow: boolean }) {
  const t = useT();
  return (
    <div className={styles.usable} data-vacuum-usable="true">
      <span className={styles['usable-name']}>{t('subscription_advice.vacuum.usable', { n: cardCount })}</span>
      <span className={styles.track}>
        {steps.map((step, index) => {
          const compact = `${step.count}/${cardCount}`;
          const label = t('subscription_advice.vacuum.usable_at', { n: cardCount, m: step.count });
          return (
            <span
              key={`${step.left}-${index}`}
              className={step.count === 0 ? styles['usable-zero'] : styles['usable-count']}
              style={{ left: `${step.left}%`, width: `${step.width}%` }}
              data-vacuum-usable-step={step.count}
              title={label}
            >
              <span className={step.width >= (narrow ? 8 : 3) ? styles['usable-num'] : styles['usable-compact']}>
                {step.width >= (narrow ? 8 : 3) ? step.count : compact}
              </span>
            </span>
          );
        })}
      </span>
    </div>
  );
}

function GapBand({ gap, dense }: { gap: SpanGeometry; dense: boolean }) {
  return (
    <span
      className={gap.isEstimated ? styles['gap-estimated'] : styles['gap-measured']}
      style={{ left: `${gap.left}%`, width: `${gap.width}%` }}
      data-vacuum-gap={gap.isEstimated ? 'estimated' : 'measured'}
      data-vacuum-gap-span={`${gap.fromLabel}/${gap.toLabel}`}
      title={gap.rangeLabel}
      aria-label={gap.rangeLabel}
    >
      {!dense && <span className={styles['band-label']}>{gap.rangeLabel}</span>}
    </span>
  );
}

function CoverBand({ cover, dense }: { cover: SpanGeometry; dense: boolean }) {
  const t = useT();
  return (
    <span
      className={cover.isEstimated ? styles['cover-estimated'] : styles['cover-measured']}
      style={{ left: `${cover.left}%`, width: `${cover.width}%` }}
      data-vacuum-cover={cover.isEstimated ? 'estimated' : 'measured'}
      aria-label={t('subscription_advice.coverage_label.labor_covers')}
    >
      {!dense && <span className={styles['band-label']}>{t('subscription_advice.coverage_label.labor_covers')}</span>}
    </span>
  );
}

/**
 * The class's departure controls (AC-39): a stagger and a lending link for a gap, lending alone for a
 * covered class, nothing else - the block writes no advice. A narrow class folds them onto their own
 * lines (AC-40).
 *
 * The stagger entry is a disabled placeholder until P15's package catalogue lands: there is no route
 * to the catalogue yet, so a live link could only point back at this page and read as if it worked.
 * It carries the reason in its title instead.
 */
function Actions({ actions, className }: { actions: VacuumAction[]; className: AdviceClass }) {
  const t = useT();
  if (actions.length === 0) return null;
  return (
    <div className={styles.actions} data-vacuum-actions={className}>
      {actions.map((action) => (
        action === 'stagger'
          ? (
            <button
              key={action}
              type="button"
              className={styles['action-button']}
              disabled
              aria-disabled="true"
              title={t('subscription_advice.vacuum.stagger_pending')}
              data-vacuum-action="stagger"
            >
              {t('subscription_advice.vacuum.stagger_reset')}
            </button>
          )
          : (
            <Link key={action} to={QUOTA_LENDING_PATH} className={styles['action-button']} data-vacuum-action="lending">
              {t('subscription_advice.vacuum.go_lending')}
            </Link>
          )
      ))}
    </div>
  );
}

export default VacuumBoard;
