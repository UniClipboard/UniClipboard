import { useEffect, useRef, useState } from 'react';
import {
  ActivityIndicator,
  Image,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import {
  AlertTriangle,
  ArrowLeft,
  Check,
  ChevronRight,
  Copy,
  Hash,
  Lock,
  QrCode,
  Radio,
  RefreshCw,
  ScanLine,
  X,
} from 'lucide-react-native';
import { useTranslation } from 'react-i18next';

import { AppBottomSheet, AppButton, AppHost } from '@/components/ui';
import type { EngineDevice, PairingCode, SensitiveTicket } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import type { PairingFlowStage, PairingFlowTab } from './usePairingFlow';
import { PairingOutcomeSheet } from './PairingOutcomeSheet';
import {
  formatPairingCodeDisplay,
  hasDuplicateNearbyLabels,
  type NearbyPairingPeer,
  type NearbyPairingStatus,
} from './pairingUtils';

export interface PairingFlowModalProps {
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
  onSwitchToScan?: () => void;
  onRegenerateCode: () => void;
  onCancelCode: () => void;
  onCopyCode: () => void;
  onExportTicket: () => void;
  onCopyTicket: () => void;
  onApprove: (scope?: import('@/engine/types').ApprovalScope) => void;
  onReject: () => void;
  onRetryEntry: () => void;
  onClose: () => void;
}

/**
 * Unified M3 bottom-sheet pairing flow (Android & shared fallback):
 * - Idle: Segmented tabs ("Enter code" with 6-box OTP + ticket toggle | "This device's code" + optional offline QR)
 * - Connecting: 3-step live handshake progress
 * - Verify: Automatic inline fingerprint verification (Approve / Reject / Later)
 * - Waiting-remote / Connected / Error: Clear guided feedback
 */
export function PairingFlowModal({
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
}: PairingFlowModalProps) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const c = theme.colors;
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);

  const [digits, setDigits] = useState<string[]>(['', '', '', '', '', '']);
  const [ticketMode, setTicketMode] = useState(false);
  const [ticketInput, setTicketInput] = useState('');
  const digitRefs = useRef<Array<TextInput | null>>([]);

  useEffect(() => {
    if (!visible || stage !== 'idle') {
      setDigits(['', '', '', '', '', '']);
      setTicketInput('');
      setTicketMode(false);
    }
  }, [visible, stage]);

  // Open directly into numeric entry without a half-sheet layout jump.
  useEffect(() => {
    if (!visible || stage !== 'idle' || tab !== 'enter' || ticketMode) return;
    const timer = setTimeout(() => {
      digitRefs.current[0]?.focus();
    }, 180);
    return () => clearTimeout(timer);
  }, [visible, stage, tab, ticketMode]);

  const handleDigitChange = (index: number, value: string) => {
    const trimmed = value.trim();
    if (trimmed.startsWith('unic-pair:')) {
      setTicketMode(true);
      setTicketInput(trimmed);
      return;
    }
    const clean = value.replace(/\D/g, '');
    if (clean.length > 1) {
      const next = [...digits];
      clean
        .slice(0, 6)
        .split('')
        .forEach((d, offset) => {
          next[offset] = d;
        });
      setDigits(next);
      digitRefs.current[Math.min(5, clean.length)]?.focus();
      return;
    }
    const next = [...digits];
    next[index] = clean.slice(-1);
    setDigits(next);
    if (next[index] && index < 5) {
      digitRefs.current[index + 1]?.focus();
    }
  };

  const isInputReady = ticketMode
    ? ticketInput.trim().length > 0
    : digits.every((d) => /^\d$/.test(d));

  const submitEntry = () => {
    if (!isInputReady || busy) return;
    onSubmitInput(ticketMode ? ticketInput : digits.join(''));
  };

  const isCompactSheet =
    stage === 'connecting' ||
    stage === 'verify' ||
    stage === 'connected' ||
    stage === 'cancelled' ||
    stage === 'expired';
  const isSubTab = stage === 'idle' && (tab === 'enter' || tab === 'show');
  const isDuplicateNearby =
    nearbyStatus === 'duplicate' || hasDuplicateNearbyLabels(nearbyPeers);
  const isDeniedNearby = nearbyStatus === 'denied';
  const topTitle =
    tab === 'enter'
      ? pair('enterCodeRow')
      : tab === 'show'
        ? pair('showMyCodeRow')
        : pair('addDeviceTitle');

  const inputSheetVisible = visible && !isCompactSheet;
  const compactSheetVisible = visible && isCompactSheet;

  return (
    <>
    <AppBottomSheet
      visible={inputSheetVisible}
      fullScreen
      onDismiss={busy ? () => {} : onClose}
    >
      <View style={s.topBar}>
        <Pressable
          testID={isSubTab ? 'devices-pairing-back' : 'pairing-flow-close'}
          accessibilityRole="button"
          accessibilityLabel={isSubTab ? t('common:action.back') : t('common:action.close')}
          disabled={busy}
          onPress={isSubTab ? () => onSelectTab('nearby') : onClose}
          hitSlop={8}
          style={[s.closeBtn, busy && s.closeBtnDisabled]}
        >
          {isSubTab ? (
            <ArrowLeft size={22} color={c.textPrimary as string} />
          ) : (
            <X size={22} color={c.textPrimary as string} />
          )}
        </Pressable>
        <Text style={[s.title, s.flex1, { color: c.textPrimary }]} numberOfLines={1}>
          {topTitle}
        </Text>
      </View>
      <ScrollView
        keyboardShouldPersistTaps="handled"
        showsVerticalScrollIndicator={false}
        contentContainerStyle={s.scrollContent}
      >
        {stage === 'idle' ? (
          <>
            {tab === 'nearby' ? (
              <>
                <View style={s.sectionBlock}>
                  <View style={s.sectionHeaderRow}>
                    <Text style={[s.sectionLabel, { color: c.accent }]}>{pair('nearbyTitle')}</Text>
                    {!isDeniedNearby ? (
                      <Text style={[s.sectionTimer, { color: c.textSecondary }]}>
                        {nearbyCountdown}
                      </Text>
                    ) : null}
                  </View>

                  <View style={[s.tonalCard, { backgroundColor: c.surfaceLow }]}>
                    {isDeniedNearby ? (
                      <View style={s.nearbyEmpty}>
                        <View style={[s.nearbyIconBox, { backgroundColor: c.warningContainer }]}>
                          <Lock size={20} color={c.warning as string} />
                        </View>
                        <Text style={[s.nearbyEmptyTitle, { color: c.textPrimary }]}>
                          {pair('nearbyDeniedTitle')}
                        </Text>
                        <Text style={[s.nearbyEmptyBody, { color: c.textSecondary }]}>
                          {pair('nearbyDeniedHint')}
                        </Text>
                        <View style={s.fullWidth}>
                          <AppHost matchContents={{ vertical: true }}>
                            <AppButton
                              testID="devices-nearby-grant"
                              title={pair('nearbyDeniedAction')}
                              variant="filled"
                              fullWidth
                              onPress={onGrantNearbyPermission}
                            />
                          </AppHost>
                        </View>
                      </View>
                    ) : nearbyPeers.length === 0 ? (
                      <View style={s.nearbyEmpty}>
                        {nearbyStatus !== 'failed' ? <ActivityIndicator size="small" color={c.accent} /> : null}
                        <Text style={[s.nearbyEmptyTitle, { color: c.textPrimary }]}>
                          {pair(nearbyStatus === 'failed' ? 'nearbyUnavailable' : 'nearbyScanning')}
                        </Text>
                        <Text style={[s.nearbyEmptyBody, { color: c.textSecondary }]}>
                          {pair(nearbyStatus === 'failed' ? 'nearbyUnavailableHint' : 'nearbyScanningHint')}
                        </Text>
                      </View>
                    ) : (
                      nearbyPeers.map((peer, idx) => (
                        <View
                          key={peer.handle}
                          style={[
                            s.nearbyRow,
                            idx > 0 && { borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: c.separator },
                          ]}
                        >
                          <View
                            style={[
                              s.nearbyIconBox,
                              {
                                backgroundColor: isDuplicateNearby
                                  ? c.warningContainer
                                  : c.accentContainer,
                              },
                            ]}
                          >
                            <Radio
                              size={18}
                              color={
                                (isDuplicateNearby ? c.warning : c.onAccentContainer) as string
                              }
                            />
                          </View>
                          <View style={s.flex1}>
                            <Text style={[s.nearbyRowTitle, { color: c.textPrimary }]}>
                              {`${pair('nearbyTitle')} · ${peer.label}`}
                            </Text>
                            <Text style={[s.nearbyRowSub, { color: c.textSecondary }]}>
                              {isDuplicateNearby
                                ? pair('nearbyDuplicateRow')
                                : pair('nearbySameLan')}
                            </Text>
                          </View>
                          <Pressable
                            testID={`devices-nearby-connect-${peer.label}`}
                            disabled={isDuplicateNearby}
                            onPress={() => onConnectNearby(peer)}
                            style={[
                              s.tonalConnectBtn,
                              { backgroundColor: c.accentContainer },
                              isDuplicateNearby && s.closeBtnDisabled,
                            ]}
                          >
                            <Text style={[s.tonalConnectText, { color: c.onAccentContainer }]}>
                              {pair('connect')}
                            </Text>
                          </Pressable>
                        </View>
                      ))
                    )}
                  </View>

                  <Text style={[s.sectionFooter, { color: c.textSecondary }]}>
                    {isDuplicateNearby ? pair('nearbyDuplicateFooter') : pair('nearbyFooter')}
                  </Text>
                </View>

                {!isDeniedNearby ? (
                  <View style={[s.localLabelCard, { backgroundColor: c.surfaceMid }]}>
                    <View style={s.flex1}>
                      <Text style={[s.nearbyRowTitle, { color: c.textPrimary }]}>
                        {pair('localLabelTitle')}
                      </Text>
                      <Text style={[s.nearbyRowSub, { color: c.textSecondary }]}>
                        {pair('localLabelHint')}
                      </Text>
                    </View>
                    <Text
                      testID="devices-local-temp-label"
                      style={[s.localLabelDigits, { color: c.accent }]}
                    >
                      {localTempLabel}
                    </Text>
                    <Pressable
                      testID="devices-nearby-refresh"
                      accessibilityRole="button"
                      accessibilityLabel={pair('refreshTempLabel')}
                      onPress={onRefreshNearby}
                      hitSlop={8}
                      style={s.miniRefreshBtn}
                    >
                      <RefreshCw size={16} color={c.textSecondary as string} />
                    </Pressable>
                  </View>
                ) : null}

                <View style={s.sectionBlock}>
                  <Text style={[s.sectionLabel, { color: c.accent }]}>
                    {pair('otherMethodsTitle')}
                  </Text>
                  <View style={[s.tonalCard, { backgroundColor: c.surfaceLow }]}>
                    {onSwitchToScan ? (
                      <Pressable
                        testID="devices-other-scan"
                        onPress={onSwitchToScan}
                        style={s.methodRow}
                      >
                        <View style={[s.methodIconBox, { backgroundColor: c.surfaceHigh }]}>
                          <ScanLine size={17} color={c.textSecondary as string} />
                        </View>
                        <Text style={[s.methodRowText, s.flex1, { color: c.textPrimary }]}>
                          {pair('scanQrRow')}
                        </Text>
                        <ChevronRight size={17} color={c.textSecondary as string} />
                      </Pressable>
                    ) : null}
                    <Pressable
                      testID="devices-other-enter"
                      onPress={() => onSelectTab('enter')}
                      style={[
                        s.methodRow,
                        onSwitchToScan && {
                          borderTopWidth: StyleSheet.hairlineWidth,
                          borderTopColor: c.separator,
                        },
                      ]}
                    >
                      <View style={[s.methodIconBox, { backgroundColor: c.surfaceHigh }]}>
                        <Hash size={17} color={c.textSecondary as string} />
                      </View>
                      <Text style={[s.methodRowText, s.flex1, { color: c.textPrimary }]}>
                        {pair('enterCodeRow')}
                      </Text>
                      <ChevronRight size={17} color={c.textSecondary as string} />
                    </Pressable>
                    <Pressable
                      testID="devices-other-show"
                      onPress={() => onSelectTab('show')}
                      style={[
                        s.methodRow,
                        { borderTopWidth: StyleSheet.hairlineWidth, borderTopColor: c.separator },
                      ]}
                    >
                      <View style={[s.methodIconBox, { backgroundColor: c.surfaceHigh }]}>
                        <QrCode size={17} color={c.textSecondary as string} />
                      </View>
                      <Text style={[s.methodRowText, s.flex1, { color: c.textPrimary }]}>
                        {pair('showMyCodeRow')}
                      </Text>
                      <ChevronRight size={17} color={c.textSecondary as string} />
                    </Pressable>
                  </View>
                </View>
              </>
            ) : tab === 'enter' ? (
              <>
                <Text style={[s.subtitle, { color: c.textSecondary }]}>
                  {pair('enterCodeHelp')}
                </Text>

                {!ticketMode ? (
                  <View style={s.otpGrid}>
                    {digits.map((digit, idx) => (
                      <TextInput
                        key={idx}
                        ref={(el) => {
                          digitRefs.current[idx] = el;
                        }}
                        testID={idx === 0 ? 'devices-join-input' : `devices-otp-${idx}`}
                        value={digit}
                        keyboardType="number-pad"
                        maxLength={6}
                        textAlign="center"
                        selectTextOnFocus
                        onChangeText={(val) => handleDigitChange(idx, val)}
                        onKeyPress={({ nativeEvent }) => {
                          if (nativeEvent.key === 'Backspace' && !digit && idx > 0) {
                            const next = [...digits];
                            next[idx - 1] = '';
                            setDigits(next);
                            digitRefs.current[idx - 1]?.focus();
                          }
                        }}
                        style={[
                          s.otpBox,
                          {
                            backgroundColor: c.surfaceMid,
                            borderColor: digit ? c.accent : c.separator,
                            color: c.textPrimary,
                          },
                        ]}
                      />
                    ))}
                  </View>
                ) : (
                  <TextInput
                    testID="devices-join-input"
                    value={ticketInput}
                    onChangeText={setTicketInput}
                    placeholder={pair('inputHint')}
                    placeholderTextColor={c.textSecondary}
                    autoCapitalize="none"
                    autoCorrect={false}
                    multiline
                    style={[
                      s.ticketInput,
                      {
                        backgroundColor: c.surfaceMid,
                        borderColor: c.separator,
                        color: c.textPrimary,
                      },
                    ]}
                  />
                )}

                <View style={s.helperRow}>
                  <Pressable testID="devices-join-ticket-mode" onPress={() => setTicketMode(!ticketMode)} hitSlop={8}>
                    <Text style={[s.linkText, { color: c.accent }]}>
                      {pair(ticketMode ? 'switchToCode' : 'pasteTicket')}
                    </Text>
                  </Pressable>
                  {onSwitchToScan && (
                    <Pressable onPress={onSwitchToScan} hitSlop={8} style={s.inlineIconLink}>
                      <QrCode size={14} color={c.accent as string} />
                      <Text style={[s.linkText, { color: c.accent }]}>{pair('scanShort')}</Text>
                    </Pressable>
                  )}
                </View>

                {errorMessage ? (
                  <View style={[s.errorBox, { backgroundColor: c.errorContainer }]}>
                    <Text style={[s.errorText, { color: c.onErrorContainer }]}>{errorMessage}</Text>
                  </View>
                ) : null}

                <View style={s.actions}>
                  <AppHost matchContents={{ vertical: true }}>
                    <AppButton
                      testID="devices-join-submit"
                      title={pair('connect')}
                      variant="filled"
                      size="large"
                      fullWidth
                      disabled={!isInputReady || busy}
                      onPress={submitEntry}
                    />
                  </AppHost>
                </View>
              </>
            ) : (
              <>
                <View style={[s.codeCard, { backgroundColor: c.surfaceMid }]}>
                  {creatingCode && !pairingCode ? (
                    <ActivityIndicator size="large" color={c.accent} />
                  ) : pairingCode ? (
                    <>
                      <Text
                        testID="devices-my-code-value"
                        selectable
                        style={[s.codeDigits, { color: c.textPrimary }]}
                      >
                        {formatPairingCodeDisplay(pairingCode.code)}
                      </Text>
                      {countdown ? (
                        <Text style={[s.codeCountdown, { color: c.textSecondary }]}>
                          {pair('codeExpiresIn', { time: countdown })}
                        </Text>
                      ) : null}
                      <View style={s.codeActionRow}>
                        <Pressable
                          testID="devices-copy-code"
                          onPress={onCopyCode}
                          style={[s.pillAction, { backgroundColor: c.accentContainer }]}
                        >
                          <Copy size={14} color={c.onAccentContainer as string} />
                          <Text style={[s.pillActionText, { color: c.onAccentContainer }]}>
                            {pair('copyCode')}
                          </Text>
                        </Pressable>
                        <Pressable
                          testID="devices-create-code"
                          onPress={onRegenerateCode}
                          style={[s.pillAction, { backgroundColor: c.surfaceHigh }]}
                        >
                          <RefreshCw size={14} color={c.textPrimary as string} />
                          <Text style={[s.pillActionText, { color: c.textPrimary }]}>
                            {pair('regenerateCode')}
                          </Text>
                        </Pressable>
                      </View>
                    </>
                  ) : (
                    <>
                      <Text style={[s.subtitleCenter, { color: c.textSecondary }]}>
                        {codeError || pair('codeInstructions')}
                      </Text>
                      <AppHost matchContents={{ vertical: true }}>
                        <AppButton
                          testID="devices-create-code"
                          title={pair('generateCode')}
                          variant="filled"
                          onPress={onRegenerateCode}
                        />
                      </AppHost>
                    </>
                  )}
                </View>

                <Text style={[s.subtitleCenter, { color: c.textSecondary }]}>
                  {pair('myCodeAutoPopupHint')}
                </Text>

                {pairingCode ? (
                  <AppHost matchContents={{ vertical: true }}>
                    <AppButton
                      testID="devices-cancel-code"
                      title={pair('cancelCode')}
                      variant="text"
                      fullWidth
                      onPress={onCancelCode}
                    />
                  </AppHost>
                ) : null}

                {/* Collapsible offline QR / ticket section */}
                <View style={[s.offlineCard, { backgroundColor: c.surfaceMid }]}>
                  <Text style={[s.offlineTitle, { color: c.textPrimary }]}>
                    {pair('offlineSectionTitle')}
                  </Text>
                  <Text style={[s.offlineHint, { color: c.textSecondary }]}>
                    {pair('offlineSectionHelp')}
                  </Text>
                  {ticket ? (
                    <>
                      {ticket.qr_png ? (
                        <View style={s.qrWrap}>
                          <Image
                            testID="devices-pairing-qr"
                            accessibilityLabel={pair('ticketTitle')}
                            source={{ uri: `data:image/png;base64,${ticket.qr_png}` }}
                            style={s.qrImage}
                          />
                        </View>
                      ) : null}
                      <AppHost matchContents={{ vertical: true }}>
                        <AppButton
                          testID="devices-copy-ticket"
                          title={pair('copyTicket')}
                          variant="tonal"
                          fullWidth
                          onPress={onCopyTicket}
                        />
                      </AppHost>
                    </>
                  ) : (
                    <AppHost matchContents={{ vertical: true }}>
                      <AppButton
                        testID="devices-export-ticket"
                        title={exportingTicket ? pair('preparingQR') : pair('showOfflineQR')}
                        variant="outlined"
                        fullWidth
                        disabled={exportingTicket}
                        onPress={onExportTicket}
                      />
                    </AppHost>
                  )}
                </View>
              </>
            )}
          </>
        ) : stage === 'waiting-remote' ? (
          <View style={s.outcomeWrap}>
            <ActivityIndicator size="large" color={c.accent} />
            <Text style={[s.outcomeTitle, { color: c.textPrimary }]}>
              {pair('waitingRemoteHeadline', { name: approvedPeerName })}
            </Text>
            <Text style={[s.outcomeBody, { color: c.textSecondary }]}>
              {pair('waitingRemoteBody')}
            </Text>
            <View style={s.outcomeActions}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-approve-done"
                  title={tab === 'nearby' ? t('common:action.close') : pair('waitInBackground')}
                  variant="tonal"
                  size="large"
                  fullWidth
                  onPress={onClose}
                />
              </AppHost>
            </View>
          </View>
        ) : (
          <View style={s.centerStage}>
            <View style={[s.statusCircle, { backgroundColor: c.errorContainer }]}>
              <AlertTriangle size={28} color={c.error as string} />
            </View>
            <Text style={[s.centerTitle, { color: c.textPrimary }]}>{pair('phase.failed')}</Text>
            <Text style={[s.subtitleCenter, { color: c.textSecondary }]}>
              {errorMessage || pair('actionFailed')}
            </Text>
            <View style={[s.centerAction, s.actions]}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  title={pair('tryAgain')}
                  variant="filled"
                  size="large"
                  fullWidth
                  onPress={onRetryEntry}
                />
              </AppHost>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  title={t('common:action.close')}
                  variant="text"
                  fullWidth
                  onPress={onClose}
                />
              </AppHost>
            </View>
          </View>
        )}
      </ScrollView>
    </AppBottomSheet>

    <PairingOutcomeSheet
      visible={compactSheetVisible}
      stage={stage}
      busy={busy}
      errorMessage={errorMessage}
      verifyDevice={verifyDevice}
      approvedPeerName={approvedPeerName}
      cancelledPeerName={cancelledPeerName}
      onApprove={onApprove}
      onReject={onReject}
      onBackToNearby={onBackToNearby}
      onClose={onClose}
    />
    </>
  );
}

