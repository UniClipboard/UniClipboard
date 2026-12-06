import { useEffect, useState } from 'react';
import {
  Alert,
  Button as SwiftUIButton,
  HStack,
  Image,
  RNHostView,
  Section,
  Spacer,
  Text as SwiftUIText,
  TextField,
  useNativeState,
  VStack,
} from '@expo/ui/swift-ui';
import {
  font,
  foregroundStyle,
  frame,
  multilineTextAlignment,
  onSubmit,
  padding,
  submitLabel,
} from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';

import { IosBottomSheet, IosSheetForm, IosSheetPage, SheetCircleButton } from '@/components/ui';
import type { DeviceBinding, EngineDevice } from '@/engine/types';
import {
  IconToggleRow,
  SettingsNavRow,
  settingsTileColors,
} from '@/screens/settings/ios/common';
import { DeviceAvatar } from '@/screens/pairing/DeviceAvatar';
import { DERPRecoveryPanel, derpRecoveryDevice } from '@/screens/pairing/DERPRecoveryPanel';
import { deviceCategory, formatDeviceInfoLabel } from '@/screens/pairing/pairingUtils';
import { deviceDisplayName, engineDeviceStatus } from './deviceRows';
import { IosFingerprintSection } from './IosFingerprintSection';

export interface DeviceDetailSheetProps {
  device: EngineDevice | null;
  onClose: () => void;
  onRename: (device: EngineDevice, nextName: string) => Promise<void>;
  onToggleSync: (binding: DeviceBinding, enabled: boolean) => Promise<void>;
  onUnpair: (device: EngineDevice) => Promise<void>;
}

/**
 * Native SwiftUI device detail sheet owned by `DevicesScreen.ios` as a sibling of `NavigationStack`.
 */
