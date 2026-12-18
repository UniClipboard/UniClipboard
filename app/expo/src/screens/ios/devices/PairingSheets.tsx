import { useEffect, useState } from 'react';
import { Image as RNImage, PlatformColor, StyleSheet } from 'react-native';
import {
  Button as SwiftUIButton,
  HStack,
  Image,
  Picker,
  ProgressView,
  RNHostView,
  Section,
  Spacer,
  Text as SwiftUIText,
  TextField,
  useNativeState,
  VStack,
} from '@expo/ui/swift-ui';
import {
  autocorrectionDisabled,
  background,
  buttonBorderShape,
  buttonStyle,
  controlSize,
  cornerRadius,
  disabled,
  font,
  foregroundStyle,
  frame,
  lineLimit,
  multilineTextAlignment,
  onSubmit,
  padding,
  pickerStyle,
  shapes,
  submitLabel,
  tag,
  textInputAutocapitalization,
  truncationMode,
} from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';

import { IosBottomSheet, IosSheetForm, IosSheetPage, SheetCircleButton } from '@/components/ui';
import {
  iosDestructiveButtonModifiers,
  iosProminentButtonModifiers,
  iosSecondaryButtonModifiers,
} from '@/components/ui/iosButtonStyles.ios';
import type { EngineCandidate, EngineDevice, PairingCode, SensitiveTicket } from '@/engine/types';
import type { PairingFlowStage, PairingFlowTab } from '@/screens/pairing/usePairingFlow';
import {
  deviceApprovalKey,
  deviceDisplayName,
  formatPairingCodeDisplay,
  hasDuplicateNearbyLabels,
  type NearbyPairingPeer,
  type NearbyPairingStatus,
} from '@/screens/pairing/pairingUtils';
import { SettingsNavRow, settingsTileColors, statusGreen } from '@/screens/settings/ios/common';
import { IosFingerprintSection } from './IosFingerprintSection';

export interface PairingFlowSheetProps {
  visible: boolean;
  tab: PairingFlowTab;
  stage: PairingFlowStage;
  busy: boolean;
  errorMessage: string | null;
  creatingCode: boolean;
  codeError: string | null;
  pairingCode: PairingCode | null;
  countdown: string;
  localTempLabel: string;
  nearbyCountdown: string;
  nearbyPeers: readonly NearbyPairingPeer[];
  nearbyStatus: NearbyPairingStatus;
  cancelledPeerName: string;
  ticket: SensitiveTicket | null;
  exportingTicket: boolean;
  verifyDevice: EngineDevice | null;
  approvedPeerName: string;
  handshakeStageIndex: number;
  onSelectTab: (tab: PairingFlowTab) => void;
  onConnectNearby: (peer: NearbyPairingPeer) => void;
  onRefreshNearby: () => void;
  onGrantNearbyPermission: () => void;
  onBackToNearby: () => void;
  onSubmitInput: (input: string) => void;
  onSwitchToScan: () => void;
  onRegenerateCode: () => void;
  onCancelCode: () => void;
  onCopyCode: () => void;
  onExportTicket: () => void;
  onCopyTicket: () => void;
  onApprove: () => void;
  onReject: () => void;
  onRetryEntry: () => void;
  onClose: () => void;
}

/**
 * Unified native SwiftUI pairing sheet:
 * - Idle: Segmented switcher ("Enter code" | "This device's code" + optional offline QR/ticket)
 * - Connecting: 3-step live handshake progress
 * - Verify: Automatic inline fingerprint verification (Approve / Reject)
 * - Waiting remote / Connected: Clear completion feedback
 */
