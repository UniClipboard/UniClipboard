import {
  Button as SwiftUIButton,
  HStack,
  Image,
  Menu,
  ProgressView,
  Section,
  Spacer,
  Text as SwiftUIText,
  VStack,
} from '@expo/ui/swift-ui';
import {
  background,
  controlSize,
  cornerRadius,
  disabled,
  font,
  foregroundStyle,
  frame,
  multilineTextAlignment,
  padding,
} from '@expo/ui/swift-ui/modifiers';
import { PlatformColor } from 'react-native';
import { useTranslation } from 'react-i18next';

import { IosBottomSheet, IosSheetForm, IosSheetPage, SheetCircleButton } from '@/components/ui';
import {
  iosDestructiveButtonModifiers,
  iosProminentButtonModifiers,
  iosSecondaryButtonModifiers,
} from '@/components/ui/iosButtonStyles.ios';
import { settingsTileColors, statusGreen } from '@/screens/settings/ios/common';
import { IosFingerprintSection } from '@/screens/ios/devices/IosFingerprintSection';
import type { PairingApprovalSheetProps } from './PairingApprovalSheet.types';
import { approvalDescription, approvalActions, approvalTitle, deviceApprovalKey, deviceDisplayName } from './pairingUtils';

/**
 * Global native iOS sheet that pops up automatically whenever a device needs
 * fingerprint confirmation, and guides through remote confirmation to connected.
 */
