import { Button } from 'antd';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { apiErrorCode } from '../../../api/client';
import { pauseAllLendingManaged } from '../../../api/lendingManaged';
import { useToast } from '../../../components/feedback';
import { useT } from '../../../i18n';
import type { LendingOverview } from '../../../types/quota';
import { isManagedState, managedErrorText, managedStateOf } from './managedCopy';

/**
 * The page header's emergency stop.
 *
 * It exists only while something is managed - a page with nothing under management has nothing to
 * stop - and it stays available while the web master switch is off, because pausing writes nothing.
 */
export function LendingManagedPauseAll({ lending }: { lending?: LendingOverview | null }) {
  const t = useT();
  const toast = useToast();
  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: pauseAllLendingManaged,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['management-quota'] });
      void queryClient.invalidateQueries({ queryKey: ['lending-managed'] });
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
  const hasManaged = Boolean(lending?.pools.some((pool) => isManagedState(managedStateOf(pool))));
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