export function PairingFlowSheet({
  visible,
  tab,
  stage,
  busy,
  errorMessage,
  creatingCode,
  codeError,
  pairingCode,
  countdown,
  localTempLabel,
  nearbyCountdown,
  nearbyPeers,
  nearbyStatus,
  cancelledPeerName,
  ticket,
  exportingTicket,
  verifyDevice,
  approvedPeerName,
  handshakeStageIndex,
  onSelectTab,
  onConnectNearby,
  onRefreshNearby,
  onGrantNearbyPermission,
  onBackToNearby,
  onSubmitInput,
  onSwitchToScan,
  onRegenerateCode,
  onCancelCode,
  onCopyCode,
  onExportTicket,
  onCopyTicket,
  onApprove,
  onReject,
  onRetryEntry,
  onClose,
}: PairingFlowSheetProps) {
  const { t } = useTranslation();
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);
  const [input, setInput] = useState('');
  const inputState = useNativeState('');

  useEffect(() => {
    if (!visible || stage !== 'idle') {
      setInput('');
      inputState.set('');
    }
  }, [visible, stage, inputState]);

  const canSubmit = Boolean(input.trim()) && !busy;
  const handleSubmit = () => {
    if (!canSubmit) return;
    onSubmitInput(input);
  };

  const isOutcomeStage =
    stage === 'connecting' ||
    stage === 'connected' ||
    stage === 'cancelled' ||
    stage === 'expired';
  const isSubTab = stage === 'idle' && (tab === 'enter' || tab === 'show');
  const isDuplicateNearby =
    nearbyStatus === 'duplicate' || hasDuplicateNearbyLabels(nearbyPeers);
  const isDeniedNearby = nearbyStatus === 'denied';
  const cardBg = PlatformColor('secondarySystemGroupedBackground');

  const title = isOutcomeStage
    ? ''
    : stage === 'verify'
      ? pair('approveSheetTitle')
      : stage === 'waiting-remote'
        ? pair('waitingRemoteTitle')
        : stage === 'error'
          ? pair('phase.failed')
          : tab === 'enter'
            ? pair('enterCodeRow')
            : tab === 'show'
              ? pair('showMyCodeRow')
              : pair('addDeviceTitle');

  const canReject = Boolean(verifyDevice?.lan_request_id || verifyDevice?.trust === 'pending');

  const inputSheetVisible = visible && !isOutcomeStage && stage !== 'verify';
  const compactSheetVisible = visible && (isOutcomeStage || stage === 'verify');

  return (
    <>
    <IosBottomSheet
      visible={inputSheetVisible}
      onDismiss={onClose}
      detents={['large']}
      interactiveDismissDisabled={busy}
    >
      {inputSheetVisible ? (
        <IosSheetPage
          title={title}
          leftSlots={
            isSubTab
              ? [
                  <SheetCircleButton
                    key="back"
                    testID="devices-pairing-back"
                    systemName="chevron.left"
                    accessibilityLabel={t('common:action.back')}
                    disabled={busy}
                    onPress={() => onSelectTab('nearby')}
                  />,
                ]
              : undefined
          }
          rightSlots={[
            <SheetCircleButton
              key="close"
              testID="devices-pairing-close"
              systemName="xmark"
              accessibilityLabel={t('common:action.close')}
              disabled={busy}
              onPress={onClose}
            />,
          ]}
        >
          {stage === 'idle' ? (
            <>
              <IosSheetForm>
                {tab === 'nearby' ? (
                  <>
                    <Section
                      header={
                        <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                          <SwiftUIText>{pair('nearbyTitle')}</SwiftUIText>
                          <Spacer />
                          {!isDeniedNearby ? (
                            <SwiftUIText
                              modifiers={[font({ size: 12, design: 'monospaced' }), foregroundStyle('secondary')]}
                            >
                              {nearbyCountdown}
                            </SwiftUIText>
                          ) : null}
                        </HStack>
                      }
                      footer={
                        <SwiftUIText>
                          {isDuplicateNearby ? pair('nearbyDuplicateFooter') : pair('nearbyFooter')}
                        </SwiftUIText>
                      }
                    >
                      {isDeniedNearby ? (
                        <VStack
                          alignment="center"
                          spacing={10}
                          modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 14 })]}
                        >
                          <Image
                            systemName="lock.fill"
                            size={18}
                            color="white"
                            modifiers={[
                              frame({ width: 42, height: 42 }),
                              background(settingsTileColors.orange),
                              cornerRadius(11),
                            ]}
                          />
                          <SwiftUIText modifiers={[font({ size: 15, weight: 'semibold' })]}>
                            {pair('nearbyDeniedTitle')}
                          </SwiftUIText>
                          <SwiftUIText
                            modifiers={[
                              font({ size: 13 }),
                              foregroundStyle('secondary'),
                              multilineTextAlignment('center'),
                            ]}
                          >
                            {pair('nearbyDeniedHint')}
                          </SwiftUIText>
                          <SwiftUIButton
                            testID="devices-nearby-grant"
                            onPress={onGrantNearbyPermission}
                            modifiers={[
                              ...iosProminentButtonModifiers(),
                              buttonBorderShape('capsule'),
                              controlSize('regular'),
                            ]}
                          >
                            <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                              {pair('nearbyDeniedAction')}
                            </SwiftUIText>
                          </SwiftUIButton>
                        </VStack>
                      ) : nearbyPeers.length === 0 ? (
                        <VStack
                          alignment="center"
                          spacing={8}
                          modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 16 })]}
                        >
                          {nearbyStatus !== 'failed' ? <ProgressView /> : null}
                          <SwiftUIText modifiers={[font({ size: 14, weight: 'semibold' })]}>
                            {pair(nearbyStatus === 'failed' ? 'nearbyUnavailable' : 'nearbyScanning')}
                          </SwiftUIText>
                          <SwiftUIText
                            modifiers={[
                              font({ size: 12.5 }),
                              foregroundStyle('secondary'),
                              multilineTextAlignment('center'),
                            ]}
                          >
                            {pair(nearbyStatus === 'failed' ? 'nearbyUnavailableHint' : 'nearbyScanningHint')}
                          </SwiftUIText>
                        </VStack>
                      ) : (
                        nearbyPeers.map((peer) => (
                          <HStack
                            key={peer.handle}
                            spacing={12}
                            alignment="center"
                            modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 2 })]}
                          >
                            <Image
                              systemName="dot.radiowaves.left.and.right"
                              size={15}
                              color={isDuplicateNearby ? 'white' : undefined}
                              modifiers={[
                                frame({ width: 32, height: 32 }),
                                background(
                                  isDuplicateNearby
                                    ? settingsTileColors.orange
                                    : PlatformColor('tertiarySystemFill'),
                                ),
                                cornerRadius(8),
                              ]}
                            />
                            <VStack alignment="leading" spacing={2}>
                              <SwiftUIText modifiers={[font({ size: 15, weight: 'medium' })]}>
                                {`${pair('nearbyTitle')} · ${peer.label}`}
                              </SwiftUIText>
                              <SwiftUIText
                                modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}
                              >
                                {isDuplicateNearby
                                  ? pair('nearbyDuplicateRow')
                                  : pair('nearbySameLan')}
                              </SwiftUIText>
                            </VStack>
                            <Spacer />
                            <SwiftUIButton
                              testID={`devices-nearby-connect-${peer.label}`}
                              onPress={() => onConnectNearby(peer)}
                              modifiers={[
                                ...iosProminentButtonModifiers(),
                                buttonBorderShape('capsule'),
                                controlSize('small'),
                                disabled(isDuplicateNearby),
                              ]}
                            >
                              <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                {pair('connect')}
                              </SwiftUIText>
                            </SwiftUIButton>
                          </HStack>
                        ))
                      )}
                    </Section>

                    {!isDeniedNearby ? (
                      <Section>
                        <HStack
                          spacing={10}
                          alignment="center"
                          modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 2 })]}
                        >
                          <VStack alignment="leading" spacing={2}>
                            <SwiftUIText modifiers={[font({ size: 15, weight: 'medium' })]}>
                              {pair('localLabelTitle')}
                            </SwiftUIText>
                            <SwiftUIText
                              modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}
                            >
                              {pair('localLabelHint')}
                            </SwiftUIText>
                          </VStack>
                          <Spacer />
                          <SwiftUIText
                            testID="devices-local-temp-label"
                            modifiers={[font({ size: 20, weight: 'bold', design: 'monospaced' })]}
                          >
                            {localTempLabel}
                          </SwiftUIText>
                          <SheetCircleButton
                            testID="devices-nearby-refresh"
                            systemName="arrow.clockwise"
                            accessibilityLabel={pair('refreshTempLabel')}
                            onPress={onRefreshNearby}
                          />
                        </HStack>
                      </Section>
                    ) : null}

                    <Section header={<SwiftUIText>{pair('otherMethodsTitle')}</SwiftUIText>}>
                      <SettingsNavRow
                        testID="devices-other-scan"
                        icon="qrcode.viewfinder"
                        iconColor={settingsTileColors.blue}
                        title={pair('scanQrRow')}
                        onPress={onSwitchToScan}
                      />
                      <SettingsNavRow
                        testID="devices-other-enter"
                        icon="number"
                        iconColor={settingsTileColors.indigo}
                        title={pair('enterCodeRow')}
                        onPress={() => onSelectTab('enter')}
                      />
                      <SettingsNavRow
                        testID="devices-other-show"
                        icon="qrcode"
                        iconColor={settingsTileColors.purple}
                        title={pair('showMyCodeRow')}
                        onPress={() => onSelectTab('show')}
                      />
                    </Section>
                  </>
                ) : tab === 'enter' ? (
                  <>
                    <Section footer={<SwiftUIText>{pair('enterCodeHelp')}</SwiftUIText>}>
                      <TextField
                        testID="devices-join-input"
                        text={inputState}
                        placeholder={pair('inputHint')}
                        autoFocus
                        onTextChange={setInput}
                        modifiers={[
                          autocorrectionDisabled(true),
                          textInputAutocapitalization('never'),
                          submitLabel('join'),
                          onSubmit(handleSubmit),
                        ]}
                      />
                    </Section>
                    {errorMessage ? (
                      <Section>
                        <SwiftUIText
                          modifiers={[font({ size: 14 }), foregroundStyle(settingsTileColors.red)]}
                        >
                          {errorMessage}
                        </SwiftUIText>
                      </Section>
                    ) : null}
                  </>
                ) : (
                  <>
                    <Section footer={<SwiftUIText>{pair('myCodeAutoPopupHint')}</SwiftUIText>}>
                      <VStack
                        alignment="center"
                        spacing={12}
                        modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 14 })]}
                      >
                        {creatingCode && !pairingCode ? (
                          <ProgressView />
                        ) : pairingCode ? (
                          <>
                            <SwiftUIText
                              testID="devices-my-code-value"
                              modifiers={[
                                font({ size: 34, weight: 'bold', design: 'monospaced' }),
                                multilineTextAlignment('center'),
                              ]}
                            >
                              {formatPairingCodeDisplay(pairingCode.code)}
                            </SwiftUIText>
                            {countdown ? (
                              <SwiftUIText
                                modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}
                              >
                                {pair('codeExpiresIn', { time: countdown })}
                              </SwiftUIText>
                            ) : null}
                          </>
                        ) : (
                          <SwiftUIText
                            modifiers={[
                              font({ size: 14 }),
                              foregroundStyle('secondary'),
                              multilineTextAlignment('center'),
                            ]}
                          >
                            {codeError || pair('codeInstructions')}
                          </SwiftUIText>
                        )}
                      </VStack>
                      {pairingCode ? (
                        <>
                          <SettingsNavRow
                            testID="devices-copy-code"
                            icon="doc.on.doc"
                            iconColor={settingsTileColors.blue}
                            title={pair('copyCode')}
                            showsChevron={false}
                            onPress={onCopyCode}
                          />
                          <SettingsNavRow
                            testID="devices-create-code"
                            icon="arrow.clockwise"
                            iconColor={settingsTileColors.indigo}
                            title={pair('regenerateCode')}
                            showsChevron={false}
                            onPress={onRegenerateCode}
                          />
                          <SettingsNavRow
                            testID="devices-cancel-code"
                            icon="xmark.circle"
                            iconColor={settingsTileColors.red}
                            title={pair('cancelCode')}
                            destructive
                            showsChevron={false}
                            onPress={onCancelCode}
                          />
                        </>
                      ) : (
                        <SettingsNavRow
                          testID="devices-create-code"
                          icon="number.circle.fill"
                          iconColor={settingsTileColors.blue}
                          title={pair('generateCode')}
                          showsChevron={false}
                          onPress={onRegenerateCode}
                        />
                      )}
                    </Section>

                    <Section
                      header={<SwiftUIText>{pair('offlineSectionTitle')}</SwiftUIText>}
                      footer={<SwiftUIText>{pair('offlineSectionHelp')}</SwiftUIText>}
                    >
                      {ticket ? (
                        <>
                          <VStack
                            alignment="center"
                            spacing={12}
                            modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 10 })]}
                          >
                            {ticket.qr_png ? (
                              <VStack
                                modifiers={[
                                  padding({ all: 12 }),
                                  background(
                                    '#FFFFFF',
                                    shapes.roundedRectangle({ cornerRadius: 16 }),
                                  ),
                                ]}
                              >
                                <RNHostView matchContents>
                                  <RNImage
                                    testID="devices-pairing-qr"
                                    accessibilityLabel={pair('ticketTitle')}
                                    source={{ uri: `data:image/png;base64,${ticket.qr_png}` }}
                                    style={styles.qrImage}
                                  />
                                </RNHostView>
                              </VStack>
                            ) : null}
                          </VStack>
                          <SettingsNavRow
                            testID="devices-copy-ticket"
                            icon="doc.on.doc"
                            iconColor={settingsTileColors.purple}
                            title={pair('copyTicket')}
                            showsChevron={false}
                            onPress={onCopyTicket}
                          />
                        </>
                      ) : (
                        <SettingsNavRow
                          testID="devices-export-ticket"
                          icon="qrcode"
                          iconColor={settingsTileColors.purple}
                          title={exportingTicket ? pair('preparingQR') : pair('showOfflineQR')}
                          disabled={exportingTicket}
                          showsChevron={false}
                          onPress={onExportTicket}
                        />
                      )}
                    </Section>
                  </>
                )}
              </IosSheetForm>

              {tab === 'enter' ? (
                <VStack spacing={10} modifiers={[padding({ horizontal: 20, top: 8, bottom: 20 })]}>
                  <SwiftUIButton
                    testID="devices-join-submit"
                    onPress={handleSubmit}
                    modifiers={[
                      ...iosProminentButtonModifiers(undefined, { fullWidth: true }),
                      controlSize('large'),
                      disabled(!canSubmit),
                    ]}
                  >
                    <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                      <Spacer />
                      <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                        {pair('connect')}
                      </SwiftUIText>
                      <Spacer />
                    </HStack>
                  </SwiftUIButton>
                  <SwiftUIButton
                    testID="devices-switch-scan"
                    onPress={onSwitchToScan}
                    modifiers={[
                      ...iosSecondaryButtonModifiers({ fullWidth: true }),
                      controlSize('large'),
                    ]}
                  >
                    <HStack spacing={6} modifiers={[frame({ maxWidth: Infinity })]}>
                      <Spacer />
                      <Image systemName="qrcode.viewfinder" size={16} />
                      <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                        {pair('scanShort')}
                      </SwiftUIText>
                      <Spacer />
                    </HStack>
                  </SwiftUIButton>
                </VStack>
              ) : null}
            </>
          ) : stage === 'waiting-remote' ? (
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
                      {pair('waitingRemoteHeadline', { name: approvedPeerName })}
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
                  onPress={onClose}
                  modifiers={[
                    ...iosSecondaryButtonModifiers({ fullWidth: true }),
                    controlSize('large'),
                  ]}
                >
                  <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                    <Spacer />
                    <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                      {tab === 'nearby' ? t('common:action.close') : pair('waitInBackground')}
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
                      systemName="exclamationmark.triangle.fill"
                      size={28}
                      color="white"
                      modifiers={[
                        frame({ width: 56, height: 56 }),
                        background(settingsTileColors.red),
                        cornerRadius(28),
                      ]}
                    />
                    <SwiftUIText
                      modifiers={[
                        font({ size: 18, weight: 'semibold' }),
                        multilineTextAlignment('center'),
                      ]}
                    >
                      {pair('phase.failed')}
                    </SwiftUIText>
                    <SwiftUIText
                      modifiers={[
                        font({ size: 14 }),
                        foregroundStyle('secondary'),
                        multilineTextAlignment('center'),
                      ]}
                    >
                      {errorMessage || pair('actionFailed')}
                    </SwiftUIText>
                  </VStack>
                </Section>
              </IosSheetForm>
              <VStack spacing={10} modifiers={[padding({ horizontal: 20, top: 8, bottom: 20 })]}>
                <SwiftUIButton
                  onPress={onRetryEntry}
                  modifiers={[
                    ...iosProminentButtonModifiers(undefined, { fullWidth: true }),
                    controlSize('large'),
                  ]}
                >
                  <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                    <Spacer />
                    <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                      {pair('tryAgain')}
                    </SwiftUIText>
                    <Spacer />
                  </HStack>
                </SwiftUIButton>
                <SwiftUIButton
                  onPress={onClose}
                  modifiers={[
                    ...iosSecondaryButtonModifiers({ fullWidth: true }),
                    controlSize('large'),
                  ]}
                >
                  <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                    <Spacer />
                    <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                      {t('common:action.close')}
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

    <IosBottomSheet
      visible={compactSheetVisible}
      onDismiss={onClose}
      detents={[{ height: stage === 'verify' ? 530 : stage === 'connecting' ? 250 : 346 }]}
      interactiveDismissDisabled={busy}
    >
      {compactSheetVisible ? (
        <IosSheetPage
          title={stage === 'verify' ? pair('approveSheetTitle') : ''}
          rightSlots={[
            <SheetCircleButton
              key="close"
              testID="devices-pairing-outcome-close"
              systemName="xmark"
              accessibilityLabel={t('common:action.close')}
              disabled={busy}
              onPress={onClose}
            />,
          ]}
        >
          {stage === 'connecting' ? (
            <VStack
              alignment="center"
              spacing={12}
              modifiers={[
                frame({ maxWidth: Infinity, maxHeight: Infinity }),
                padding({ horizontal: 24, top: 10, bottom: 20 }),
              ]}
            >
              <VStack
                alignment="center"
                modifiers={[
                  frame({ width: 56, height: 56 }),
                  background(PlatformColor('tertiarySystemFill'), shapes.roundedRectangle({ cornerRadius: 28 })),
                ]}
              >
                <ProgressView />
              </VStack>
              <SwiftUIText
                testID="devices-pairing-status"
                modifiers={[font({ size: 19, weight: 'bold' }), multilineTextAlignment('center')]}
              >
                {pair('connectingSimple')}
              </SwiftUIText>
              <SwiftUIText
                modifiers={[
                  font({ size: 13.5 }),
                  foregroundStyle('secondary'),
                  multilineTextAlignment('center'),
                ]}
              >
                {pair('connectingSimpleBody')}
              </SwiftUIText>
            </VStack>
          ) : stage === 'verify' && verifyDevice ? (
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
                    {deviceDisplayName(verifyDevice)}
                  </SwiftUIText>
                  <SwiftUIText modifiers={[font({ size: 12.5 }), foregroundStyle('secondary')]}>
                    {pair('incomingSubtitle')}
                  </SwiftUIText>
                </VStack>
                <Spacer />
              </HStack>

              <IosFingerprintSection
                fingerprint={verifyDevice.fingerprint}
                deviceID={verifyDevice.id}
                snapshotKey={deviceApprovalKey(verifyDevice)}
                fixedStage
              />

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
                    {pair(verifyDevice.lan_request_id ? 'scopeLanOnly' : 'scopeCrossOnly')}
                  </SwiftUIText>
                  <SwiftUIText modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}>
                    {pair(verifyDevice.lan_request_id ? 'scopeLanOnlyHint' : 'scopeCrossOnlyHint')}
                  </SwiftUIText>
                </VStack>
                <Spacer />
              </HStack>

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
                <SwiftUIButton
                  testID="devices-approve-confirm"
                  onPress={onApprove}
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
                      {pair(verifyDevice.lan_request_id ? 'allowLan' : 'approve')}
                    </SwiftUIText>
                    <Spacer />
                  </HStack>
                </SwiftUIButton>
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
                      {pair('reject')}
                    </SwiftUIText>
                  </SwiftUIButton>
                ) : null}
              </VStack>
            </VStack>
          ) : stage === 'connected' ? (
            <VStack
              alignment="center"
              spacing={10}
              modifiers={[
                frame({ maxWidth: Infinity, maxHeight: Infinity }),
                padding({ horizontal: 22, top: 4, bottom: 16 }),
              ]}
            >
              <Image
                systemName="checkmark"
                size={26}
                color="white"
                modifiers={[
                  frame({ width: 56, height: 56 }),
                  background(statusGreen),
                  cornerRadius(28),
                ]}
              />
              <SwiftUIText
                modifiers={[font({ size: 19, weight: 'bold' }), multilineTextAlignment('center')]}
              >
                {pair('connectedSheetTitle')}
              </SwiftUIText>
              <SwiftUIText
                modifiers={[
                  font({ size: 13.5 }),
                  foregroundStyle('secondary'),
                  multilineTextAlignment('center'),
                ]}
              >
                {pair('connectedLanBody', { name: approvedPeerName })}
              </SwiftUIText>
              <Spacer />
              <VStack spacing={4} modifiers={[frame({ maxWidth: Infinity })]}>
                <SwiftUIButton
                  testID="devices-approve-done"
                  onPress={onClose}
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
                <SwiftUIButton
                  onPress={onBackToNearby}
                  modifiers={[
                    buttonStyle('plain'),
                    foregroundStyle('secondary'),
                    frame({ maxWidth: Infinity }),
                    padding({ vertical: 6 }),
                  ]}
                >
                  <SwiftUIText modifiers={[font({ size: 14.5, weight: 'medium' })]}>
                    {pair('addAnotherDevice')}
                  </SwiftUIText>
                </SwiftUIButton>
              </VStack>
            </VStack>
          ) : (
            <VStack
              alignment="center"
              spacing={10}
              modifiers={[
                frame({ maxWidth: Infinity, maxHeight: Infinity }),
                padding({ horizontal: 22, top: 4, bottom: 16 }),
              ]}
            >
              <Image
                systemName={stage === 'expired' ? 'clock' : 'xmark'}
                size={24}
                color={stage === 'expired' ? settingsTileColors.orange : settingsTileColors.red}
                modifiers={[
                  frame({ width: 56, height: 56 }),
                  background(
                    stage === 'expired' ? 'rgba(255, 149, 0, 0.15)' : 'rgba(255, 59, 48, 0.13)',
                  ),
                  cornerRadius(28),
                ]}
              />
              <SwiftUIText
                testID="devices-outcome-title"
                modifiers={[font({ size: 19, weight: 'bold' }), multilineTextAlignment('center')]}
              >
                {pair(stage === 'expired' ? 'expiredTitle' : 'cancelledTitle')}
              </SwiftUIText>
              <SwiftUIText
                modifiers={[
                  font({ size: 13.5 }),
                  foregroundStyle('secondary'),
                  multilineTextAlignment('center'),
                ]}
              >
                {stage === 'expired'
                  ? pair('expiredBody')
                  : pair('cancelledBody', { name: cancelledPeerName || pair('thisDevice') })}
              </SwiftUIText>
              <Spacer />
              <VStack spacing={4} modifiers={[frame({ maxWidth: Infinity })]}>
                <SwiftUIButton
                  testID="devices-outcome-primary"
                  onPress={onBackToNearby}
                  modifiers={[
                    ...iosProminentButtonModifiers(undefined, { fullWidth: true }),
                    controlSize('large'),
                  ]}
                >
                  <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                    <Spacer />
                    <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                      {pair(stage === 'expired' ? 'refreshTempLabel' : 'backToNearby')}
                    </SwiftUIText>
                    <Spacer />
                  </HStack>
                </SwiftUIButton>
                <SwiftUIButton
                  testID="devices-outcome-close"
                  onPress={onClose}
                  modifiers={[
                    buttonStyle('plain'),
                    foregroundStyle('secondary'),
                    frame({ maxWidth: Infinity }),
                    padding({ vertical: 6 }),
                  ]}
                >
                  <SwiftUIText modifiers={[font({ size: 14.5, weight: 'medium' })]}>
                    {t('common:action.close')}
                  </SwiftUIText>
                </SwiftUIButton>
              </VStack>
            </VStack>
          )}
        </IosSheetPage>
      ) : null}
    </IosBottomSheet>
    </>
  );
}

