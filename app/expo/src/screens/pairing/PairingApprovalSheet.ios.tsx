import { useState } from 'react';
import { PlatformColor } from 'react-native';
import {
  Button as SwiftUIButton,
  HStack,
  Image,
  Menu,
  ProgressView,
  Spacer,
  Text as SwiftUIText,
  VStack,
} from '@expo/ui/swift-ui';
import {
  background,
  buttonStyle,
  controlSize,
  cornerRadius,
  disabled,
  font,
  foregroundStyle,
  frame,
  multilineTextAlignment,
  padding,
  shapes,
} from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';

import { IosBottomSheet, IosSheetPage, SheetCircleButton } from '@/components/ui';
import {
  iosProminentButtonModifiers,
  iosSecondaryButtonModifiers,
} from '@/components/ui/iosButtonStyles.ios';
import type { ApprovalScope } from '@/engine/types';
import { settingsTileColors, statusGreen } from '@/screens/settings/ios/common';
import { IosFingerprintSection } from '@/screens/ios/devices/IosFingerprintSection';
import type { PairingApprovalSheetProps } from './PairingApprovalSheet.types';
import {
  approvalDefaultScope,
  approvalDescription,
  approvalPrimaryAction,
  approvalScopeOptions,
  approvalScopeSummary,
  approvalTitle,
  deviceApprovalKey,
  deviceDisplayName,
} from './pairingUtils';

