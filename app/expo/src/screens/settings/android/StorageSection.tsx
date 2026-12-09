import { memo, useCallback, useState } from 'react';
import { Alert } from 'react-native';
import { useFocusEffect } from '@react-navigation/native';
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
  size,
  weight,
} from '@expo/ui/jetpack-compose/modifiers';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { useEngineStore } from '@/engine/store';
import { useMessageStore } from '@/stores/messageStore';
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

function StorageOverviewCard({
  storedBytes,
  reservedBytes,
  maxBytes,
}: {
  storedBytes: number | null;
  reservedBytes: number | null;
  maxBytes: number;
}) {
  const { t } = useTranslation();
  const colors = useMaterialColors();
  const loading = storedBytes === null || reservedBytes === null;
  const used = loading ? 0 : storedBytes + reservedBytes;
  const remaining = Math.max(0, maxBytes - used);

  const segments = loading
    ? []
    : [
        { key: 'stored', bytes: storedBytes, color: colors.primary },
        { key: 'reserved', bytes: reservedBytes, color: colors.tertiary },
        { key: 'free', bytes: remaining, color: colors.surfaceContainerHighest },
      ].filter((s) => s.bytes > 0);
  const totalBar = segments.reduce((sum, s) => sum + s.bytes, 0);

  return (
    <SettingsHeroCard>
      <Column>
        <ComposeText style={TOTAL_STYLE}>
          {loading ? t('common:state.loading') : formatStorageBytes(used)}
        </ComposeText>
        <ComposeText color={colors.onSurfaceVariant}>
          {`${t('settingsStorage:cache.usageLabel')} · ${t('settings:live.appStorageLimit')} ${formatStorageBytes(maxBytes)}`}
        </ComposeText>
      </Column>
      <Row
        horizontalArrangement={{ spacedBy: BAR_GAP }}
        modifiers={[
          fillMaxWidth(),
          heightModifier(BAR_HEIGHT),
          clip(Shapes.RoundedCorner(BAR_HEIGHT / 2)),
          ...(segments.length === 0 || used === 0
            ? [background(colors.surfaceContainerHighest)]
            : []),
        ]}
      >
        {used > 0 && totalBar > 0
          ? segments.map((segment) => (
              <Box
                key={segment.key}
                modifiers={[
                  weight(segment.bytes / totalBar),
                  fillMaxHeight(),
                  background(segment.color),
                ]}
              />
            ))
          : null}
      </Row>
      <Row horizontalArrangement={{ spacedBy: 16 }}>
        <Row verticalAlignment="center">
          <Box modifiers={[size(8, 8), clip(Shapes.Circle), background(colors.primary)]} />
          <Spacer modifiers={[size(6, 1)]} />
          <ComposeText color={colors.onSurfaceVariant} style={LEGEND_STYLE}>
            {t('settingsStorage:kind.cache')}
          </ComposeText>
        </Row>
        <Row verticalAlignment="center">
          <Box
            modifiers={[
              size(8, 8),
              clip(Shapes.Circle),
              background(colors.surfaceContainerHighest),
            ]}
          />
          <Spacer modifiers={[size(6, 1)]} />
          <ComposeText color={colors.onSurfaceVariant} style={LEGEND_STYLE}>
            {t('settings:live.appStorageLimit')}
          </ComposeText>
        </Row>
      </Row>
    </SettingsHeroCard>
  );
}

export const StorageSection = memo(function StorageSection() {
  const { t } = useTranslation();
  const state = useEngineStore(
    useShallow((s) => ({
      settings: s.snapshot?.settings.value,
      fileCache: s.fileCache,
      updateSettings: s.updateSettings,
      clearPreviews: s.clearPreviews,
      beginLaterMigration: s.beginLaterMigration,
    }))
  );
  const [purging, setPurging] = useState(false);
  const [showClearDialog, setShowClearDialog] = useState(false);

  useFocusEffect(
    useCallback(() => {
      const engine = useEngineStore.getState();
      void engine.refreshFileCache();
      const timer = setInterval(() => void engine.refreshFileCache(), 3000);
      return () => clearInterval(timer);
    }, [])
  );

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

  const handleClearConfirm = async () => {
    setPurging(true);
    try {
      await state.clearPreviews();
      useMessageStore.getState().showMessage(t('settingsStorage:cache.cleared'), 'success');
    } catch (error) {
      Alert.alert(
        t('settingsStorage:cache.clearFailed'),
        error instanceof Error ? error.message : undefined
      );
    } finally {
      setPurging(false);
    }
  };

  const settings = state.settings;
  if (!settings) {
    return (
      <SettingsSectionItem variant="grouped">
        <SettingsListRow testID="engine-status" title={t('settings:live.loading')} />
      </SettingsSectionItem>
    );
  }

  const storedBytes = state.fileCache ? state.fileCache.stored_bytes : null;
  const reservedBytes = state.fileCache ? state.fileCache.reserved_bytes : null;
  const usedBytes = storedBytes !== null && reservedBytes !== null ? storedBytes + reservedBytes : null;
  const usageLabel = purging
    ? t('settingsStorage:cache.clearing')
    : usedBytes !== null
      ? formatStorageBytes(usedBytes)
      : '—';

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
      <StorageOverviewCard
        storedBytes={storedBytes}
        reservedBytes={reservedBytes}
        maxBytes={settings.storage.max_bytes}
      />

      <Spacer modifiers={[heightModifier(20)]} />

      <SettingsSectionItem
        variant="grouped"
        title={t('settingsStorage:cache.sectionHeader')}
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
                    void handleClearConfirm();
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
          key="file-cache-usage"
          testID="file-cache-usage"
          title={t('settingsStorage:cache.usageLabel')}
          description={usageLabel}
          trailing={{ action: t('settingsStorage:cleanUp') }}
          disabled={purging || (usedBytes ?? 0) === 0}
          onPress={() => setShowClearDialog(true)}
        />
        <SettingsListRow
          key="clear-previews"
          testID="clear-previews"
          title={t('settings:live.clearPreviews')}
          trailing={{ action: t('settingsStorage:cleanUp') }}
          disabled={purging}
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
