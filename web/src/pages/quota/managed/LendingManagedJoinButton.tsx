import React from 'react';
import { Button } from 'antd';
import { useT } from '../../../i18n';
import type { LendingOverview, LendingPool } from '../../../types/quota';
import { isManagedState, joinButtonVisibility, managedStateOf } from './managedCopy';
import { LendingManagedJoinDialog } from './LendingManagedJoinDialog';
import styles from './LendingManaged.module.css';

interface LendingManagedJoinButtonProps {
  pool: LendingPool;
  /** Every pool under the pool's provider: joining covers all of them. */
  providerPools: LendingPool[];
  lending: LendingOverview;
}

/**
 * The pool header's way into managed mode.
 *
 * It is absent, not disabled, when the feature is off or the provider is already managed - the
 * status bar answers the second case. When the backend says the provider cannot be managed it is
 * absent for `no_pool` and disabled with its reason for `no_long_window` (AC-39): the console reads
 * the verdict, it does not re-derive it from card reasons.
 */
export function LendingManagedJoinButton({ pool, providerPools, lending }: LendingManagedJoinButtonProps) {
  const t = useT();
  const [isOpen, setIsOpen] = React.useState(false);
  const isManaged = providerPools.some((entry) => isManagedState(managedStateOf(entry)));
  const { visibility } = joinButtonVisibility(providerPools);
  if (lending.write_enabled !== true || isManaged || visibility === 'hidden') return null;
  const isDisabled = visibility === 'disabled';
  return (
    <span className={styles.actions}>
      {isDisabled && (
        <span className={styles['disabled-note']} data-lending-managed-join-reason="true">
          {t('quota.lending.managed.disabled_no_window')}
        </span>
      )}
      <Button
        disabled={isDisabled}
        onClick={() => setIsOpen(true)}
        data-lending-managed-join="true"
      >
        {t('quota.lending.managed.join')}
      </Button>
      {isOpen && (
        <LendingManagedJoinDialog
          open={isOpen}
          provider={pool.provider}
          pools={providerPools}
          onClose={() => setIsOpen(false)}
        />
      )}
    </span>
  );
}
