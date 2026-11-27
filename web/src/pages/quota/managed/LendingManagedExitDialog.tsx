import { Button, Modal } from 'antd';
import { useIsNarrowViewport } from '../../../hooks/useIsNarrowViewport';
import { useT } from '../../../i18n';
import styles from './LendingManaged.module.css';

interface LendingManagedExitDialogProps {
  open: boolean;
  provider: string;
  isExiting: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}

/**
 * The confirmation in front of leaving managed mode.
 *
 * Leaving is not destructive to the numbers already written, and the dialog says exactly that: what
 * stops is the automatic adjustment, not the effect of the last one.
 */
export function LendingManagedExitDialog({ open, provider, isExiting, onCancel, onConfirm }: LendingManagedExitDialogProps) {
  const t = useT();
  const isNarrow = useIsNarrowViewport();
  return (
    <Modal
      open={open}
      title={t('quota.lending.managed.exit_title', { provider })}
      onCancel={onCancel}
      closable={!isExiting}
      mask={{ closable: false }}
      keyboard={!isExiting}
      width={isNarrow ? '100%' : 480}
      footer={(
        <div className={styles.actions} style={{ justifyContent: 'flex-end' }}>
          <Button block={isNarrow} onClick={onCancel} disabled={isExiting}>{t('common.cancel')}</Button>
          <Button
            block={isNarrow}
            danger
            loading={isExiting}
            onClick={onConfirm}
            data-lending-managed-exit-confirm="true"
          >
            {t('quota.lending.managed.exit_confirm')}
          </Button>
        </div>
      )}
      data-lending-managed-exit-dialog="true"
    >
      <p className={styles['join-empty']}>{t('quota.lending.managed.exit_body')}</p>
    </Modal>
  );
}
