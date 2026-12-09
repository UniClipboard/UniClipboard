import { useCallback, useEffect, useState } from 'react';
import { Alert } from 'react-native';
import {
  Button as SwiftUIButton,
  HStack,
  Picker,
  Section,
  Spacer,
  Text as SwiftUIText,
} from '@expo/ui/swift-ui';
import {
  buttonStyle,
  disabled as disabledMod,
  foregroundStyle,
  frame,
  monospacedDigit,
  pickerStyle,
  tag,
} from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { IosSheetForm, IosSheetPage } from '@/components/ui';
import { useEngineStore } from '@/engine/store';
import { useMessageStore } from '@/stores/messageStore';
import {
  CROSS_NETWORK_FILE_LIMIT_OPTIONS,
  STORAGE_LIMIT_OPTIONS,
  formatStorageBytes,
  withCurrentBytes,
} from '../sizeLimits';
import { SettingsNavRow, settingsTileColors } from './common';

export function StoragePage() {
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

  useEffect(() => {
    const engine = useEngineStore.getState();
    void engine.refreshFileCache();
    const timer = setInterval(() => void engine.refreshFileCache(), 3000);
    return () => clearInterval(timer);
  }, []);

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

  const handleClearPreviews = useCallback(async () => {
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
  }, [state, t]);

  const settings = state.settings;
  if (!settings) {
    return (
      <IosSheetPage title={t('settingsStorage:title')}>
        <IosSheetForm>
          <Section>
            <SwiftUIText>{t('settings:live.loading')}</SwiftUIText>
          </Section>
        </IosSheetForm>
      </IosSheetPage>
    );
  }

  const usedBytes = state.fileCache
    ? state.fileCache.stored_bytes + state.fileCache.reserved_bytes
    : null;
  const cacheSizeLabel = purging
    ? t('settingsStorage:cache.clearing')
    : usedBytes !== null
      ? formatStorageBytes(usedBytes)
      : '—';

  const storageLimitOptions = withCurrentBytes(STORAGE_LIMIT_OPTIONS, settings.storage.max_bytes);
  const crossNetworkLimitOptions = withCurrentBytes(
    CROSS_NETWORK_FILE_LIMIT_OPTIONS,
    settings.sync.cross_network_file_max_bytes,
  );

  return (
    <IosSheetPage title={t('settingsStorage:title')}>
      <IosSheetForm>
        <Section header={<SwiftUIText>{t('settingsStorage:cache.sectionHeader')}</SwiftUIText>}>
          <Picker
            testID="app-storage-limit"
            label={<SwiftUIText>{t('settings:live.appStorageLimit')}</SwiftUIText>}
            selection={settings.storage.max_bytes}
            onSelectionChange={(v) =>
              run(
                state.updateSettings((old) => ({
                  ...old,
                  storage: { ...old.storage, max_bytes: Number(v) },
                }))
              )
            }
            modifiers={[pickerStyle('menu')]}
          >
            {storageLimitOptions.map((bytes) => (
              <SwiftUIText key={bytes} modifiers={[tag(bytes)]}>
                {formatStorageBytes(bytes)}
              </SwiftUIText>
            ))}
          </Picker>

          <HStack testID="file-cache-usage" modifiers={[frame({ maxWidth: Infinity })]}>
            <SwiftUIText>{t('settingsStorage:cache.iosUsageLabel')}</SwiftUIText>
            <Spacer />
            <SwiftUIText modifiers={[foregroundStyle('secondary'), monospacedDigit()]}>
              {cacheSizeLabel}
            </SwiftUIText>
            <Spacer modifiers={[frame({ width: 8 })]} />
            <SwiftUIButton
              testID="clear-previews"
              label={t('common:action.clear')}
              onPress={() => void handleClearPreviews()}
              modifiers={[
                buttonStyle('borderless'),
                foregroundStyle('red'),
                disabledMod(purging || (usedBytes ?? 0) === 0),
              ]}
            />
          </HStack>
        </Section>

        <Section>
          <Picker
            testID="cross-network-file-limit"
            label={<SwiftUIText>{t('settings:live.crossNetworkFileLimit')}</SwiftUIText>}
            selection={settings.sync.cross_network_file_max_bytes}
            onSelectionChange={(v) =>
              run(
                state.updateSettings((old) => ({
                  ...old,
                  sync: { ...old.sync, cross_network_file_max_bytes: Number(v) },
                }))
              )
            }
            modifiers={[pickerStyle('menu')]}
          >
            {crossNetworkLimitOptions.map((bytes) => (
              <SwiftUIText key={bytes} modifiers={[tag(bytes)]}>
                {bytes === 0 ? t('settings:live.crossNetworkFilesDisabled') : formatStorageBytes(bytes)}
              </SwiftUIText>
            ))}
          </Picker>
        </Section>

        <Section>
          <SettingsNavRow
            testID="storage-migrate-v1"
            icon="arrow.down.circle.fill"
            iconColor={settingsTileColors.blue}
            title={t('settingsStorage:migration.title')}
            subtitle={t('settingsStorage:migration.description')}
            onPress={() => run(state.beginLaterMigration())}
          />
        </Section>
      </IosSheetForm>
    </IosSheetPage>
  );
}
