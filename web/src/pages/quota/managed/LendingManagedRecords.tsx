import clsx from 'clsx';
import { Button } from 'antd';
import { useInfiniteQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { fetchLendingAdjustments, type LendingAdjustmentItem } from '../../../api/lendingManaged';
import { useT } from '../../../i18n';
import { formatShortDateTime } from '../quotaFormat';
import styles from './LendingManaged.module.css';

function recordName(item: LendingAdjustmentItem): string {
  return item.display_name || item.name || item.auth_index;
}

const RESULT_KEYS: Record<LendingAdjustmentItem['result'], string> = {
  success: 'quota.lending.managed.record_applied',
  uncertain: 'quota.lending.managed.record_uncertain',
  failure: 'quota.lending.managed.record_failed',
};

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
  // This list answers "what did the loop change"; a revert is a separate action read from its own
  // response, so it stays out even though the endpoint can return it (PRD 6.4, Q-19).
  const items = (query.data?.pages.flatMap((page) => page.items) ?? [])
    .filter((item) => item.action === 'write');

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
        {items.map((item) => (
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
              {item.old_priority ?? '—'}
              {' → '}
              {item.new_priority ?? '—'}
              {' · '}
              {t(RESULT_KEYS[item.result])}
            </span>
            <span className={styles['record-reason']}>
              {item.reason
                ? t('quota.lending.managed.record_reason', { reason: item.reason })
                : ''}
            </span>
          </li>
        ))}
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
