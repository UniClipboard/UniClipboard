import { PairingApprovalSheet } from '@/screens/pairing/PairingApprovalSheet';
import * as Haptics from 'expo-haptics';
import { useEffect, useRef, useState } from 'react';
import { DynamicColorIOS, Image as RNImage, PlatformColor, StyleSheet } from 'react-native';
import {
  Button as SwiftUIButton,
  HStack,
  Image,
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
  accessibilityLabel as accessibilityLabelModifier,
  Animation,
  animation,
  autocorrectionDisabled,
  background,
  buttonBorderShape,
  buttonStyle,
  controlSize,
  cornerRadius,
  disabled,
  fixedSize,
  font,
  foregroundStyle,
  frame,
  lineLimit,
  listRowBackground,
  multilineTextAlignment,
  onSubmit,
  padding,
  rotationEffect,
  shapes,
  submitLabel,
  textInputAutocapitalization,
} from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';

import { IosBottomSheet, IosSheetForm, IosSheetPage, SheetCircleButton } from '@/components/ui';
import {
  iosProminentButtonModifiers,
  iosSecondaryButtonModifiers,
} from '@/components/ui/iosButtonStyles.ios';
import type { EngineCandidate, EngineDevice, PairingCode, SensitiveTicket } from '@/engine/types';
import { NEARBY_PLATFORM_COPY } from '@/screens/pairing/nearbyPermission';
import type { PairingFlowStage, PairingFlowTab } from '@/screens/pairing/usePairingFlow';
import {
  formatPairingCodeDisplay,
  hasDuplicateNearbyLabels,
  type NearbyPairingPeer,
  type NearbyPairingStatus,
} from '@/screens/pairing/pairingUtils';
import { SettingsNavRow, settingsTileColors, statusGreen } from '@/screens/settings/ios/common';

