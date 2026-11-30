import React from 'react';
import { Button } from 'antd';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useLocation, useNavigate } from 'react-router-dom';
import { api } from '../../api/client';
import { PageHeader } from '../../components/common/PageHeader';
import { PageLoading } from '../../components/common/PageLoading';
import { LoadFailure } from '../../components/feedback';
import { ArrowLeftOutlined } from '../../components/icons';
import { useVisibleNow } from '../../hooks/useVisibleNow';
import { useT } from '../../i18n';
import { LendingAdviceView } from './LendingAdviceView';
import { mergeApplyIntoOverview, mergeRevertIntoOverview } from './apply/lendingWriteModel';
import { LendingManagedJoinButton } from './managed/LendingManagedJoinButton';
import { LendingManagedPauseAll } from './managed/LendingManagedPauseAll';
import { LendingManagedStatusBar } from './managed/LendingManagedStatusBar';
import { providerPools } from './managed/managedCopy';
import { useLendingManagedList } from './managed/useLendingManagedList';
import type { LendingWriteResponse } from '../../api/lendingWrite';
import type { LendingOverview, QuotaOverviewResponse } from '../../types/quota';
import { QUOTA_LENDING_BACK_LABEL_KEY, hasPreviousHistoryEntry } from '../../types/quotaLendingMount';

/**
 * The quota lending page: every pool's complete, read-only advice.
 *
 * It shares the OAuth workspace's `['management-quota']` query and its `useVisibleNow` clock, so
 * opening it costs no extra request and its figures agree with the header entry and the drawer.
 * The address and the menu label come from `quotaLendingMount.ts`, so a navigation redesign
 * groups the page without touching this file.
 *
 * `headerExtra` is the route's slot for a page-level control the page does not own; managed
 * hosting puts "pause all" there. It renders after the back control, at the page's primary edge.
 */
export const QuotaLendingPage: React.FC<{ headerExtra?: React.ReactNode }> = ({ headerExtra }) => {
  const t = useT();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { key } = useLocation();
  const visibleNow = useVisibleNow();
  const quotaQuery = useQuery({
    queryKey: ['management-quota'],
    queryFn: api.getQuotaOverview,
    refetchInterval: 60_000,
    staleTime: 15_000,
    placeholderData: keepPreviousData,
  });
  const canGoBack = React.useMemo(
    () => hasPreviousHistoryEntry(window.history.state as { idx?: unknown } | null),
    [key],
  );
  const lending = quotaQuery.data?.lending;
  // "Pause all" is the page's only emergency stop: it must exist even when the lending payload
  // failed or is missing, so its presence comes from the managed list and not from `lending`.
  const managedQuery = useLendingManagedList();
  const hasManaged = (managedQuery.data?.providers.length ?? 0) > 0;
  const patchLending = (merge: (old: LendingOverview | null | undefined) => LendingOverview | null | undefined) => {
    queryClient.setQueryData<QuotaOverviewResponse>(['management-quota'], (old) => (
      old ? { ...old, lending: merge(old.lending) } : old
    ));
  };

  return (
    <div className="terminal-page terminal-page-stack">
      <PageHeader
        title={t('quota.lending.title')}
        actions={(canGoBack || headerExtra || hasManaged) ? (
          <>
            {canGoBack && (
              <Button icon={<ArrowLeftOutlined />} onClick={() => navigate(-1)}>
                {t(QUOTA_LENDING_BACK_LABEL_KEY)}
              </Button>
            )}
            {headerExtra}
            <LendingManagedPauseAll />
          </>
        ) : undefined}
      />
      {quotaQuery.isLoading ? (
        <PageLoading variant="block" />
      ) : quotaQuery.isError && !quotaQuery.data ? (
        <LoadFailure
          title={t('omc.quota_read_failed')}
          error={quotaQuery.error}
          onRetry={() => { void quotaQuery.refetch(); }}
        />
      ) : (
        <LendingAdviceView
          mode="page"
          lending={lending}
          nowMS={visibleNow}
          poolHeaderActions={lending ? (pool) => (
            <LendingManagedJoinButton
              pool={pool}
              providerPools={providerPools(lending, pool.provider)}
              lending={lending}
            />
          ) : undefined}
          poolStatusBar={lending ? (pool) => (
            <LendingManagedStatusBar pool={pool} writeEnabled={lending.write_enabled === true} />
          ) : undefined}
          onApplied={(response: LendingWriteResponse) => patchLending((old) => mergeApplyIntoOverview(old, response))}
          onReverted={(response: LendingWriteResponse) => patchLending((old) => mergeRevertIntoOverview(old, response))}
        />
      )}
    </div>
  );
};
