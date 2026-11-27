import clsx from 'clsx';
import { Link } from 'react-router-dom';
import { useT } from '../../i18n';
import type { LendingOverview } from '../../types/quota';
import { lendingEntryState } from './lendingAdvice';
import { overviewManagedMarker } from './managed/managedCopy';
import { QUOTA_LENDING_PATH } from '../../types/quotaLendingMount';
import styles from './LendingAdviceEntryLink.module.css';

interface LendingAdviceEntryLinkProps {
  lending?: LendingOverview | null;
}

/**
 * The OAuth page header's one-line entry to the quota lending page.
 *
 * It is a link inside the existing summary strip, not a button or a block, so the workspace does
 * not grow. The label states the state in words, so the accent dot is never the only signal.
 */
export function LendingAdviceEntryLink({ lending }: LendingAdviceEntryLinkProps) {
  const t = useT();
  const state = lendingEntryState(lending);
  if (!state) return null;
  // Two states, not three: a pool that produced advice but needs no change reads the same as a page
  // with nothing to say. The count is the one thing this link adds; "no change" restated a number
  // the page already showed.
  const kind = state.kind === 'change' ? 'change' : 'plain';
  const managed = overviewManagedMarker(lending);
  const label = kind === 'change'
    ? t(state.changeCount === 1 ? 'quota.lending.entry_change_one' : 'quota.lending.entry_change_other', {
      n: state.changeCount,
    })
    : t('quota.lending.entry_plain');
  return (
    <Link
      to={QUOTA_LENDING_PATH}
      className={clsx(styles.entry, styles[kind])}
      data-lending-entry={kind}
      data-lending-entry-count={state.changeCount}
      data-lending-entry-managed={managed ?? undefined}
    >
      {kind === 'change' && <span className={styles.dot} aria-hidden="true" />}
      {label}
      {managed && (
        <span
          className={clsx(styles.managed, managed === 'paused' && styles['managed-paused'])}
          data-lending-managed-marker={managed}
        >
          {' · '}
          {t(managed === 'paused' ? 'quota.lending.managed.entry_managed_paused' : 'quota.lending.managed.entry_managed')}
        </span>
      )}
    </Link>
  );
}
