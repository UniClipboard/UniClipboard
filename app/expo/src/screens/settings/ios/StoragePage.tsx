import { useCallback } from 'react';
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
import { useStorageUsage } from '../useStorageUsage';
import {
  CROSS_NETWORK_FILE_LIMIT_OPTIONS,
  STORAGE_LIMIT_OPTIONS,
  formatStorageBytes,
  withCurrentBytes,
} from '../sizeLimits';
import { SettingsNavRow, settingsTileColors } from './common';

export function StoragePage({ active }: { active: boolean }) {
  const { t } = useTranslation();
  const state = useEngineStore(
    useShallow((s) => ({
      settings: s.snapshot?.settings.value,
      updateSettings: s.updateSettings,
      beginLaterMigration: s.beginLaterMigration,
    }))
  );
  const storage = useStorageUsage(active);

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
      <IosSheetPage title={t('settingsStorage:title')}>
        <IosSheetForm>
          <Section>
            <SwiftUIText>{t('settings:live.loading')}</SwiftUIText>
          </Section>
        </IosSheetForm>
      </IosSheetPage>
    );
  }

  const storageLimitOptions = withCurrentBytes(STORAGE_LIMIT_OPTIONS, settings.storage.max_bytes);
  const crossNetworkLimitOptions = withCurrentBytes(
    CROSS_NETWORK_FILE_LIMIT_OPTIONS,
    settings.sync.cross_network_file_max_bytes,
  );

  return (
    <IosSheetPage title={t('settingsStorage:title')}>
      <IosSheetForm>
        <Section>
          {[{ key: 'total', title: storage.totalTitle, value: storage.total }, ...storage.rows].map(
            ({ key, title, value }) => (
              <HStack key={key} testID={`storage-${key}`} modifiers={[frame({ maxWidth: Infinity })]}>
                <SwiftUIText>{title}</SwiftUIText>
                <Spacer />
                <SwiftUIText modifiers={[foregroundStyle('secondary'), monospacedDigit()]}>
                  {value}
                </SwiftUIText>
              </HStack>
            )
          )}
        </Section>
        <Section footer={<SwiftUIText>{t('settingsStorage:overview.hint')}</SwiftUIText>}>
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

          <SwiftUIButton
            testID="clear-previews"
            label={t('settingsStorage:cache.clean')}
            onPress={storage.confirmClean}
            modifiers={[buttonStyle('borderless'), disabledMod(storage.purging)]}
          />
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
