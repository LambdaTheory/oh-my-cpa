import { useQuery } from '@tanstack/react-query';
import { fetchLendingManaged } from '../../../api/lendingManaged';

export const LENDING_MANAGED_QUERY_KEY = ['lending-managed'] as const;

/**
 * The managed providers, read on their own endpoint rather than from the lending page's payload.
 *
 * The emergency stop and the page header must survive a lending read that failed or went missing
 * (AC-50), so they cannot depend on `lending`. Polling starts only once something is managed: an
 * unmanaged console pays one read when the page opens and nothing after that.
 */
export function useLendingManagedList() {
  return useQuery({
    queryKey: LENDING_MANAGED_QUERY_KEY,
    queryFn: fetchLendingManaged,
    staleTime: 15_000,
    refetchInterval: (query) => ((query.state.data?.providers.length ?? 0) > 0 ? 60_000 : false),
  });
}
