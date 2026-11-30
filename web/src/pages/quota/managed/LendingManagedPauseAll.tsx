import { Button } from 'antd';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { apiErrorCode } from '../../../api/client';
import { pauseAllLendingManaged } from '../../../api/lendingManaged';
import { useToast } from '../../../components/feedback';
import { useT } from '../../../i18n';
import { managedErrorText } from './managedCopy';
import { LENDING_MANAGED_QUERY_KEY, useLendingManagedList } from './useLendingManagedList';

/**
 * The page header's emergency stop.
 *
 * It exists only while something is managed - a page with nothing under management has nothing to
 * stop - and it stays available while the web master switch is off, because pausing writes nothing.
 * It reads the managed list itself so a failed or missing lending payload cannot hide it.
 */
export function LendingManagedPauseAll() {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const managedQuery = useLendingManagedList();
  const mutation = useMutation({
    mutationFn: pauseAllLendingManaged,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['management-quota'] });
      void queryClient.invalidateQueries({ queryKey: LENDING_MANAGED_QUERY_KEY });
      void queryClient.invalidateQueries({ queryKey: ['lending-managed-adjustments'] });
      toast.success(t('quota.lending.managed.action_paused_all'));
    },
    onError: (error) => {
      const text = managedErrorText(apiErrorCode(error), t);
      if (text) {
        toast.warning(text);
        return;
      }
      toast.error(t('quota.lending.managed.action_failed'), { error });
    },
  });
  const hasManaged = (managedQuery.data?.providers.length ?? 0) > 0;
  if (!hasManaged) return null;
  return (
    <Button
      onClick={() => mutation.mutate()}
      loading={mutation.isPending}
      data-lending-managed-pause-all="true"
    >
      {t('quota.lending.managed.pause_all')}
    </Button>
  );
}