export function PairingApprovalSheet({
  visible,
  phase,
  device,
  peerName,
  busy,
  errorMessage,
  onApprove,
  onReject,
  onDismiss,
}: PairingApprovalSheetProps) {
  const { t } = useTranslation();
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);

  const action = approvalActions(device);
  const canReject = Boolean(device && (device.trust === 'pending' || device.lan_request_id));
  const displayName = device ? deviceDisplayName(device) : peerName;

  const showFingerprint = device && !device.lan_request_sent &&
    (!device.lan_request_id || device.trust !== 'trusted');
  const sheetTitle =
    phase === 'connected'
      ? pair('connectedSheetTitle')
      : phase === 'waiting-remote'
        ? pair('waitingRemoteTitle')
        : pair(approvalTitle(device));

  return (
    <IosBottomSheet
      standalone
      visible={visible}
      onDismiss={onDismiss}
      detents={device?.lan_request_id && showFingerprint ? ['large'] : [{ fraction: 0.68 }, 'large']}
      interactiveDismissDisabled={busy}
    >
      {visible ? (
        <IosSheetPage
          title={sheetTitle}
          rightSlots={[
            <SheetCircleButton
              key="close"
              testID="devices-approve-close"
              systemName="xmark"
              accessibilityLabel={t('common:action.close')}
              disabled={busy}
              onPress={onDismiss}
            />,
          ]}
        >
          {phase === 'verify' && device ? (
            <>
              <IosSheetForm>
                <Section>
                  <HStack
                    spacing={14}
                    alignment="center"
                    modifiers={[frame({ maxWidth: Infinity })]}
                  >
                    <Image
                      systemName="laptopcomputer"
                      size={22}
                      color="white"
                      modifiers={[
                        frame({ width: 44, height: 44 }),
                        background(settingsTileColors.orange),
                        cornerRadius(12),
                      ]}
                    />
                    <VStack alignment="leading" spacing={3}>
                      <SwiftUIText modifiers={[font({ size: 17, weight: 'semibold' })]}>
                        {displayName}
                      </SwiftUIText>
                      <SwiftUIText
                        modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}
                      >
                        {approvalDescription(device, pair)}
                      </SwiftUIText>
                    </VStack>
                    <Spacer />
                  </HStack>
                </Section>

                {showFingerprint ? (
                  <IosFingerprintSection
                    fingerprint={device.fingerprint}
                    deviceID={device.id}
                    snapshotKey={deviceApprovalKey(device)}
                    footerText={pair('approveHint')}
                  />
                ) : null}

                {errorMessage ? (
                  <Section>
                    <SwiftUIText
                      modifiers={[font({ size: 14 }), foregroundStyle(settingsTileColors.red)]}
                    >
                      {errorMessage}
                    </SwiftUIText>
                  </Section>
                ) : null}
              </IosSheetForm>

              <VStack spacing={10} modifiers={[padding({ horizontal: 20, top: 8, bottom: 20 })]}>
                {action ? (
                  <SwiftUIButton
                    testID={action.scope ? 'devices-approve-' + action.scope : 'devices-approve-confirm'}
                    onPress={() => onApprove(action.scope)}
                    modifiers={[
                      ...iosProminentButtonModifiers(undefined, { fullWidth: true }),
                      controlSize('large'),
                      disabled(busy),
                    ]}
                  >
                    <HStack spacing={8} modifiers={[frame({ maxWidth: Infinity })]}>
                      <Spacer />
                      {busy ? <ProgressView /> : null}
                      <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                        {pair(action.label)}
                      </SwiftUIText>
                      <Spacer />
                    </HStack>
                  </SwiftUIButton>
                ) : null}
                {action?.scope === 'both' ? (
                  <Menu
                    key={deviceApprovalKey(device)}
                    testID="devices-approve-options"
                    label={pair('allowOne')}
                    systemImage="chevron.down"
                    modifiers={[
                      ...iosSecondaryButtonModifiers({ fullWidth: true }),
                      controlSize('large'),
                      disabled(busy),
                    ]}
                  >
                    {action.alternatives.map(({ scope, label }) => (
                      <SwiftUIButton
                        key={scope}
                        testID={'devices-approve-' + scope}
                        onPress={() => onApprove(scope)}
                      >
                        <SwiftUIText>{pair(label)}</SwiftUIText>
                      </SwiftUIButton>
                    ))}
                  </Menu>
                ) : null}
                {canReject ? (
                  <SwiftUIButton
                    testID="devices-approve-reject"
                    onPress={onReject}
                    modifiers={[
                      ...iosDestructiveButtonModifiers({ fullWidth: true }),
                      controlSize('large'),
                      disabled(busy),
                    ]}
                  >
                    <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                      <Spacer />
                      <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                        {device.lan_request_sent ? t('common:action.cancel') : pair('reject')}
                      </SwiftUIText>
                      <Spacer />
                    </HStack>
                  </SwiftUIButton>
                ) : (
                  <SwiftUIButton
                    testID="devices-approve-cancel"
                    onPress={onDismiss}
                    modifiers={[
                      ...iosSecondaryButtonModifiers({ fullWidth: true }),
                      controlSize('large'),
                      disabled(busy),
                    ]}
                  >
                    <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                      <Spacer />
                      <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                        {pair('later')}
                      </SwiftUIText>
                      <Spacer />
                    </HStack>
                  </SwiftUIButton>
                )}
              </VStack>
            </>
          ) : phase === 'waiting-remote' ? (
            <>
              <IosSheetForm>
                <Section>
                  <VStack
                    alignment="center"
                    spacing={14}
                    modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 20 })]}
                  >
                    <ProgressView />
                    <SwiftUIText
                      modifiers={[
                        font({ size: 18, weight: 'semibold' }),
                        multilineTextAlignment('center'),
                      ]}
                    >
                      {pair('waitingRemoteHeadline', { name: displayName })}
                    </SwiftUIText>
                    <SwiftUIText
                      modifiers={[
                        font({ size: 14 }),
                        foregroundStyle('secondary'),
                        multilineTextAlignment('center'),
                      ]}
                    >
                      {pair('waitingRemoteBody')}
                    </SwiftUIText>
                  </VStack>
                </Section>
              </IosSheetForm>
              <VStack modifiers={[padding({ horizontal: 20, top: 8, bottom: 20 })]}>
                <SwiftUIButton
                  testID="devices-approve-done"
                  onPress={onDismiss}
                  modifiers={[
                    ...iosSecondaryButtonModifiers({ fullWidth: true }),
                    controlSize('large'),
                  ]}
                >
                  <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                    <Spacer />
                    <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                      {pair('waitInBackground')}
                    </SwiftUIText>
                    <Spacer />
                  </HStack>
                </SwiftUIButton>
              </VStack>
            </>
          ) : (
            <>
              <IosSheetForm>
                <Section>
                  <VStack
                    alignment="center"
                    spacing={14}
                    modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 20 })]}
                  >
                    <Image
                      systemName="checkmark"
                      size={28}
                      color="white"
                      modifiers={[
                        frame({ width: 56, height: 56 }),
                        background(statusGreen),
                        cornerRadius(28),
                      ]}
                    />
                    <SwiftUIText
                      modifiers={[
                        font({ size: 19, weight: 'semibold' }),
                        multilineTextAlignment('center'),
                      ]}
                    >
                      {pair('connectedHeadline', { name: displayName })}
                    </SwiftUIText>
                    <SwiftUIText
                      modifiers={[
                        font({ size: 14 }),
                        foregroundStyle('secondary'),
                        multilineTextAlignment('center'),
                      ]}
                    >
                      {pair('connectedBody')}
                    </SwiftUIText>
                  </VStack>
                </Section>
              </IosSheetForm>
              <VStack modifiers={[padding({ horizontal: 20, top: 8, bottom: 20 })]}>
                <SwiftUIButton
                  testID="devices-approve-done"
                  onPress={onDismiss}
                  modifiers={[
                    ...iosProminentButtonModifiers(undefined, { fullWidth: true }),
                    controlSize('large'),
                  ]}
                >
                  <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                    <Spacer />
                    <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                      {t('common:action.done')}
                    </SwiftUIText>
                    <Spacer />
                  </HStack>
                </SwiftUIButton>
              </VStack>
            </>
          )}
        </IosSheetPage>
      ) : null}
    </IosBottomSheet>
  );
}
