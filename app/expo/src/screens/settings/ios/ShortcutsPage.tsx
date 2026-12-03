import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert } from 'react-native';
import { useTranslation } from 'react-i18next';
import {
  Button as SwiftUIButton,
  HStack,
  Image,
  Section,
  Spacer,
  Text as SwiftUIText,
  VStack,
} from '@expo/ui/swift-ui';
import {
  accessibilityElement,
  accessibilityHidden,
  background,
  controlSize,
  font,
  foregroundStyle,
  frame,
  multilineTextAlignment,
  padding,
  shapes,
} from '@expo/ui/swift-ui/modifiers';
import type { SFSymbol } from 'sf-symbols-typescript';

import { IosSheetForm, IosSheetPage } from '@/components/ui';
import { iosProminentButtonModifiers } from '@/components/ui/iosButtonStyles.ios';
import { unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import {
  SettingsIconTile,
  SettingsPickerRow,
  settingsTileColors,
} from './common';
import { guideColors } from './SettingsGuideSheet';

/**
 * Validates an optional build-time iCloud Shortcut import URL
 * (`EXPO_PUBLIC_IOS_CLIPBOARD_SHORTCUT_URL`). Only HTTPS iCloud Shortcuts
 * share links are accepted; otherwise the page falls back to opening the
 * Shortcuts app for manual 2-step setup.
 */
function parseValidShortcutImportUrl(raw: string | undefined): string {
  const trimmed = raw?.trim() ?? '';
  if (!trimmed) return '';
  try {
    const parsed = new URL(trimmed);
    const host = parsed.hostname.toLowerCase();
    if (parsed.protocol !== 'https:') return '';
    if (host !== 'www.icloud.com' && host !== 'icloud.com') return '';
    if (!/^\/shortcuts\/[A-Za-z0-9_-]+\/?$/.test(parsed.pathname)) return '';
    return parsed.toString();
  } catch {
    return '';
  }
}

const ICLOUD_CLIPBOARD_SHORTCUT_URL = parseValidShortcutImportUrl(
  process.env.EXPO_PUBLIC_IOS_CLIPBOARD_SHORTCUT_URL,
);

const FLOW_STEPS: { key: string; icon: SFSymbol }[] = [
  { key: 'getClipboard', icon: 'doc.on.clipboard' },
  { key: 'syncToUnic', icon: 'arrow.triangle.2.circlepath' },
  { key: 'instantDone', icon: 'checkmark.circle' },
];

const TRIGGER_TIPS: { key: string; icon: SFSymbol; color: string }[] = [
  { key: 'actionButton', icon: 'button.programmable', color: settingsTileColors.orange },
  { key: 'backTap', icon: 'hand.tap', color: settingsTileColors.blue },
  { key: 'controlCenter', icon: 'switch.2', color: settingsTileColors.indigo },
];

const ALL_DEVICES_VALUE = '';

/** iOS 快捷指令（一键同步剪贴板）配置与引导页 */
export function ShortcutsPage() {
  const { t } = useTranslation('settingsIos');
  const devices = useEngineStore((s) => s.snapshot?.devices ?? []);
  const [defaultTargetId, setDefaultTargetId] = useState<string>(ALL_DEVICES_VALUE);

  const trustedDevices = useMemo(
    () =>
      devices
        .filter((d) => d.trust === 'trusted')
        .map((d) => ({
          id: d.id,
          name: (d.name?.trim() || d.reported_name?.trim() || d.id),
        })),
    [devices],
  );

  const loadPreferences = useCallback(async () => {
    try {
      const prefs = await unicEngineNative.getShortcutPreferences();
      setDefaultTargetId(prefs.default_target_device_id ?? ALL_DEVICES_VALUE);
    } catch {
      // Keep default selection when unavailable.
    }
  }, []);

  useEffect(() => {
    void loadPreferences();
  }, [loadPreferences]);

  const targetOptions = useMemo(
    () => [
      { value: ALL_DEVICES_VALUE, label: t('shortcuts.target.allDevices') },
      ...trustedDevices.map((d) => ({ value: d.id, label: d.name })),
    ],
    [t, trustedDevices],
  );

  const resolvedSelection = useMemo(() => {
    if (!defaultTargetId) return ALL_DEVICES_VALUE;
    const exists = trustedDevices.some((d) => d.id === defaultTargetId);
    return exists ? defaultTargetId : ALL_DEVICES_VALUE;
  }, [defaultTargetId, trustedDevices]);

  const handleTargetChange = useCallback(
    async (value: string) => {
      setDefaultTargetId(value);
      try {
        const saved = await unicEngineNative.setShortcutDefaultTargetDevice(value || null);
        setDefaultTargetId(saved.default_target_device_id ?? ALL_DEVICES_VALUE);
      } catch (error) {
        Alert.alert(
          t('shortcuts.target.saveFailed'),
          error instanceof Error ? error.message : undefined,
        );
        void loadPreferences();
      }
    },
    [loadPreferences, t],
  );

  const handleOpenShortcuts = useCallback(async () => {
    const opened = await unicEngineNative.openShortcutsApp(
      ICLOUD_CLIPBOARD_SHORTCUT_URL || null,
    );
    if (!opened) {
      Alert.alert(t('shortcuts.openFailedTitle'), t('shortcuts.openFailedBody'));
    }
  }, [t]);

  const hasImportLink = ICLOUD_CLIPBOARD_SHORTCUT_URL.length > 0;

  return (
    <IosSheetPage title={t('shortcuts.title')}>
      <IosSheetForm>
        <Section>
          <VStack
            alignment="leading"
            spacing={16}
            modifiers={[
              frame({ maxWidth: Infinity, alignment: 'leading' }),
              padding({ vertical: 8 }),
            ]}
          >
            <HStack spacing={12}>
              <SettingsIconTile
                systemName="bolt.fill"
                color={settingsTileColors.purple}
              />
              <SwiftUIText modifiers={[font({ size: 20, weight: 'bold' })]}>
                {t('shortcuts.hero.title')}
              </SwiftUIText>
            </HStack>
            <SwiftUIText modifiers={[font({ size: 15 }), foregroundStyle('secondary')]}>
              {t('shortcuts.hero.description')}
            </SwiftUIText>

            <HStack alignment="top" spacing={4} modifiers={[frame({ maxWidth: Infinity })]}>
              {FLOW_STEPS.map((step, index) => (
                <React.Fragment key={step.key}>
                  {index > 0 ? (
                    <Image
                      systemName="chevron.right"
                      size={12}
                      modifiers={[
                        foregroundStyle('tertiary'),
                        padding({ top: 14 }),
                        accessibilityHidden(true),
                      ]}
                    />
                  ) : null}
                  <VStack
                    spacing={6}
                    modifiers={[frame({ maxWidth: Infinity }), accessibilityElement('combine')]}
                  >
                    <Image
                      systemName={step.icon}
                      size={17}
                      color={settingsTileColors.purple}
                      modifiers={[
                        frame({ width: 40, height: 40 }),
                        background(guideColors.canvas, shapes.circle()),
                      ]}
                    />
                    <SwiftUIText
                      modifiers={[
                        font({ size: 13 }),
                        foregroundStyle('secondary'),
                        multilineTextAlignment('center'),
                      ]}
                    >
                      {t(`shortcuts.flow.${step.key}`)}
                    </SwiftUIText>
                  </VStack>
                </React.Fragment>
              ))}
            </HStack>

            <SwiftUIButton
              testID="shortcuts-primary-action"
              onPress={() => void handleOpenShortcuts()}
              modifiers={[
                ...iosProminentButtonModifiers(undefined, { fullWidth: true }),
                controlSize('large'),
              ]}
            >
              <HStack spacing={8} modifiers={[frame({ maxWidth: Infinity })]}>
                <Spacer />
                <Image
                  systemName={hasImportLink ? 'plus.circle.fill' : 'arrow.up.forward.app.fill'}
                  size={16}
                />
                <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                  {hasImportLink
                    ? t('shortcuts.importButton')
                    : t('shortcuts.openShortcutsButton')}
                </SwiftUIText>
                <Spacer />
              </HStack>
            </SwiftUIButton>
          </VStack>
        </Section>

        <Section
          header={<SwiftUIText>{t('shortcuts.target.sectionTitle')}</SwiftUIText>}
          footer={<SwiftUIText>{t('shortcuts.target.footer')}</SwiftUIText>}
        >
          <SettingsPickerRow
            testID="shortcuts-default-target"
            icon="laptopcomputer"
            iconColor={settingsTileColors.blue}
            title={t('shortcuts.target.label')}
            options={targetOptions}
            selection={resolvedSelection}
            onSelectionChange={(value) => void handleTargetChange(value)}
          />
        </Section>

        <Section
          header={<SwiftUIText>{t('shortcuts.steps.sectionTitle')}</SwiftUIText>}
          footer={<SwiftUIText>{t('shortcuts.steps.relayNote')}</SwiftUIText>}
        >
          {(['step1', 'step2', 'step3'] as const).map((stepKey, idx) => (
            <HStack
              key={stepKey}
              alignment="top"
              spacing={12}
              modifiers={[padding({ vertical: 4 })]}
            >
              <SwiftUIText
                modifiers={[
                  font({ size: 13, weight: 'bold' }),
                  foregroundStyle('white'),
                  frame({ width: 22, height: 22 }),
                  background(settingsTileColors.purple, shapes.circle()),
                ]}
              >
                {String(idx + 1)}
              </SwiftUIText>
              <VStack alignment="leading" spacing={2}>
                <SwiftUIText modifiers={[font({ size: 15, weight: 'semibold' })]}>
                  {t(`shortcuts.steps.${stepKey}.title`)}
                </SwiftUIText>
                <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
                  {t(`shortcuts.steps.${stepKey}.detail`)}
                </SwiftUIText>
              </VStack>
            </HStack>
          ))}
        </Section>

        <Section header={<SwiftUIText>{t('shortcuts.triggers.sectionTitle')}</SwiftUIText>}>
          {TRIGGER_TIPS.map((tip) => (
            <HStack
              key={tip.key}
              spacing={12}
              modifiers={[padding({ vertical: 4 })]}
            >
              <SettingsIconTile systemName={tip.icon} color={tip.color} />
              <VStack alignment="leading" spacing={2}>
                <SwiftUIText modifiers={[font({ size: 15, weight: 'medium' })]}>
                  {t(`shortcuts.triggers.${tip.key}.title`)}
                </SwiftUIText>
                <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
                  {t(`shortcuts.triggers.${tip.key}.detail`)}
                </SwiftUIText>
              </VStack>
            </HStack>
          ))}
        </Section>
      </IosSheetForm>
    </IosSheetPage>
  );
}
