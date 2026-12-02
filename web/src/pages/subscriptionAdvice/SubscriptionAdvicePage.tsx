import React from 'react';
import { Button } from 'antd';
import { Link, useLocation, useNavigate } from 'react-router-dom';
import { EmptyState } from '../../components/common/EmptyState';
import { PageHeader } from '../../components/common/PageHeader';
import { PageLoading } from '../../components/common/PageLoading';
import { ArrowLeftOutlined, DollarOutlined } from '../../components/icons';
import { LoadFailure } from '../../components/feedback';
import { languageLocale, useI18n, useT } from '../../i18n';
import { useTimeZone } from '../../utils/TimeZoneProvider';
import { getDateTimeFormatter } from '../../utils/dateTimeFormat';
import { OAUTH_MANAGEMENT_PATH, QUOTA_LENDING_PATH, hasPreviousHistoryEntry } from '../../types/quotaLendingMount';
import { api } from '../../api/client';
import { isDemoMode } from '../../types/demoMode';
import {
  SUBSCRIPTION_ADVICE_BACK_LABEL_KEY,
  SUBSCRIPTION_ADVICE_NAV_LABEL_KEY,
} from '../../types/subscriptionAdviceMount';
import type { SubscriptionAdviceResponse, SubscriptionAdviceVacuumResponse } from '../../types/subscriptionAdvice';
import { ClassGrid } from './ClassGrid';
import { EvidencePanel } from './EvidencePanel';
import { PricePanel } from './PricePanel';
import { VacuumBoard } from './VacuumBoard';
import { orderedClasses, subscriptionAdvicePreview } from './gridModel';
import { DEFAULT_VACUUM_RANGE, vacuumPreview } from './vacuumModel';
import styles from './page.module.css';

/**
 * What the page header and the body need from the daily result before P8 serves it: the coverage
 * small note, the instant the reading was produced, and - once P12's grid exists - the whole
 * response the cells draw from.
 */
export interface SubscriptionAdviceReading {
  /** Days from the earliest usable reading to now; `null` when there is no reading at all. */
  coverageDays: number | null;
  /** When the daily result was produced; `null` while the read is not connected. */
  generatedAtMS: number | null;
  /**
   * The typed daily result the grid draws, from the real endpoint. `null` is the honest
   * empty state: no usable reading exists yet.
   */
  advice?: SubscriptionAdviceResponse | null;
  /** The vacuum timeline, read separately so the range control re-reads at its own horizon. */
  vacuum?: SubscriptionAdviceVacuumResponse | null;
  /**
   * True when this reading is the labelled preview rather than the endpoint's answer.
   * The page marks it, so a visitor is never shown stand-in numbers as if they were read.
   */
  isPreview?: boolean;
}

export type SubscriptionAdviceReader = () => Promise<SubscriptionAdviceReading>;

// Built once: the preview is a typed stand-in the reader falls back to, not a new object per read.
const preview = subscriptionAdvicePreview();
// Built once, like the grid preview: the board must not see a new object on every render.
const vacuum = vacuumPreview();
const previewReading: SubscriptionAdviceReading = {
  coverageDays: preview.coverage_days,
  generatedAtMS: preview.generated_at_ms,
  advice: preview,
  vacuum,
  isPreview: true,
};

/**
 * The default reader reads the four real endpoints (P8).
 *
 * The main read is the page's verdict; the vacuum is a separate read so the range control
 * can ask for its own horizon. The main answer can be the `{ code: 'readings_absent' }`
 * empty state rather than a class list, and that is a real answer, not a failure: the page
 * then shows its empty state (AC-23). Only a thrown error - or the demonstration, whose API
 * has nothing behind it - resolves the labelled preview instead, and the page marks it.
 *
 * A preview answer is never claimed as a reading: it carries `isPreview`, and the page says
 * so, so a visitor to the demonstration does not mistake stand-in figures for their own.
 */