export function CandidateDetailSheet({
  candidate,
  starting,
  onConnect,
  onIgnore,
  onClose,
}: {
  candidate: EngineCandidate | null;
  starting: boolean;
  onConnect: (candidate: EngineCandidate) => void;
  onIgnore: (candidate: EngineCandidate) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);
  const displayName = candidate ? candidate.name || candidate.device_id.slice(0, 8) : '';
  const introducer = candidate?.introducers?.[0]?.name;

  return (
    <IosBottomSheet visible={candidate !== null} onDismiss={onClose} detents={['medium']}>
      {candidate ? (
        <IosSheetPage
          title={displayName}
          rightSlots={[
            <SheetCircleButton
              key="close"
              systemName="xmark"
              accessibilityLabel={t('common:action.close')}
              onPress={onClose}
            />,
          ]}
        >
          <IosSheetForm>
            <Section>
              <HStack spacing={12} alignment="center" modifiers={[frame({ maxWidth: Infinity })]}>
                <Image
                  systemName="laptopcomputer.and.iphone"
                  size={30}
                  color={settingsTileColors.blue}
                  modifiers={[frame({ width: 42, height: 42 })]}
                />
                <VStack alignment="leading" spacing={4}>
                  <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                    {displayName}
                  </SwiftUIText>
                  <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
                    {introducer ? pair('recommendedBy', { name: introducer }) : pair('recommendedHint')}
                  </SwiftUIText>
                </VStack>
              </HStack>
            </Section>
          </IosSheetForm>
          <VStack spacing={10} modifiers={[padding({ horizontal: 20, top: 8, bottom: 20 })]}>
            <SwiftUIButton
              onPress={() => onConnect(candidate)}
              modifiers={[
                ...iosProminentButtonModifiers(undefined, { fullWidth: true }),
                controlSize('large'),
                disabled(starting || candidate.requested),
              ]}
            >
              <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                <Spacer />
                <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                  {pair('connect')}
                </SwiftUIText>
                <Spacer />
              </HStack>
            </SwiftUIButton>
            <SwiftUIButton
              onPress={() => onIgnore(candidate)}
              modifiers={[
                ...iosSecondaryButtonModifiers({ fullWidth: true }),
                controlSize('large'),
              ]}
            >
              <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                <Spacer />
                <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                  {pair('ignore')}
                </SwiftUIText>
                <Spacer />
              </HStack>
            </SwiftUIButton>
          </VStack>
        </IosSheetPage>
      ) : null}
    </IosBottomSheet>
  );
}

const styles = StyleSheet.create({
  qrImage: {
    width: 220,
    height: 220,
  },
});