const cardBg = PlatformColor('secondarySystemGroupedBackground');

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

  const approvalKey = device ? deviceApprovalKey(device) : '';
  const [scopeOverride, setScopeOverride] = useState<{
    key: string;
    scope: ApprovalScope;
  } | null>(null);
  const defaultScope = approvalDefaultScope(device);
  const selectedScope =
    scopeOverride && scopeOverride.key === approvalKey ? scopeOverride.scope : defaultScope;
  const scopeOptions = approvalScopeOptions(device);
  const action = approvalPrimaryAction(device, selectedScope);
  const canReject = Boolean(device && (device.trust === 'pending' || device.lan_request_id));
  const displayName = device ? deviceDisplayName(device) : peerName;

  const showFingerprint = Boolean(
    device && !device.lan_request_sent && (!device.lan_request_id || device.trust !== 'trusted'),
  );
  const sheetTitle =
    phase === 'connected'
      ? pair('connectedSheetTitle')
      : phase === 'waiting-remote'
        ? pair('waitingRemoteTitle')
        : pair(approvalTitle(device));

  const sheetHeight =
    phase !== 'verify'
      ? 320
      : showFingerprint && scopeOptions
        ? errorMessage
          ? 590
          : 540
        : showFingerprint
          ? errorMessage
            ? 510
            : 464
          : errorMessage
            ? 380
            : 326;

  return (
    <IosBottomSheet
      standalone
      visible={visible}
      onDismiss={onDismiss}
      detents={[{ height: sheetHeight }]}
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
            <VStack
              spacing={12}
              modifiers={[
                frame({ maxWidth: Infinity, maxHeight: Infinity, alignment: 'top' }),
                padding({ horizontal: 20, top: 6, bottom: 16 }),
              ]}
            >
              <HStack
                spacing={12}
                alignment="center"
                modifiers={[
                  frame({ maxWidth: Infinity }),
                  padding({ horizontal: 14, vertical: 12 }),
                  background(cardBg, shapes.roundedRectangle({ cornerRadius: 16 })),
                ]}
              >
                <Image
                  systemName="laptopcomputer"
                  size={20}
                  color="white"
                  modifiers={[
                    frame({ width: 40, height: 40 }),
                    background(settingsTileColors.orange),
                    cornerRadius(11),
                  ]}
                />
                <VStack alignment="leading" spacing={2}>
                  <SwiftUIText modifiers={[font({ size: 16, weight: 'semibold' })]}>
                    {displayName}
                  </SwiftUIText>
                  <SwiftUIText modifiers={[font({ size: 12.5 }), foregroundStyle('secondary')]}>
                    {approvalDescription(device, pair)}
                  </SwiftUIText>
                </VStack>
                <Spacer />
              </HStack>

              {showFingerprint ? (
                <IosFingerprintSection
                  fingerprint={device.fingerprint}
                  deviceID={device.id}
                  snapshotKey={approvalKey}
                  fixedStage
                />
              ) : null}

              {scopeOptions && selectedScope ? (
                <HStack
                  spacing={10}
                  alignment="center"
                  modifiers={[
                    frame({ maxWidth: Infinity }),
                    padding({ horizontal: 14, vertical: 11 }),
                    background(cardBg, shapes.roundedRectangle({ cornerRadius: 16 })),
                  ]}
                >
                  <VStack alignment="leading" spacing={2}>
                    <SwiftUIText modifiers={[font({ size: 14, weight: 'semibold' })]}>
                      {pair(approvalScopeSummary(selectedScope).label)}
                    </SwiftUIText>
                    <SwiftUIText modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}>
                      {pair(approvalScopeSummary(selectedScope).hint)}
                    </SwiftUIText>
                  </VStack>
                  <Spacer />
                  <Menu
                    key={approvalKey}
                    testID="devices-approve-options"
                    label={pair('changeMethod')}
                    systemImage="chevron.up.chevron.down"
                    modifiers={[buttonStyle('bordered'), controlSize('small'), disabled(busy)]}
                  >
                    {scopeOptions.map(({ scope, label }) => (
                      <SwiftUIButton
                        key={scope}
                        testID={'devices-approve-option-' + scope}
                        systemImage={selectedScope === scope ? 'checkmark' : undefined}
                        onPress={() => setScopeOverride({ key: approvalKey, scope })}
                      >
                        <SwiftUIText>{pair(label)}</SwiftUIText>
                      </SwiftUIButton>
                    ))}
                  </Menu>
                </HStack>
              ) : null}

              {errorMessage ? (
                <HStack
                  modifiers={[
                    frame({ maxWidth: Infinity }),
                    padding({ horizontal: 14, vertical: 10 }),
                    background(cardBg, shapes.roundedRectangle({ cornerRadius: 14 })),
                  ]}
                >
                  <SwiftUIText
                    modifiers={[font({ size: 13 }), foregroundStyle(settingsTileColors.red)]}
                  >
                    {errorMessage}
                  </SwiftUIText>
                  <Spacer />
                </HStack>
              ) : null}

              <Spacer />

              <VStack spacing={6} modifiers={[frame({ maxWidth: Infinity })]}>
                {action ? (
                  <SwiftUIButton
                    testID={
                      action.scope ? 'devices-approve-' + action.scope : 'devices-approve-confirm'
                    }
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
                {canReject ? (
                  <SwiftUIButton
                    testID="devices-approve-reject"
                    onPress={onReject}
                    modifiers={[
                      buttonStyle('plain'),
                      foregroundStyle(settingsTileColors.red),
                      frame({ maxWidth: Infinity }),
                      padding({ vertical: 6 }),
                      disabled(busy),
                    ]}
                  >
                    <SwiftUIText modifiers={[font({ size: 15, weight: 'medium' })]}>
                      {device.lan_request_sent ? t('common:action.cancel') : pair('reject')}
                    </SwiftUIText>
                  </SwiftUIButton>
                ) : (
                  <SwiftUIButton
                    testID="devices-approve-cancel"
                    onPress={onDismiss}
                    modifiers={[
                      buttonStyle('plain'),
                      foregroundStyle('secondary'),
                      frame({ maxWidth: Infinity }),
                      padding({ vertical: 6 }),
                      disabled(busy),
                    ]}
                  >
                    <SwiftUIText modifiers={[font({ size: 15, weight: 'medium' })]}>
                      {pair('later')}
                    </SwiftUIText>
                  </SwiftUIButton>
                )}
              </VStack>
            </VStack>
          ) : phase === 'waiting-remote' ? (
            <VStack
              spacing={16}
              modifiers={[
                frame({ maxWidth: Infinity, maxHeight: Infinity }),
                padding({ horizontal: 20, top: 8, bottom: 16 }),
              ]}
            >
              <VStack
                alignment="center"
                spacing={12}
                modifiers={[
                  frame({ maxWidth: Infinity }),
                  padding({ horizontal: 18, vertical: 22 }),
                  background(cardBg, shapes.roundedRectangle({ cornerRadius: 18 })),
                ]}
              >
                <ProgressView />
                <SwiftUIText
                  modifiers={[
                    font({ size: 17, weight: 'semibold' }),
                    multilineTextAlignment('center'),
                  ]}
                >
                  {pair('waitingRemoteHeadline', { name: displayName })}
                </SwiftUIText>
                <SwiftUIText
                  modifiers={[
                    font({ size: 13.5 }),
                    foregroundStyle('secondary'),
                    multilineTextAlignment('center'),
                  ]}
                >
                  {pair('waitingRemoteBody')}
                </SwiftUIText>
              </VStack>
              <Spacer />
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
          ) : (
            <VStack
              spacing={16}
              modifiers={[
                frame({ maxWidth: Infinity, maxHeight: Infinity }),
                padding({ horizontal: 20, top: 8, bottom: 16 }),
              ]}
            >
              <VStack
                alignment="center"
                spacing={12}
                modifiers={[
                  frame({ maxWidth: Infinity }),
                  padding({ horizontal: 18, vertical: 22 }),
                  background(cardBg, shapes.roundedRectangle({ cornerRadius: 18 })),
                ]}
              >
                <Image
                  systemName="checkmark"
                  size={26}
                  color="white"
                  modifiers={[
                    frame({ width: 52, height: 52 }),
                    background(statusGreen),
                    cornerRadius(26),
                  ]}
                />
                <SwiftUIText
                  modifiers={[
                    font({ size: 18, weight: 'semibold' }),
                    multilineTextAlignment('center'),
                  ]}
                >
                  {pair('connectedHeadline', { name: displayName })}
                </SwiftUIText>
                <SwiftUIText
                  modifiers={[
                    font({ size: 13.5 }),
                    foregroundStyle('secondary'),
                    multilineTextAlignment('center'),
                  ]}
                >
                  {pair('connectedBody')}
                </SwiftUIText>
              </VStack>
              <Spacer />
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
          )}
        </IosSheetPage>
      ) : null}
    </IosBottomSheet>
  );
}
