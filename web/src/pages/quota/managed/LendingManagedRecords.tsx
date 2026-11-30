import clsx from 'clsx';
import { Button } from 'antd';
import { useInfiniteQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { fetchLendingAdjustments, type LendingAdjustmentItem } from '../../../api/lendingManaged';
import { useT, type TFunc } from '../../../i18n';
import { formatShortDateTime } from '../quotaFormat';
import styles from './LendingManaged.module.css';

function recordName(item: LendingAdjustmentItem): string {
  return item.display_name || item.name || item.auth_index;
}

const RESULT_KEYS: Record<LendingAdjustmentItem['result'], string> = {
  success: 'quota.lending.managed.record_applied',
  uncertain: 'quota.lending.managed.record_uncertain',
  failure: 'quota.lending.managed.record_failed',
  in_progress: 'quota.lending.managed.record_in_progress',
};

/**
 * The backend stores the reason as free text. Until it sends a stable code, the console maps the
 * exact strings it writes today and shows nothing for anything else; the raw sentence is never
 * rendered, in any language (PM decision on F-4).
 */
const RECORD_REASON_KEYS: Record<string, string> = {
  '按推荐配置': 'quota.lending.managed.record_reason_manual',
  '撤回': 'quota.lending.managed.record_reason_revert',
  'The recommended order changed': 'quota.lending.managed.record_reason_order',
  'Joining managed hosting': 'quota.lending.managed.record_reason_join',
};

const RETRY_REASON = /^重试时读到已是 (.+)$/;

function recordReasonText(reason: string, t: TFunc): string {
  const key = RECORD_REASON_KEYS[reason];
  if (key) return t(key);
  const retry = RETRY_REASON.exec(reason);
  return retry ? t('quota.lending.managed.record_reason_retry', { n: retry[1] }) : '';
}

/**
 * The adjustment log behind the status bar's "Records" control.
 *
 * One row per card actually attempted, newest first. It is asked for only while it is open, so a
 * page that never opens it pays no request; "older" asks the next page rather than widening the
 * first one, so the newest rows stay the ones the operator sees first.
 */
export function LendingManagedRecords({ provider }: { provider: string }) {
  const t = useT();
  const query = useInfiniteQuery({
    queryKey: ['lending-managed-adjustments', provider],
    queryFn: ({ pageParam }) => fetchLendingAdjustments({
      provider,
      limit: 20,
      cursor: pageParam || undefined,
    }),
    initialPageParam: '',
    getNextPageParam: (page) => page.next_cursor || undefined,
  });
  // Every write is listed, and a revert is a write: AC-37 and case M-68 want the undo to leave its
  // own record beside the change it undid. Pause, resume, leave and pause-all stay out (Q-19).
  const items = query.data?.pages.flatMap((page) => page.items) ?? [];

  if (query.isLoading) {
    return <p className={styles['records-empty']}>{t('common.loading')}</p>;
  }
  if (query.isError && items.length === 0) {
    return (
      <p className={styles['records-empty']} data-lending-managed-records-error="true">
        {t('quota.lending.managed.record_empty')}
        {' '}
        <Button size="small" onClick={() => { void query.refetch(); }}>{t('common.retry')}</Button>
      </p>
    );
  }
  if (items.length === 0) {
    return <p className={styles['records-empty']}>{t('quota.lending.managed.record_empty')}</p>;
  }

  return (
    <div className={styles.records} data-lending-managed-records="true">
      <ul className={styles['result-list']}>
        {items.map((item) => {
          const reason = recordReasonText(item.reason, t);
          return (
            <li
              key={item.id}
              className={clsx(styles.record, item.result === 'failure' && styles['record-failed'])}
              data-lending-managed-record={item.id}
            >
              <span className={styles['record-when']}>
                {t('quota.lending.managed.record_time_source', {
                  time: formatShortDateTime(item.occurred_at_ms),
                  source: t(item.source === 'auto'
                    ? 'quota.lending.managed.source_auto'
                    : 'quota.lending.managed.source_manual'),
                })}
              </span>
              <span className={styles['record-move']}>
                {recordName(item)}
                {' '}
                {item.old_priority ?? 0}
                {' → '}
                {item.new_priority ?? '—'}
                {' · '}
                {t(RESULT_KEYS[item.result])}
              </span>
              <span className={styles['record-reason']}>
                {reason ? t('quota.lending.managed.record_reason', { reason }) : ''}
              </span>
            </li>
          );
        })}
      </ul>
      <div className={styles['records-tools']}>
        {query.hasNextPage && (
          <Button
            size="small"
            loading={query.isFetchingNextPage}
            onClick={() => { void query.fetchNextPage(); }}
            data-lending-managed-records-older="true"
          >
            {t('quota.lending.managed.record_older')}
          </Button>
        )}
        <Link to="/audit">{t('quota.lending.managed.record_audit')}</Link>
      </div>
    </div>
  );
}