const readFromEndpoint: SubscriptionAdviceReader = async () => {
  try {
    const advice = await api.getSubscriptionAdvice();
    if (!advice || !Array.isArray(advice.classes)) {
      // The empty state: a real answer, so the page draws "no usable reading" rather than a
      // preview. The demonstration is the exception this slice keeps: its served dataset may
      // predate the advice seed, so a demonstration that reads the empty state shows the
      // labelled preview instead - marked, never as if it were the visitor's own reading.
      if (isDemoMode()) return previewReading;
      return { coverageDays: null, generatedAtMS: advice?.generated_at_ms ?? null, advice: null, vacuum: null };
    }
    const vacuum = await api.getSubscriptionAdviceVacuum(advice.window_days || undefined).catch(() => null);
    return {
      coverageDays: advice.coverage_days,
      generatedAtMS: advice.generated_at_ms,
      advice,
      vacuum,
    };
  } catch {
    // The demonstration serves no advice data and a self-hosted install can fail the read; in
    // both cases the page keeps something to draw and says it is a preview rather than going blank.
    return previewReading;
  }
};

interface SubscriptionAdvicePageProps {
  /** Injected by the browser check and by P8; the route mounts the page with the default. */
  reader?: SubscriptionAdviceReader;
  /** P14 owns the price panel; the grid's controls hand the intent up here. */
  onFillPrice?: () => void;
}

type ShellState =
  | { status: 'loading' }
  | { status: 'failed'; error: unknown }
  | { status: 'loaded'; reading: SubscriptionAdviceReading };

/**
 * The most recent reading this tab has produced, and the reader that produced it.
 *
 * The daily result changes once a day, so a read that fails after a successful one must not take
 * the last answer off the screen - and it has to survive the page being closed and reopened,
 * because the failure is usually discovered on the next visit. One module-level slot is enough
 * for one tab: it holds only the coverage days and the time, never a credential or a price. It is
 * keyed by the reader so a different endpoint never inherits another one's answer.
 */
let lastReading: { reader: SubscriptionAdviceReader; reading: SubscriptionAdviceReading } | null = null;

function retainedReading(reader: SubscriptionAdviceReader): SubscriptionAdviceReading | null {
  return lastReading?.reader === reader ? lastReading.reading : null;
}

/**
 * The subscription advice page: which plan to buy, per class of card.
 *
 * This is the page shell. The header carries the title, the data coverage small note and the price
 * entry; the body carries the empty state, a failed read and, from P12, the two class blocks with
 * the quota vacuum. Until those blocks exist a reading shows nothing below the header rather than
 * an explanation, which AC-30 keeps off the main screen.
 *
 * A failed read keeps the previous reading and its time on screen: the result is a daily one, and
 * yesterday's is still a better answer than a page that went blank while the read recovers.
 */
