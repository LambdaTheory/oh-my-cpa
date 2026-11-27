import { Tag } from '../../../components/common/Tag';
import { useT } from '../../../i18n';
import type { LendingManagedState } from '../../../types/quota';
import { isHaltedState, isManagedState } from './managedCopy';

/**
 * The one managed-state label beside a credential's own advice.
 *
 * It is the same two words the OAuth entry appends and the four states collapse to two here: an
 * operator reading the drawer wants "is this provider under management, and is it stopped", not the
 * running / idle distinction that only matters on the pool's status bar.
 */
export function LendingManagedTag({ state }: { state?: LendingManagedState }) {
  const t = useT();
  if (!state || !isManagedState(state)) return null;
  const isHalted = isHaltedState(state);
  return (
    <Tag
      tone={isHalted ? 'warn' : 'neutral'}
      data-lending-managed-tag={isHalted ? 'paused' : 'running'}
    >
      {t(isHalted ? 'quota.lending.managed.detail_managed_paused' : 'quota.lending.managed.detail_managed')}
    </Tag>
  );
}
