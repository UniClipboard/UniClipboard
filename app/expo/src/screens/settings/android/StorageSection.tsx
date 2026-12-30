import { memo, useCallback, useState } from 'react';
import { Alert } from 'react-native';
import {
  AlertDialog,
  Box,
  Column,
  Row,
  Spacer,
  Text as ComposeText,
  TextButton,
  useMaterialColors,
} from '@expo/ui/jetpack-compose';
import {
  background,
  clip,
  fillMaxHeight,
  fillMaxWidth,
  height as heightModifier,
  Shapes,
  testID as testIDModifier,
  size,
  weight,
} from '@expo/ui/jetpack-compose/modifiers';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { useEngineStore } from '@/engine/store';
import { useStorageUsage } from '../useStorageUsage';
import { SettingsSectionItem } from '../SettingsSectionItem';
import {
  CROSS_NETWORK_FILE_LIMIT_OPTIONS,
  STORAGE_LIMIT_OPTIONS,
  formatStorageBytes,
  withCurrentBytes,
} from '../sizeLimits';
import { SettingsHeroCard } from './SettingsHeroCard';
import { SettingsListRow } from './SettingsListRow';
import { SettingsSelectRow } from './SettingsSelectRow';

const ICONS = {
  migrate: require('../../../assets/icons/file_download.xml'),
};

const TOTAL_STYLE = { typography: 'headlineMedium' } as const;
const LEGEND_STYLE = { typography: 'labelMedium' } as const;
const BAR_HEIGHT = 12;
const BAR_GAP = 3;

function StorageOverviewCard({ total, totalTitle, rows }: ReturnType<typeof useStorageUsage>) {
  const colors = useMaterialColors();
  const palette = [colors.primary, colors.tertiary, colors.secondary, colors.primaryContainer, colors.outline];
  const segments = rows.map((row, i) => ({ ...row, color: palette[i] }));
  const totalBytes = rows.reduce((sum, row) => sum + row.bytes, 0);

  return (
    <SettingsHeroCard>
      <Column modifiers={[testIDModifier('storage-total')]}>
        <ComposeText style={TOTAL_STYLE}>{total}</ComposeText>
        <ComposeText color={colors.onSurfaceVariant}>{totalTitle}</ComposeText>
      </Column>
      <Row
        horizontalArrangement={{ spacedBy: BAR_GAP }}
        modifiers={[
          fillMaxWidth(),
          heightModifier(BAR_HEIGHT),
          clip(Shapes.RoundedCorner(BAR_HEIGHT / 2)),
          ...(totalBytes ? [] : [background(colors.surfaceContainerHighest)]),
        ]}
      >
        {segments.filter((row) => row.bytes > 0).map((row) => (
          <Box
            key={row.key}
            modifiers={[weight(row.bytes / totalBytes), fillMaxHeight(), background(row.color)]}
          />
        ))}
      </Row>
      <Column verticalArrangement={{ spacedBy: 6 }}>
        {segments.map((row) => (
          <Row
            key={row.key}
            verticalAlignment="center"
            modifiers={[fillMaxWidth(), testIDModifier(`storage-${row.key}`)]}
          >
            <Box modifiers={[size(8, 8), clip(Shapes.Circle), background(row.color)]} />
            <Spacer modifiers={[size(8, 1)]} />
            <ComposeText modifiers={[weight(1)]} style={LEGEND_STYLE}>{row.title}</ComposeText>
            <ComposeText style={LEGEND_STYLE}>{row.value}</ComposeText>
          </Row>
        ))}
      </Column>
    </SettingsHeroCard>
  );
}

