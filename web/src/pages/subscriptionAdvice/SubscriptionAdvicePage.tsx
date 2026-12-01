import React from 'react';
import { Button } from 'antd';
import { Link, useLocation, useNavigate } from 'react-router-dom';
import { EmptyState } from '../../components/common/EmptyState';
import { PageHeader } from '../../components/common/PageHeader';
import { PageLoading } from '../../components/common/PageLoading';
import { ArrowLeftOutlined, DollarOutlined } from '../../components/icons';
import { LoadFailure } from '../../components/feedback';
import { languageLocale, useI18n, useT } from '../../i18n';
import { OAUTH_MANAGEMENT_PATH, hasPreviousHistoryEntry } from '../../types/quotaLendingMount';
import {
  SUBSCRIPTION_ADVICE_BACK_LABEL_KEY,
  SUBSCRIPTION_ADVICE_NAV_LABEL_KEY,
} from '../../types/subscriptionAdviceMount';
import styles from './page.module.css';

/**
 * What the page header and the body need from the daily result before P12-P17 draw their blocks:
 * the coverage small note, and the instant the reading was produced, for the stale-failure line.
 */
export interface SubscriptionAdviceReading {
  /** Days from the earliest usable reading to now; `null` when there is no reading at all. */
  coverageDays: number | null;
  /** When the daily result was produced; `null` while the read is not connected. */
  generatedAtMS: number | null;
}

export type SubscriptionAdviceReader = () => Promise<SubscriptionAdviceReading>;

/**
 * The reading the shell shows until the daily result endpoint lands in P8.
 *
 * The endpoint is not part of this slice, so the shell resolves "no usable reading" rather than
 * inventing one: the page then shows the state AC-23 asks for instead of a blank frame. P8 swaps
 * this for the real request; nothing else on the page changes with it.
 */
const readWithoutEndpoint: SubscriptionAdviceReader = () => Promise.resolve({
  coverageDays: null,
  generatedAtMS: null,
});

interface SubscriptionAdvicePageProps {
  /** Injected by the browser check and by P8; the route mounts the page with the default. */
  reader?: SubscriptionAdviceReader;
}

type ShellState =
  | { status: 'loading' }
  | { status: 'failed'; reading: SubscriptionAdviceReading | null; error: unknown }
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
 * entry; the body carries the empty state, a failed read and the two class blocks with the quota
 * vacuum. The blocks themselves are P12-P17, so until they exist the body names that once rather
 * than drawing an empty grid that would read as "no class has anything to say".
 *
 * A failed read keeps the previous reading and its time on screen: the result is a daily one, and
 * yesterday's is still a better answer than a page that went blank while the read recovers.
 */
export const SubscriptionAdvicePage: React.FC<SubscriptionAdvicePageProps> = ({ reader = readWithoutEndpoint }) => {
  const t = useT();
  const { lang } = useI18n();
  const navigate = useNavigate();
  const { key } = useLocation();
  const [state, setState] = React.useState<ShellState>(() => (
    retainedReading(reader) === null
      ? { status: 'loading' }
      : { status: 'failed', reading: retainedReading(reader), error: undefined }
  ));
  const [attempt, setAttempt] = React.useState(0);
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
        setState({ status: 'failed', reading: retainedReading(reader), error });
      },
    );
    return () => { cancelled = true; };
  }, [reader, attempt]);

  const reading = state.status === 'loaded' ? state.reading : state.status === 'failed' ? state.reading : null;
  const failure = state.status === 'failed' ? state.error : undefined;
  const coverage = reading?.coverageDays;
  const generatedAt = reading?.generatedAtMS ?? null;
  const lastResultTime = generatedAt === null ? '' : new Date(generatedAt).toLocaleString(languageLocale(lang), {
    dateStyle: 'medium',
    timeStyle: 'short',
  });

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
            {/* The panel is P14. The entry exists now so the page keeps one primary action; it is
                disabled, so it cannot promise a panel that is not there. */}
            <Button type="primary" icon={<DollarOutlined />} disabled data-subscription-advice-price="pending">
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
          detail={t('subscription_advice.last_result', { time: lastResultTime })}
          onRetry={() => setAttempt((count) => count + 1)}
        />
      )}
      {state.status === 'loaded' && coverage === null && (
        <EmptyState title={t('subscription_advice.empty_title')}>
          <Link to={OAUTH_MANAGEMENT_PATH}>{t('subscription_advice.empty_go_oauth')}</Link>
        </EmptyState>
      )}
      {(state.status === 'loaded' || (state.status === 'failed' && reading !== null)) && coverage !== null && (
        <p className={styles.pending} data-subscription-advice-pending="blocks">
          {t('subscription_advice.pending_blocks')}
        </p>
      )}
    </div>
  );
};