const s = StyleSheet.create({
  fullWidth: { width: '100%' },
  sectionBlock: { gap: 8 },
  sectionHeaderRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 4,
  },
  sectionLabel: { fontSize: 12.5, fontWeight: '600' },
  sectionTimer: { fontSize: 12, fontVariant: ['tabular-nums'] },
  sectionFooter: { fontSize: 12, lineHeight: 17, paddingHorizontal: 6 },
  tonalCard: { borderRadius: 22, overflow: 'hidden' },
  nearbyEmpty: {
    paddingVertical: 22,
    paddingHorizontal: 18,
    alignItems: 'center',
    gap: 8,
  },
  nearbyEmptyTitle: { fontSize: 14.5, fontWeight: '600', textAlign: 'center' },
  nearbyEmptyBody: { fontSize: 12.5, lineHeight: 18, textAlign: 'center' },
  nearbyRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  nearbyIconBox: {
    width: 38,
    height: 38,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
  },
  nearbyRowTitle: { fontSize: 14.5, fontWeight: '600' },
  nearbyRowSub: { fontSize: 12, marginTop: 1 },
  tonalConnectBtn: {
    height: 34,
    paddingHorizontal: 14,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
  },
  tonalConnectText: { fontSize: 13, fontWeight: '600' },
  localLabelCard: {
    borderRadius: 22,
    paddingHorizontal: 15,
    paddingVertical: 13,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
  },
  localLabelDigits: {
    fontSize: 21,
    fontWeight: '700',
    letterSpacing: 2,
    fontVariant: ['tabular-nums'],
  },
  miniRefreshBtn: {
    width: 32,
    height: 32,
    borderRadius: 16,
    alignItems: 'center',
    justifyContent: 'center',
  },
  methodRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 13,
  },
  methodIconBox: {
    width: 34,
    height: 34,
    borderRadius: 11,
    alignItems: 'center',
    justifyContent: 'center',
  },
  methodRowText: { fontSize: 14.5, fontWeight: '500' },
  scopeRowCard: { borderRadius: 18, paddingHorizontal: 15, paddingVertical: 12 },
  escapeRow: { flexDirection: 'row', gap: 8 },
  outcomeScroll: { paddingTop: 6, paddingBottom: 18 },
  outcomeWrap: { alignItems: 'center', paddingHorizontal: 6, gap: 10 },
  outcomeEmblem: {
    width: 56,
    height: 56,
    borderRadius: 18,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 2,
  },
  outcomeTitle: { fontSize: 19, fontWeight: '700', textAlign: 'center' },
  outcomeBody: { fontSize: 13.5, lineHeight: 20, textAlign: 'center', maxWidth: 290 },
  outcomeActions: { width: '100%', gap: 4, marginTop: 10 },
  topBar: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 12,
    paddingTop: 8,
    paddingBottom: 6,
    gap: 8,
  },
  closeBtn: {
    width: 44,
    height: 44,
    borderRadius: 22,
    alignItems: 'center',
    justifyContent: 'center',
  },
  closeBtnDisabled: {
    opacity: 0.4,
  },
  scrollContent: {
    paddingHorizontal: 20,
    paddingBottom: 20,
    gap: 14,
  },
  flex1: { flex: 1 },
  title: {
    fontSize: 20,
    fontWeight: '700',
  },
  subtitle: {
    fontSize: 14,
    lineHeight: 20,
  },
  subtitleCenter: {
    fontSize: 14,
    lineHeight: 20,
    textAlign: 'center',
  },
  segmentBar: {
    flexDirection: 'row',
    padding: 4,
    borderRadius: 16,
    gap: 4,
  },
  segmentBtn: {
    flex: 1,
    paddingVertical: 10,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
  },
  segmentText: {
    fontSize: 14,
    fontWeight: '500',
  },
  segmentTextSelected: {
    fontWeight: '700',
  },
  otpGrid: {
    flexDirection: 'row',
    gap: 8,
    justifyContent: 'space-between',
  },
  otpBox: {
    flex: 1,
    height: 54,
    borderRadius: 14,
    borderWidth: 1.5,
    fontSize: 22,
    fontWeight: '700',
    fontVariant: ['tabular-nums'],
  },
  ticketInput: {
    minHeight: 84,
    borderRadius: 14,
    borderWidth: 1,
    padding: 12,
    fontSize: 14,
    textAlignVertical: 'top',
  },
  helperRow: {
    flexDirection: 'row',
    justifyContent: 'space-between',
    alignItems: 'center',
  },
  inlineIconLink: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
  },
  linkText: {
    fontSize: 14,
    fontWeight: '600',
  },
  codeCard: {
    borderRadius: 20,
    padding: 20,
    alignItems: 'center',
    gap: 10,
  },
  codeDigits: {
    fontSize: 34,
    fontWeight: '700',
    letterSpacing: 3,
    fontVariant: ['tabular-nums'],
  },
  codeCountdown: {
    fontSize: 13,
    fontVariant: ['tabular-nums'],
  },
  codeActionRow: {
    flexDirection: 'row',
    gap: 10,
    marginTop: 6,
  },
  pillAction: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    paddingHorizontal: 14,
    paddingVertical: 9,
    borderRadius: 20,
  },
  pillActionText: {
    fontSize: 13,
    fontWeight: '600',
  },
  offlineCard: {
    borderRadius: 18,
    padding: 16,
    gap: 10,
  },
  offlineTitle: {
    fontSize: 15,
    fontWeight: '600',
  },
  offlineHint: {
    fontSize: 13,
    lineHeight: 19,
  },
  qrWrap: {
    alignSelf: 'center',
    backgroundColor: '#FFFFFF',
    padding: 12,
    borderRadius: 16,
  },
  qrImage: {
    width: 210,
    height: 210,
  },
  actions: {
    gap: 8,
  },
  errorBox: {
    borderRadius: 12,
    padding: 12,
  },
  errorText: {
    fontSize: 14,
    lineHeight: 20,
    textAlign: 'center',
  },
  centerStage: {
    alignItems: 'center',
    paddingTop: 12,
    gap: 12,
  },
  statusCircle: {
    width: 60,
    height: 60,
    borderRadius: 30,
    alignItems: 'center',
    justifyContent: 'center',
  },
  centerTitle: {
    fontSize: 20,
    fontWeight: '700',
    textAlign: 'center',
  },
  centerAction: {
    width: '100%',
    paddingTop: 8,
  },
  stepsList: {
    width: '100%',
    paddingHorizontal: 12,
    gap: 10,
    marginTop: 4,
  },
  stepRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
  },
  stepIconSlot: {
    width: 20,
    height: 20,
    alignItems: 'center',
    justifyContent: 'center',
  },
  stepDot: {
    width: 8,
    height: 8,
    borderRadius: 4,
  },
  stepText: {
    fontSize: 14,
  },
  verifyHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 14,
  },
  verifyBadge: {
    width: 46,
    height: 46,
    borderRadius: 14,
    alignItems: 'center',
    justifyContent: 'center',
  },
  fpCard: {
    borderRadius: 20,
    padding: 16,
    gap: 12,
  },
  peerRow: {
    flexDirection: 'row',
    alignItems: 'baseline',
    justifyContent: 'space-between',
    gap: 12,
  },
  peerName: {
    flex: 1,
    fontSize: 16,
    fontWeight: '600',
  },
  peerId: {
    fontSize: 12,
    fontVariant: ['tabular-nums'],
  },
  fpBox: {
    borderRadius: 14,
    paddingVertical: 14,
    paddingHorizontal: 12,
    alignItems: 'center',
    gap: 6,
  },
  fpLabelRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
  },
  fpLabel: {
    fontSize: 12,
    fontWeight: '600',
  },
  fpValue: {
    fontSize: 18,
    lineHeight: 28,
    fontWeight: '700',
    letterSpacing: 1.4,
    textAlign: 'center',
    fontVariant: ['tabular-nums'],
  },
});
