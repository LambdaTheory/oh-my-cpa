import React from 'react';
import { Segmented, Space } from 'antd';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiErrorCode } from '../../api/client';
import {
  fetchLendingManagedSettings,
  saveLendingManagedSettings,
  type LendingManagedNotificationLevel,
} from '../../api/lendingManaged';
import { SectionHeading } from '../common/SectionHeading';
import { SettingRow } from '../common/SettingRow';
import { Switch } from '../common/Switch';
import { Tag } from '../common/Tag';
import { LoadFailure, useToast } from '../feedback';
import { useIsNarrowViewport } from '../../hooks/useIsNarrowViewport';
import { useT } from '../../i18n';

const SETTINGS_QUERY_KEY = ['lending-managed-settings'] as const;

/**
 * The master switch and the notification level the managed-lending loop reads.
 *
 * Both are server settings rather than console preferences: the loop lives in the server, so the
 * console cannot hold the answer locally. The switch defaults to off, which is why the group is
 * present before the feature is: an operator turns it on here first, then the two buttons appear on
 * the lending page.
 */
export const LendingManagedSettingsGroup: React.FC = () => {
  const t = useT();
  const toast = useToast();
  const isNarrow = useIsNarrowViewport();
  const queryClient = useQueryClient();
  const settingsQuery = useQuery({
    queryKey: SETTINGS_QUERY_KEY,
    queryFn: fetchLendingManagedSettings,
    staleTime: 30_000,
  });
  const settings = settingsQuery.data;

  const saveMutation = useMutation({
    mutationFn: saveLendingManagedSettings,
    onSuccess: (saved) => {
      queryClient.setQueryData(SETTINGS_QUERY_KEY, saved);
      // The lending page decides whether its two buttons exist from `write_enabled`, which this
      // switch changes. Leaving that read cached would show the old page until it refetches.
      void queryClient.invalidateQueries({ queryKey: ['management-quota'] });
    },
    onError: (error) => {
      const code = apiErrorCode(error);
      if (code === 'lending_env_forced') {
        toast.warning(t('quota.lending.managed.env_forced'));
      } else {
        toast.error(code === 'write_busy' ? t('quota.lending.managed.write_busy') : t('omc.lending_save_failed'), { error });
      }
      void settingsQuery.refetch();
    },
  });

  const save = (next: { enabled: boolean; notification_level: LendingManagedNotificationLevel }) => {
    saveMutation.mutate(next);
  };

  if (settingsQuery.isError && !settings) {
    return (
      <div className="settings-group omc-settings-group">
        <SectionHeading className="settings-group-head" title={t('omc.section_lending')} />
        <LoadFailure
          title={t('omc.lending_read_failed')}
          error={settingsQuery.error}
          onRetry={() => { void settingsQuery.refetch(); }}
        />
      </div>
    );
  }

  const isForcedOff = settings?.enabled_source === 'env_force_off';
  const isForcedOn = settings?.enabled_source === 'env_force_on';
  const isLoading = !settings;
  const isWriting = saveMutation.isPending;
  // The switch's own position is the web-saved value: with a deployment force-on, `enabled` is
  // true while `web_enabled` keeps what the operator last saved here.
  const isWebOn = settings ? (settings.web_enabled ?? settings.enabled) === true : false;
  // A deployment value overrides the web switch in both directions. Its sentence goes on every row
  // it freezes: force-off also refuses the notification level, force-on leaves that row editable.
  const forcedLabel = isForcedOff
    ? t('omc.lending_forced_off')
    : isForcedOn ? t('omc.lending_forced_on') : null;

  return (
    <div className="settings-group omc-settings-group">
      <SectionHeading className="settings-group-head" title={t('omc.section_lending')} />
      <SettingRow
        label={t('omc.lending_enabled')}
        description={t('omc.lending_enabled_desc')}
        control={(
          <Space size={8} align="center">
            <Switch
              checked={isWebOn}
              disabled={isLoading || isForcedOff || isForcedOn}
              loading={isWriting}
              onChange={(checked) => {
                if (!settings) return;
                save({ enabled: checked, notification_level: settings.notification_level });
              }}
              aria-label={t('omc.lending_enabled')}
            />
            {forcedLabel && (
              <Tag
                data-lending-forced-off={isForcedOff ? 'true' : undefined}
                data-lending-forced-on={isForcedOn ? 'true' : undefined}
              >
                {forcedLabel}
              </Tag>
            )}
          </Space>
        )}
      />
      <SettingRow
        label={t('omc.lending_notification')}
        control={(
          <Segmented
            value={settings?.notification_level ?? 'all'}
            disabled={isLoading || isWriting || isForcedOff}
            options={[
              { value: 'all', label: t('omc.lending_notification_all') },
              { value: 'pause_failure', label: t('omc.lending_notification_pause_failure') },
            ]}
            onChange={(next) => {
              if (!settings) return;
              // A deployment force-on makes `enabled` true without the operator ever flipping the
              // web switch; the level must save the web value, or it would silently turn the
              // stored switch on (contract 5.4 keeps the two apart).
              save({ enabled: isWebOn, notification_level: next as LendingManagedNotificationLevel });
            }}
            aria-label={t('omc.lending_notification')}
            vertical={isNarrow}
            block={isNarrow}
          />
        )}
        description={isForcedOff ? t('omc.lending_forced_off') : undefined}
      />
    </div>
  );
};