const warningSoftBg = DynamicColorIOS({ light: '#FFF4E5', dark: '#3B2A0F' });
const warningSoftText = DynamicColorIOS({ light: '#8C5400', dark: '#FFD58A' });
const warningPillBg = DynamicColorIOS({
  light: 'rgba(255, 149, 0, 0.18)',
  dark: 'rgba(255, 159, 10, 0.24)',
});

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
  nearbyPeers: readonly NearbyPairingPeer[];
  nearbyStatus: NearbyPairingStatus;
  nearbyProbing?: boolean;
  nearbyRefreshing?: boolean;
  selectedPeerLabel?: string;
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
  onClearTicket?: () => void;
  onCopyTicket: () => void;
  onApprove: (scope?: import('@/engine/types').ApprovalScope) => void;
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
  nearbyPeers,
  nearbyStatus,
  nearbyProbing = false,
  nearbyRefreshing = false,
  selectedPeerLabel,
  cancelledPeerName,
  ticket,
  exportingTicket,
  verifyDevice,
  approvedPeerName,
  handshakeStageIndex: _handshakeStageIndex,
  onSelectTab,
  onConnectNearby,
  onRefreshNearby,
  onGrantNearbyPermission,
  onBackToNearby,
  onSubmitInput,
  onSwitchToScan,
  onRegenerateCode,
  onCancelCode: _onCancelCode,
  onCopyCode,
  onExportTicket,
  onClearTicket,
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
  const [ticketMode, setTicketMode] = useState(false);
  const [refreshTurns, setRefreshTurns] = useState(0);
  const inputState = useNativeState('');
  const scanAfterDismiss = useRef(false);

  // Spin the refresh arrow a full 360° per cycle while refreshing (min 1 turn).
  useEffect(() => {
    if (!visible) {
      setRefreshTurns(0);
      return;
    }
    if (!nearbyRefreshing) return;
    setRefreshTurns((n) => n + 1);
    const timer = setInterval(() => {
      setRefreshTurns((n) => n + 1);
    }, 680);
    return () => clearInterval(timer);
  }, [visible, nearbyRefreshing]);

  const handleRefreshNearby = () => {
    if (nearbyRefreshing) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    onRefreshNearby();
  };

  // UIKit dismisses the scanner too if the closing sheet presents it.
  const requestScan = () => {
    scanAfterDismiss.current = true;
    onClose();
  };

  useEffect(() => {
    if (!visible || stage !== 'idle') {
      setInput('');
      setTicketMode(false);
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
  const isExpiredNearby = nearbyStatus === 'expired' || nearbyStatus === 'closed';
  // Engine denial also covers missing links and discovery startup failures.
  const nearbyUnavailable = nearbyStatus === 'denied' || nearbyStatus === 'failed';
  const isProbingNearby = !isExpiredNearby && !nearbyUnavailable && nearbyProbing;
  const isDuplicateNearby =
    !isExpiredNearby &&
    !nearbyUnavailable &&
    !isProbingNearby &&
    (nearbyStatus === 'duplicate' || hasDuplicateNearbyLabels(nearbyPeers));
  const isSearchingNearby =
    !isExpiredNearby && !nearbyUnavailable && !isProbingNearby && !isDuplicateNearby;
  const nearbyFooterText = isProbingNearby
    ? ''
    : nearbyUnavailable
      ? pair('nearbyUnavailableFooter')
      : isExpiredNearby || isDuplicateNearby
        ? ''
        : nearbyPeers.length > 0 && localTempLabel
            ? pair('nearbyReadyFooter', { label: localTempLabel })
            : localTempLabel
              ? pair('nearbyScanningFooter', { label: localTempLabel })
              : pair('nearbyFooter');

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

  if (stage === 'verify') {
    return (
      <PairingApprovalSheet
        visible={visible}
        phase="verify"
        device={verifyDevice}
        peerName={approvedPeerName}
        busy={busy}
        errorMessage={errorMessage}
        onApprove={onApprove}
        onReject={onReject}
        onDismiss={onClose}
      />
    );
  }

  const inputSheetVisible = visible && !isOutcomeStage;
  const compactSheetVisible = visible && isOutcomeStage;

  return (
    <>
    <IosBottomSheet
      visible={inputSheetVisible}
      onDismiss={onClose}
      onDidDismiss={() => {
        if (!scanAfterDismiss.current) return;
        scanAfterDismiss.current = false;
        if (!visible) onSwitchToScan();
      }}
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
                        <SwiftUIText
                          modifiers={[
                            font({ size: 13, weight: 'semibold' }),
                            foregroundStyle('secondary'),
                          ]}
                        >
                          {pair('chooseMethodHeading')}
                        </SwiftUIText>
                      }
                    >
                      <SettingsNavRow
                        testID="devices-other-scan"
                        icon="qrcode.viewfinder"
                        iconColor={settingsTileColors.blue}
                        title={pair('scanQrRowTitle')}
                        subtitle={pair('scanQrRowSub')}
                        onPress={requestScan}
                      />
                      <SettingsNavRow
                        testID="devices-other-enter"
                        icon="number"
                        iconColor={settingsTileColors.indigo}
                        title={pair('enterCodeRowTitle')}
                        subtitle={pair('enterCodeRowSub')}
                        onPress={() => onSelectTab('enter')}
                      />
                      <SettingsNavRow
                        testID="devices-other-show"
                        icon="qrcode"
                        iconColor={settingsTileColors.green}
                        title={pair('showMyCodeRow')}
                        subtitle={pair('showMyCodeRowSub')}
                        onPress={() => onSelectTab('show')}
                      />
                    </Section>

                    <Section
                      header={
                        <HStack
                          alignment="center"
                          spacing={8}
                          modifiers={[frame({ maxWidth: Infinity, height: 28 })]}
                        >
                          <HStack
                            spacing={6}
                            alignment="center"
                            modifiers={[frame({ height: 28 })]}
                          >
                            <SwiftUIText
                              modifiers={[
                                font({ size: 13, weight: 'semibold' }),
                                foregroundStyle('secondary'),
                                lineLimit(1),
                              ]}
                            >
                              {pair('nearbySectionHeading')}
                            </SwiftUIText>
                            {isProbingNearby || isSearchingNearby ? (
                              <ProgressView modifiers={[controlSize('small')]} />
                            ) : null}
                          </HStack>
                          <Spacer />
                          {isProbingNearby ? (
                            <SwiftUIText
                              modifiers={[
                                fixedSize(),
                                font({ size: 12, weight: 'semibold' }),
                                foregroundStyle('secondary'),
                                padding({ horizontal: 10 }),
                                frame({ height: 28 }),
                                background(PlatformColor('tertiarySystemFill'), shapes.capsule()),
                              ]}
                            >
                              {pair('nearbyStatusChipProbing')}
                            </SwiftUIText>
                          ) : isExpiredNearby ? (
                            <SwiftUIText
                              modifiers={[
                                fixedSize(),
                                font({ size: 12, weight: 'semibold' }),
                                foregroundStyle(warningSoftText),
                                padding({ horizontal: 10 }),
                                frame({ height: 28 }),
                                background(warningSoftBg, shapes.capsule()),
                              ]}
                            >
                              {pair('nearbyStatusChipExpired')}
                            </SwiftUIText>
                          ) : nearbyUnavailable ? (
                            <SwiftUIText
                              modifiers={[
                                fixedSize(),
                                font({ size: 12, weight: 'semibold' }),
                                foregroundStyle('secondary'),
                                padding({ horizontal: 10 }),
                                frame({ height: 28 }),
                                background(PlatformColor('tertiarySystemFill'), shapes.capsule()),
                              ]}
                            >
                              {pair('nearbyStatusChipUnavailable')}
                            </SwiftUIText>
                          ) : localTempLabel ? (
                            <HStack
                              spacing={6}
                              alignment="center"
                              modifiers={[
                                fixedSize(),
                                padding({ leading: 10, trailing: 3 }),
                                frame({ height: 28 }),
                                background(PlatformColor('tertiarySystemFill'), shapes.capsule()),
                              ]}
                            >
                              <HStack spacing={4} alignment="center">
                                <SwiftUIText
                                  modifiers={[
                                    font({ size: 11, weight: 'semibold' }),
                                    foregroundStyle('secondary'),
                                  ]}
                                >
                                  {pair('localLabelChipPrefix')}
                                </SwiftUIText>
                                <SwiftUIText
                                  testID="devices-local-temp-label"
                                  modifiers={[
                                    font({ size: 12, weight: 'bold', design: 'monospaced' }),
                                    foregroundStyle('primary'),
                                  ]}
                                >
                                  {localTempLabel}
                                </SwiftUIText>
                              </HStack>
                              <SwiftUIButton
                                testID="devices-nearby-refresh"
                                onPress={handleRefreshNearby}
                                modifiers={[
                                  buttonStyle('plain'),
                                  frame({ width: 22, height: 22 }),
                                  background(
                                    PlatformColor('secondarySystemGroupedBackground'),
                                    shapes.circle(),
                                  ),
                                  accessibilityLabelModifier(pair('refreshTempLabel')),
                                ]}
                              >
                                <Image
                                  systemName="arrow.clockwise"
                                  size={11}
                                  color={PlatformColor('secondaryLabel')}
                                  modifiers={[
                                    frame({ width: 22, height: 22 }),
                                    rotationEffect(refreshTurns * 360),
                                    animation(Animation.easeInOut({ duration: 0.6 }), refreshTurns),
                                  ]}
                                />
                              </SwiftUIButton>
                            </HStack>
                          ) : null}
                        </HStack>
                      }
                      footer={nearbyFooterText ? <SwiftUIText>{nearbyFooterText}</SwiftUIText> : undefined}
                    >
                      {isProbingNearby ? (
                        <HStack
                          spacing={12}
                          alignment="center"
                          modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 3 })]}
                        >
                          <Image
                            systemName="dot.radiowaves.left.and.right"
                            size={16}
                            modifiers={[
                              frame({ width: 34, height: 34 }),
                              background(PlatformColor('tertiarySystemFill')),
                              cornerRadius(9),
                            ]}
                          />
                          <VStack alignment="leading" spacing={2}>
                            <SwiftUIText modifiers={[font({ size: 15, weight: 'semibold' })]}>
                              {pair('nearbyProbingTitle')}
                            </SwiftUIText>
                            <SwiftUIText
                              modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}
                            >
                              {pair('nearbyProbingSub')}
                            </SwiftUIText>
                          </VStack>
                          <Spacer />
                        </HStack>
                      ) : isExpiredNearby ? (
                        <HStack
                          spacing={12}
                          alignment="center"
                          modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 3 })]}
                        >
                          <Image
                            systemName="clock"
                            size={16}
                            color={settingsTileColors.orange}
                            modifiers={[
                              frame({ width: 34, height: 34 }),
                              background(warningSoftBg),
                              cornerRadius(9),
                            ]}
                          />
                          <VStack alignment="leading" spacing={2}>
                            <SwiftUIText modifiers={[font({ size: 15, weight: 'semibold' })]}>
                              {pair('nearbyExpiredCompactTitle')}
                            </SwiftUIText>
                            <SwiftUIText
                              modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}
                            >
                              {pair('nearbyExpiredCompactSub')}
                            </SwiftUIText>
                          </VStack>
                          <Spacer />
                          <SwiftUIButton
                            testID="devices-nearby-refresh-expired"
                            onPress={handleRefreshNearby}
                            modifiers={[
                              ...iosSecondaryButtonModifiers(),
                              buttonBorderShape('capsule'),
                              controlSize('small'),
                              fixedSize(),
                              disabled(nearbyRefreshing),
                            ]}
                          >
                            {nearbyRefreshing ? (
                              <ProgressView modifiers={[controlSize('small')]} />
                            ) : (
                              <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                {pair('nearbyRestartShort')}
                              </SwiftUIText>
                            )}
                          </SwiftUIButton>
                        </HStack>
                      ) : nearbyUnavailable ? (
                        <HStack
                          spacing={12}
                          alignment="center"
                          modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 3 })]}
                        >
                          <Image
                            systemName="wifi.slash"
                            size={16}
                            color={PlatformColor('secondaryLabel')}
                            modifiers={[
                              frame({ width: 34, height: 34 }),
                              background(PlatformColor('tertiarySystemFill')),
                              cornerRadius(9),
                            ]}
                          />
                          <VStack alignment="leading" spacing={2}>
                            <SwiftUIText modifiers={[font({ size: 15, weight: 'semibold' })]}>
                              {pair('nearbyUnavailableCompactTitle')}
                            </SwiftUIText>
                            <SwiftUIText
                              modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}
                            >
                              {pair('nearbyUnavailableCompactSub')}
                            </SwiftUIText>
                          </VStack>
                          <Spacer />
                          <HStack spacing={8} alignment="center" modifiers={[fixedSize()]}>
                            <SwiftUIButton
                              testID="devices-nearby-refresh"
                              onPress={handleRefreshNearby}
                              modifiers={[
                                buttonStyle('plain'),
                                frame({ width: 30, height: 30 }),
                                background(PlatformColor('tertiarySystemFill'), shapes.circle()),
                                accessibilityLabelModifier(t('common:action.refresh')),
                              ]}
                            >
                              <Image
                                systemName="arrow.clockwise"
                                size={13}
                                color={PlatformColor('secondaryLabel')}
                                modifiers={[
                                  frame({ width: 30, height: 30 }),
                                  rotationEffect(refreshTurns * 360),
                                  animation(Animation.easeInOut({ duration: 0.6 }), refreshTurns),
                                ]}
                              />
                            </SwiftUIButton>
                            <SwiftUIButton
                              testID="devices-nearby-grant"
                              onPress={onGrantNearbyPermission}
                              modifiers={[buttonStyle('borderless'), fixedSize()]}
                            >
                              <SwiftUIText
                                modifiers={[
                                  font({ size: 13, weight: 'semibold' }),
                                  foregroundStyle(settingsTileColors.blue),
                                ]}
                              >
                                {pair('settingsShort')}
                              </SwiftUIText>
                            </SwiftUIButton>
                          </HStack>
                        </HStack>
                      ) : nearbyPeers.length === 0 ? (
                        <HStack
                          spacing={12}
                          alignment="center"
                          modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 3 })]}
                        >
                          <Image
                            systemName="dot.radiowaves.left.and.right"
                            size={16}
                            modifiers={[
                              frame({ width: 34, height: 34 }),
                              background(PlatformColor('tertiarySystemFill')),
                              cornerRadius(9),
                            ]}
                          />
                          <VStack alignment="leading" spacing={2}>
                            <SwiftUIText modifiers={[font({ size: 15, weight: 'semibold' })]}>
                              {pair('nearbyScanning')}
                            </SwiftUIText>
                            <SwiftUIText
                              modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}
                            >
                              {pair('nearbyScanningCompactSub')}
                            </SwiftUIText>
                          </VStack>
                          <Spacer />
                        </HStack>
                      ) : (
                        <>
                          {isDuplicateNearby ? (
                            <HStack
                              spacing={10}
                              alignment="center"
                              modifiers={[
                                frame({ maxWidth: Infinity }),
                                listRowBackground(warningSoftBg),
                              ]}
                            >
                              <Image
                                systemName="exclamationmark.triangle.fill"
                                size={15}
                                color={warningSoftText}
                              />
                              <SwiftUIText
                                modifiers={[font({ size: 12 }), foregroundStyle(warningSoftText)]}
                              >
                                {pair(NEARBY_PLATFORM_COPY.duplicateBannerKey)}
                              </SwiftUIText>
                              <Spacer />
                              <SwiftUIButton
                                testID="devices-nearby-dup-refresh"
                                onPress={handleRefreshNearby}
                                modifiers={[
                                  buttonStyle('plain'),
                                  fixedSize(),
                                  padding({ horizontal: 11, vertical: 5 }),
                                  background(warningPillBg, shapes.capsule()),
                                  disabled(nearbyRefreshing),
                                ]}
                              >
                                <SwiftUIText
                                  modifiers={[
                                    font({ size: 12, weight: 'semibold' }),
                                    foregroundStyle(warningSoftText),
                                  ]}
                                >
                                  {pair('nearbyRefreshShort')}
                                </SwiftUIText>
                              </SwiftUIButton>
                            </HStack>
                          ) : null}
                          {nearbyPeers.map((peer) => (
                            <HStack
                              key={peer.handle}
                              spacing={12}
                              alignment="center"
                              modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 2 })]}
                            >
                              <Image
                                systemName="dot.radiowaves.left.and.right"
                                size={16}
                                color={isDuplicateNearby ? 'white' : undefined}
                                modifiers={[
                                  frame({ width: 34, height: 34 }),
                                  background(
                                    isDuplicateNearby
                                      ? settingsTileColors.orange
                                      : PlatformColor('tertiarySystemFill'),
                                  ),
                                  cornerRadius(9),
                                ]}
                              />
                              <VStack alignment="leading" spacing={2}>
                                <SwiftUIText modifiers={[font({ size: 15, weight: 'semibold' })]}>
                                  {`${pair('nearbyTitle')} · ${peer.label}`}
                                </SwiftUIText>
                                <SwiftUIText
                                  modifiers={[
                                    font({ size: 12 }),
                                    foregroundStyle(
                                      isDuplicateNearby ? settingsTileColors.orange : 'secondary',
                                    ),
                                  ]}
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
                                  fixedSize(),
                                  disabled(isDuplicateNearby),
                                ]}
                              >
                                <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                  {pair('connectShort')}
                                </SwiftUIText>
                              </SwiftUIButton>
                            </HStack>
                          ))}
                        </>
                      )}
                    </Section>
                  </>
                ) : tab === 'enter' ? (
                  <>
                    <Section
                      header={
                        <SwiftUIText
                          modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}
                        >
                          {pair('enterCodeHelp')}
                        </SwiftUIText>
                      }
                      footer={<SwiftUIText>{pair('tempLabelFootnote')}</SwiftUIText>}
                    >
                      <TextField
                        testID="devices-join-input"
                        text={inputState}
                        placeholder={
                          ticketMode ? t('onboarding:guide.pair.ticketPlaceholder') : pair('inputHint')
                        }
                        autoFocus
                        onTextChange={(next) => {
                          if (next.trim().startsWith('unic-pair:')) {
                            setTicketMode(true);
                          }
                          setInput(next);
                        }}
                        modifiers={[
                          autocorrectionDisabled(true),
                          textInputAutocapitalization('never'),
                          submitLabel('join'),
                          onSubmit(handleSubmit),
                          ...(!ticketMode
                            ? [font({ size: 20, weight: 'semibold', design: 'monospaced' })]
                            : [font({ size: 14, design: 'monospaced' })]),
                        ]}
                      />
                      <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                        <SwiftUIButton
                          testID="devices-join-ticket-mode"
                          onPress={() => {
                            setTicketMode((v) => !v);
                            setInput('');
                            inputState.set('');
                          }}
                          modifiers={[buttonStyle('plain')]}
                        >
                          <SwiftUIText
                            modifiers={[
                              font({ size: 13, weight: 'semibold' }),
                              foregroundStyle(settingsTileColors.blue),
                            ]}
                          >
                            {pair(ticketMode ? 'switchToCode' : 'pasteTicket')}
                          </SwiftUIText>
                        </SwiftUIButton>
                        <Spacer />
                      </HStack>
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
                        spacing={10}
                        modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 14 })]}
                      >
                        <SwiftUIText
                          modifiers={[font({ size: 12, weight: 'semibold' }), foregroundStyle('secondary')]}
                        >
                          {pair('myCodeCardLabel')}
                        </SwiftUIText>
                        {creatingCode && !pairingCode ? (
                          <ProgressView />
                        ) : pairingCode ? (
                          <>
                            <SwiftUIText
                              testID="devices-my-code-value"
                              modifiers={[
                                font({ size: 32, weight: 'bold', design: 'monospaced' }),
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
                            <HStack spacing={8} modifiers={[padding({ top: 4 })]}>
                              <SwiftUIButton
                                testID="devices-copy-code"
                                onPress={onCopyCode}
                                modifiers={[
                                  ...iosProminentButtonModifiers(),
                                  buttonBorderShape('capsule'),
                                  controlSize('small'),
                                ]}
                              >
                                <HStack spacing={5}>
                                  <Image systemName="doc.on.doc" size={12} />
                                  <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                    {pair('copyCode')}
                                  </SwiftUIText>
                                </HStack>
                              </SwiftUIButton>
                              <SwiftUIButton
                                testID="devices-create-code"
                                onPress={onRegenerateCode}
                                modifiers={[
                                  ...iosSecondaryButtonModifiers(),
                                  buttonBorderShape('capsule'),
                                  controlSize('small'),
                                ]}
                              >
                                <HStack spacing={5}>
                                  <Image systemName="arrow.clockwise" size={12} />
                                  <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                    {pair('regenerateCode')}
                                  </SwiftUIText>
                                </HStack>
                              </SwiftUIButton>
                            </HStack>
                          </>
                        ) : (
                          <>
                            <SwiftUIText
                              modifiers={[
                                font({ size: 14 }),
                                foregroundStyle('secondary'),
                                multilineTextAlignment('center'),
                              ]}
                            >
                              {codeError || pair('codeInstructions')}
                            </SwiftUIText>
                            <SwiftUIButton
                              testID="devices-create-code"
                              onPress={onRegenerateCode}
                              modifiers={[
                                ...iosProminentButtonModifiers(),
                                buttonBorderShape('capsule'),
                                controlSize('regular'),
                              ]}
                            >
                              <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                {pair('generateCode')}
                              </SwiftUIText>
                            </SwiftUIButton>
                          </>
                        )}
                      </VStack>
                    </Section>

                    <Section
                      header={
                        <SwiftUIText
                          modifiers={[
                            font({ size: 13, weight: 'semibold' }),
                            foregroundStyle('secondary'),
                          ]}
                        >
                          {pair('offlineSectionTitle')}
                        </SwiftUIText>
                      }
                    >
                      <VStack
                        alignment="leading"
                        spacing={12}
                        modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 6 })]}
                      >
                        <SwiftUIText
                          modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}
                        >
                          {pair('offlineSectionHelp')}
                        </SwiftUIText>

                        {ticket ? (
                          <>
                            {ticket.qr_png ? (
                              <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                                <Spacer />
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
                                <Spacer />
                              </HStack>
                            ) : null}
                            <HStack spacing={8} modifiers={[frame({ maxWidth: Infinity })]}>
                              <SwiftUIButton
                                testID="devices-copy-ticket"
                                onPress={onCopyTicket}
                                modifiers={[
                                  ...iosProminentButtonModifiers(undefined, { fullWidth: true }),
                                  buttonBorderShape('capsule'),
                                  controlSize('regular'),
                                ]}
                              >
                                <HStack spacing={5} modifiers={[frame({ maxWidth: Infinity })]}>
                                  <Spacer />
                                  <Image systemName="doc.on.doc" size={13} />
                                  <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                    {pair('copyTicket')}
                                  </SwiftUIText>
                                  <Spacer />
                                </HStack>
                              </SwiftUIButton>
                              {onClearTicket ? (
                                <SwiftUIButton
                                  testID="devices-hide-qr"
                                  onPress={onClearTicket}
                                  modifiers={[
                                    ...iosSecondaryButtonModifiers(),
                                    buttonBorderShape('capsule'),
                                    controlSize('regular'),
                                  ]}
                                >
                                  <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                    {pair('collapseQr')}
                                  </SwiftUIText>
                                </SwiftUIButton>
                              ) : null}
                            </HStack>
                          </>
                        ) : (
                          <SwiftUIButton
                            testID="devices-export-ticket"
                            onPress={onExportTicket}
                            modifiers={[
                              ...iosSecondaryButtonModifiers({ fullWidth: true }),
                              buttonBorderShape('capsule'),
                              controlSize('regular'),
                              disabled(exportingTicket),
                            ]}
                          >
                            <HStack spacing={6} modifiers={[frame({ maxWidth: Infinity })]}>
                              <Spacer />
                              <Image systemName="qrcode" size={14} />
                              <SwiftUIText modifiers={[font({ size: 13, weight: 'semibold' })]}>
                                {exportingTicket ? pair('preparingQR') : pair('showOfflineQR')}
                              </SwiftUIText>
                              <Spacer />
                            </HStack>
                          </SwiftUIButton>
                        )}
                      </VStack>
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
                      buttonBorderShape('capsule'),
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
                    onPress={requestScan}
                    modifiers={[
                      ...iosSecondaryButtonModifiers({ fullWidth: true }),
                      buttonBorderShape('capsule'),
                      controlSize('large'),
                    ]}
                  >
                    <HStack spacing={6} modifiers={[frame({ maxWidth: Infinity })]}>
                      <Spacer />
                      <SwiftUIText modifiers={[font({ weight: 'semibold' })]}>
                        {pair('switchToScanFull')}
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
      detents={[{ height: stage === 'connecting' ? 250 : 346 }]}
      interactiveDismissDisabled={busy}
    >
      {compactSheetVisible ? (
        <IosSheetPage
          title=""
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
                {selectedPeerLabel
                  ? pair('connectingNearbyPeerBody', { label: selectedPeerLabel })
                  : pair('connectingSimpleBody')}
              </SwiftUIText>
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
                  frame({ width: 58, height: 58 }),
                  background(statusGreen),
                  cornerRadius(29),
                ]}
              />
              <SwiftUIText
                modifiers={[font({ size: 19, weight: 'bold' }), multilineTextAlignment('center')]}
              >
                {approvedPeerName
                  ? pair('connectedHeadline', { name: approvedPeerName })
                  : pair('connectedSheetTitle')}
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