export const SubscriptionAdvicePage: React.FC<SubscriptionAdvicePageProps> = ({ reader = readFromEndpoint, onFillPrice }) => {
  const t = useT();
  const { lang } = useI18n();
  // The console's time zone, not the browser's: every other timestamp on the console is painted in
  // the zone the reader chose, and a stale-result line in a different zone reads as a wrong time.
  const timeZone = useTimeZone();
  const navigate = useNavigate();
  const { key } = useLocation();
  // Always start loading, even when a previous reading is retained: the retained reading is only a
  // fallback for a read that actually fails, so a revisit must not paint a failure before the read
  // has returned.
  const [state, setState] = React.useState<ShellState>({ status: 'loading' });
  const [attempt, setAttempt] = React.useState(0);
  // The header's "fill prices", a cell's control and the evidence panel's "to fill" all open this
  // one drawer (AC-14). It is the page's state so all three entries share it.
  const [priceOpen, setPriceOpen] = React.useState(false);
  // The vacuum block's horizon lives here so the switch survives a re-read; seven is the default
  // (AC-32). The board states the default through the control's value, not a caption.
  const [vacuumRange, setVacuumRange] = React.useState<number>(DEFAULT_VACUUM_RANGE);
  // The router stores its position in `history.state.idx`. Index 0 - or no state, as on a direct
  // open - has nothing behind it, so the back control must not be offered there.
  const canGoBack = React.useMemo(
    () => hasPreviousHistoryEntry(window.history.state as { idx?: unknown } | null),
    [key],
  );

  React.useEffect(() => {
    let cancelled = false;
    reader().then(
      (reading) => {
        if (cancelled) return;
        lastReading = { reader, reading };
        setState({ status: 'loaded', reading });
      },
      (error: unknown) => {
        if (cancelled) return;
        setState({ status: 'failed', error });
      },
    );
    return () => { cancelled = true; };
  }, [reader, attempt]);

  // A failure shows yesterday's answer only after it is established that this read failed; the
  // loading state never borrows it.
  const reading = state.status === 'loaded' ? state.reading : state.status === 'failed' ? retainedReading(reader) : null;
  const failure = state.status === 'failed' ? state.error : undefined;
  const coverage = reading?.coverageDays;
  const generatedAt = reading?.generatedAtMS ?? null;
  // Empty when the fallback reading carries no instant: the stale-result line says "Showing the
  // result from {time}", and an empty time would render as "from" with nothing after it.
  const lastResultTime = generatedAt === null ? '' : getDateTimeFormatter(languageLocale(lang), {
    timeZone,
    dateStyle: 'medium',
    timeStyle: 'short',
  }).format(generatedAt);
  const advice = reading?.advice ?? null;
  // The vacuum the reader resolved; the labelled module preview stands in only when the read
  // did not carry one, so the block still has a shape to draw without inventing an endpoint.
  const vacuumData = reading?.vacuum ?? vacuum;
  const hasCoverage = coverage !== null && coverage !== undefined;
  const fillPrice = onFillPrice ?? (() => setPriceOpen(true));

  return (
    <div className={`terminal-page terminal-page-stack ${styles.page}`} data-subscription-advice="page">
      <PageHeader
        title={t(SUBSCRIPTION_ADVICE_NAV_LABEL_KEY)}
        subtitle={coverage === null || coverage === undefined
          ? undefined
          : t('subscription_advice.coverage', { days: coverage })}
        actions={(
          <>
            {canGoBack && (
              <Button icon={<ArrowLeftOutlined />} onClick={() => navigate(-1)}>
                {t(SUBSCRIPTION_ADVICE_BACK_LABEL_KEY)}
              </Button>
            )}
            <Button
              type="primary"
              icon={<DollarOutlined />}
              onClick={fillPrice}
              data-subscription-advice-price="open"
            >
              {t('subscription_advice.price_action')}
            </Button>
          </>
        )}
      />
      {state.status === 'loading' && <PageLoading variant="block" />}
      {state.status === 'failed' && reading === null && (
        <LoadFailure
          title={t('subscription_advice.read_failed')}
          error={failure}
          onRetry={() => setAttempt((count) => count + 1)}
        />
      )}
      {state.status === 'failed' && reading !== null && (
        <LoadFailure
          tone="warning"
          title={t('subscription_advice.read_failed')}
          detail={lastResultTime === '' ? undefined : t('subscription_advice.last_result', { time: lastResultTime })}
          error={lastResultTime === '' ? failure : undefined}
          onRetry={() => setAttempt((count) => count + 1)}
        />
      )}
      {state.status === 'loaded' && coverage === null && (
        <EmptyState title={t('subscription_advice.empty_title')}>
          <Link to={OAUTH_MANAGEMENT_PATH}>{t('subscription_advice.empty_go_oauth')}</Link>
        </EmptyState>
      )}
      {/* A preview reading (the demonstration, or a read that failed) is marked, so stand-in
          numbers are never read as the visitor's own quota. */}
      {advice !== null && hasCoverage && reading?.isPreview === true && (
        <p className={styles.previewNotice} data-subscription-advice-preview="true">
          {t('subscription_advice.preview_notice')}
        </p>
      )}
      {/* The grid is P12. A reading with no usable quotas keeps the empty state above instead. */}
      {advice !== null && hasCoverage && (
        <>
          <ClassGrid advice={advice} refreshPath={OAUTH_MANAGEMENT_PATH} onFillPrice={fillPrice} />
          {/* The quota vacuum is a block on the same page, under both class cells (AC-31). It
              reads its own endpoint; the typed preview stands in only when that read is absent. */}
          <VacuumBoard
            data={vacuumData}
            range={vacuumRange}
            onRangeChange={(next) => { setVacuumRange(next); }}
          />
        </>
      )}
      {/* One "see the evidence" disclosure per class, under the grid. P12 owns the cell and will
          move this into it; the panel lands here so the real route can open it (AC-6). */}
      {advice !== null && hasCoverage && orderedClasses(advice).map((block) => (
        <EvidencePanel
          key={block.class}
          block={block}
          onFillPrice={fillPrice}
          lendingPath={QUOTA_LENDING_PATH}
        />
      ))}
      {/* The price panel: header, cell and evidence "to fill" entries share this drawer (AC-14).
          A save takes effect at the next update, so it re-reads rather than editing the screen. */}
      <PricePanel
        open={priceOpen}
        onClose={() => setPriceOpen(false)}
        onSaved={() => setAttempt((count) => count + 1)}
      />
    </div>
  );
};