export function DeviceDetailSheet({
  device,
  onClose,
  onRename,
  onToggleSync,
  onUnpair,
}: DeviceDetailSheetProps) {
  const { t } = useTranslation();
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);
  const [name, setName] = useState('');
  const nameState = useNativeState('');
  const [saving, setSaving] = useState(false);
  const [confirmUnpair, setConfirmUnpair] = useState(false);
  const [recoveryPeer, setRecoveryPeer] = useState<string | null>(null);
  const peerKey = device ? `${device.id}:${device.fingerprint}` : null;
  const recovering = peerKey !== null && recoveryPeer === peerKey;

  useEffect(() => {
    if (device) {
      const initial = device.name || device.reported_name || '';
      setName(initial);
      nameState.set(initial);
      setConfirmUnpair(false);
      setSaving(false);
    }
  }, [device, nameState]);

  const status = device ? engineDeviceStatus(device, pair) : null;
  const infoLabel = device ? formatDeviceInfoLabel(device, pair) : '';
  const trimmedName = name.trim();
  const canSaveName = Boolean(device && trimmedName && trimmedName !== device.name && !saving);

  const handleRename = () => {
    if (!device || !canSaveName) return;
    setSaving(true);
    void onRename(device, trimmedName).finally(() => setSaving(false));
  };

  const closeSheet = () => {
    setRecoveryPeer(null);
    onClose();
  };

  return (
    <IosBottomSheet
      visible={device !== null}
      onDismiss={closeSheet}
      detents={['large']}
      interactiveDismissDisabled={saving}
    >
      {device ? (
        <IosSheetPage
          title={t(recovering ? 'settingsSync:recovery.title' : 'settingsSync:space.deviceDetail.title')}
          rightSlots={[
            <SheetCircleButton
              key="close"
              systemName="xmark"
              accessibilityLabel={t('common:action.close')}
              disabled={saving}
              onPress={closeSheet}
            />,
          ]}
        >
          {recovering ? (
            <IosSheetForm>
              <Section>
                <RNHostView matchContents>
                  <DERPRecoveryPanel device={device} onClose={() => setRecoveryPeer(null)} />
                </RNHostView>
              </Section>
            </IosSheetForm>
          ) : (
            <IosSheetForm>
              <Section>
                <HStack
                  spacing={12}
                  alignment="center"
                  modifiers={[frame({ maxWidth: Infinity })]}
                >
                  <RNHostView matchContents>
                    <DeviceAvatar
                      fingerprint={device.fingerprint}
                      kind={deviceCategory(device)}
                      size={42}
                      testID="device-detail-avatar"
                    />
                  </RNHostView>
                  <VStack alignment="leading" spacing={3}>
                    <SwiftUIText modifiers={[font({ size: 17, weight: 'semibold' })]}>
                      {deviceDisplayName(device)}
                    </SwiftUIText>
                    {infoLabel ? (
                      <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
                        {infoLabel}
                      </SwiftUIText>
                    ) : null}
                    <HStack spacing={6} alignment="center">
                      {status?.dot ? (
                        <Image systemName="circle.fill" size={8} color={status.dot} />
                      ) : null}
                      <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
                        {status?.label ?? ''}
                      </SwiftUIText>
                    </HStack>
                  </VStack>
                  <Spacer />
                </HStack>
              </Section>

              {device.bindings && device.bindings.length > 0 ? (
                <Section header={<SwiftUIText>{t('settings:category.sync')}</SwiftUIText>}>
                  {device.bindings.map((binding) => (
                    <IconToggleRow
                      key={binding.id}
                      icon="arrow.triangle.2.circlepath"
                      iconColor={settingsTileColors.green}
                      label={pair('autoSyncToggle')}
                      isOn={binding.sync_enabled}
                      onIsOnChange={(enabled) => void onToggleSync(binding, enabled)}
                    />
                  ))}
                </Section>
              ) : null}

              <Section header={<SwiftUIText>{pair('rename')}</SwiftUIText>}>
                <TextField
                  key={device.id}
                  testID="devices-rename-input"
                  text={nameState}
                  placeholder={pair('rename')}
                  onTextChange={setName}
                  modifiers={[submitLabel('done'), onSubmit(handleRename)]}
                />
                <SettingsNavRow
                  icon="checkmark.circle.fill"
                  iconColor={settingsTileColors.blue}
                  title={t('common:action.save')}
                  disabled={!canSaveName}
                  showsChevron={false}
                  showsPressFeedback={false}
                  onPress={handleRename}
                />
              </Section>

              <IosFingerprintSection
                fingerprint={device.fingerprint}
                snapshotKey={device.id}
                mode="trusted"
              />

              {derpRecoveryDevice(device) ? (
                <Section>
                  <SettingsNavRow
                    icon="arrow.clockwise"
                    iconColor={settingsTileColors.blue}
                    title={t('settingsSync:recovery.title')}
                    onPress={() => setRecoveryPeer(peerKey)}
                  />
                </Section>
              ) : null}

              <Section footer={<SwiftUIText>{pair('unpairEffect')}</SwiftUIText>}>
                <Alert
                  title={pair('unpair')}
                  isPresented={confirmUnpair}
                  onIsPresentedChange={(presented) => {
                    if (!presented) setConfirmUnpair(false);
                  }}
                >
                  <Alert.Trigger>
                    <SettingsNavRow
                      icon="trash"
                      iconColor={settingsTileColors.red}
                      title={pair('unpair')}
                      destructive
                      showsChevron={false}
                      showsPressFeedback={false}
                      onPress={() => setConfirmUnpair(true)}
                    />
                  </Alert.Trigger>
                  <Alert.Actions>
                    <SwiftUIButton
                      label={pair('unpair')}
                      role="destructive"
                      onPress={() => {
                        setConfirmUnpair(false);
                        void onUnpair(device);
                      }}
                    />
                    <SwiftUIButton
                      label={t('common:action.cancel')}
                      role="cancel"
                      onPress={() => setConfirmUnpair(false)}
                    />
                  </Alert.Actions>
                  <Alert.Message>
                    <SwiftUIText>
                      {pair('unpairConfirmNamed', { device: deviceDisplayName(device) })}
                    </SwiftUIText>
                  </Alert.Message>
                </Alert>
              </Section>
            </IosSheetForm>
          )}
        </IosSheetPage>
      ) : null}
    </IosBottomSheet>
  );
}