export const StorageSection = memo(function StorageSection() {
  const { t } = useTranslation();
  const state = useEngineStore(
    useShallow((s) => ({
      settings: s.snapshot?.settings.value,
      updateSettings: s.updateSettings,
      beginLaterMigration: s.beginLaterMigration,
    }))
  );
  const storage = useStorageUsage();
  const [showClearDialog, setShowClearDialog] = useState(false);

  const run = useCallback(
    (promise: Promise<unknown>) => {
      void promise.catch((error) =>
        Alert.alert(
          t('settingsStorage:setFailed'),
          error instanceof Error ? error.message : undefined
        )
      );
    },
    [t]
  );

  const settings = state.settings;
  if (!settings) {
    return (
      <SettingsSectionItem variant="grouped">
        <SettingsListRow testID="engine-status" title={t('settings:live.loading')} />
      </SettingsSectionItem>
    );
  }

  const storageLimitOptions = withCurrentBytes(STORAGE_LIMIT_OPTIONS, settings.storage.max_bytes).map(
    (bytes) => ({ value: String(bytes), label: formatStorageBytes(bytes) })
  );
  const crossNetworkLimitOptions = withCurrentBytes(
    CROSS_NETWORK_FILE_LIMIT_OPTIONS,
    settings.sync.cross_network_file_max_bytes,
  ).map(
    (bytes) => ({
      value: String(bytes),
      label: bytes === 0 ? t('settings:live.crossNetworkFilesDisabled') : formatStorageBytes(bytes),
    })
  );

  return (
    <Column modifiers={[fillMaxWidth()]}>
      <StorageOverviewCard {...storage} />

      <Spacer modifiers={[heightModifier(20)]} />

      <SettingsSectionItem
        variant="grouped"
        footer={t('settingsStorage:overview.hint')}
        dialogs={
          showClearDialog ? (
            <AlertDialog onDismissRequest={() => setShowClearDialog(false)}>
              <AlertDialog.Title>
                <ComposeText>{t('settingsStorage:cache.clearDialogTitle')}</ComposeText>
              </AlertDialog.Title>
              <AlertDialog.Text>
                <ComposeText>{t('settingsStorage:cache.clearDialogMessage')}</ComposeText>
              </AlertDialog.Text>
              <AlertDialog.ConfirmButton>
                <TextButton
                  onClick={() => {
                    setShowClearDialog(false);
                    void storage.clean();
                  }}
                >
                  <ComposeText>{t('common:action.confirm')}</ComposeText>
                </TextButton>
              </AlertDialog.ConfirmButton>
              <AlertDialog.DismissButton>
                <TextButton onClick={() => setShowClearDialog(false)}>
                  <ComposeText>{t('common:action.cancel')}</ComposeText>
                </TextButton>
              </AlertDialog.DismissButton>
            </AlertDialog>
          ) : undefined
        }
      >
        <SettingsSelectRow
          key="app-storage-limit"
          testID="app-storage-limit"
          title={t('settings:live.appStorageLimit')}
          selectedValue={String(settings.storage.max_bytes)}
          options={storageLimitOptions}
          onSelect={(value) =>
            run(
              state.updateSettings((old) => ({
                ...old,
                storage: { ...old.storage, max_bytes: Number(value) },
              }))
            )
          }
        />
        <SettingsListRow
          key="clear-previews"
          testID="clear-previews"
          title={t('settingsStorage:cache.clean')}
          trailing={{ action: t('settingsStorage:cleanUp') }}
          disabled={storage.purging}
          onPress={() => setShowClearDialog(true)}
        />
      </SettingsSectionItem>

      <Spacer modifiers={[heightModifier(16)]} />

      <SettingsSectionItem variant="grouped">
        <SettingsSelectRow
          key="cross-network-file-limit"
          testID="cross-network-file-limit"
          title={t('settings:live.crossNetworkFileLimit')}
          selectedValue={String(settings.sync.cross_network_file_max_bytes)}
          options={crossNetworkLimitOptions}
          onSelect={(value) =>
            run(
              state.updateSettings((old) => ({
                ...old,
                sync: { ...old.sync, cross_network_file_max_bytes: Number(value) },
              }))
            )
          }
        />
      </SettingsSectionItem>

      <Spacer modifiers={[heightModifier(16)]} />

      <SettingsSectionItem variant="grouped">
        <SettingsListRow
          key="storage-migrate-v1"
          testID="storage-migrate-v1"
          icon={ICONS.migrate}
          title={t('settingsStorage:migration.title')}
          description={t('settingsStorage:migration.description')}
          trailing="chevron"
          onPress={() => run(state.beginLaterMigration())}
        />
      </SettingsSectionItem>
    </Column>
  );
});
