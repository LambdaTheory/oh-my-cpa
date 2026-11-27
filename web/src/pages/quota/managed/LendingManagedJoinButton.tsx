import React from 'react';
import { Button } from 'antd';
import { useT } from '../../../i18n';
import type { LendingOverview, LendingPool } from '../../../types/quota';
import { isJoinDisabledByWindow, isManagedState, managedStateOf } from './managedCopy';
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
 * status bar answers the second case. It is disabled with its reason only when no card can ever be
 * compared (every one is held for lacking a long window), because no refresh would change that.
 */
export function LendingManagedJoinButton({ pool, providerPools, lending }: LendingManagedJoinButtonProps) {
  const t = useT();
  const [isOpen, setIsOpen] = React.useState(false);
  const isManaged = providerPools.some((entry) => isManagedState(managedStateOf(entry)));
  if (lending.write_enabled !== true || isManaged) return null;
  const isDisabled = isJoinDisabledByWindow(providerPools);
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
