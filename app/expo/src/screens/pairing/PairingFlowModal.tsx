import { useEffect, useRef, useState } from 'react';
import {
  ActivityIndicator,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';
import { AlertTriangle, ArrowLeft, X } from 'lucide-react-native';
import { useTranslation } from 'react-i18next';

import { AppBottomSheet, AppButton, AppHost } from '@/components/ui';
import type { EngineDevice, PairingCode, SensitiveTicket } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import { PairingNearbySheet } from './PairingNearbySheet';
import { PairingOutcomeSheet } from './PairingOutcomeSheet';
import type { NearbyPairingPeer, NearbyPairingStatus } from './pairingUtils';
import type { PairingFlowStage, PairingFlowTab } from './usePairingFlow';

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
  onSwitchToScan?: () => void;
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
 * Unified Android Material 3 Expressive pairing flow coordinator:
 * - Nearby & Show Code ("idle" non-input views): M3 Modal Bottom Sheet (`PairingNearbySheet`)
 *   with 24dp/6dp segmented cards, live status chip, and integrated local temp label.
 * - Enter Code ("idle" keyboard input) & waiting/error: fullScreen `AppBottomSheet` so the
 *   soft keyboard opens with zero half-sheet-to-fullscreen jump.
 * - Connecting / Verify / Connected / Cancelled / Expired: compact `PairingOutcomeSheet`.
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
    if (!visible || stage !== 'idle' || tab !== 'enter') {
      setDigits(['', '', '', '', '', '']);
      setTicketInput('');
      setTicketMode(false);
    }
  }, [visible, stage, tab]);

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
  const isModalBrowseSheet = stage === 'idle' && (tab === 'nearby' || tab === 'show');
  const isFullScreenSheet = !isCompactSheet && !isModalBrowseSheet;

  const modalSheetVisible = visible && isModalBrowseSheet;
  const inputSheetVisible = visible && isFullScreenSheet;
  const compactSheetVisible = visible && isCompactSheet;

  const topTitle =
    stage === 'waiting-remote'
      ? pair('waitingRemoteTitle')
      : stage === 'error'
        ? pair('phase.failed')
        : pair('enterCodeRow');

  return (
    <>
      <PairingNearbySheet
        visible={modalSheetVisible}
        tab={tab === 'show' ? 'show' : 'nearby'}
        busy={busy}
        creatingCode={creatingCode}
        codeError={codeError}
        pairingCode={pairingCode}
        countdown={countdown}
        localTempLabel={localTempLabel}
        nearbyPeers={nearbyPeers}
        nearbyStatus={nearbyStatus}
        nearbyProbing={nearbyProbing}
        nearbyRefreshing={nearbyRefreshing}
        ticket={ticket}
        exportingTicket={exportingTicket}
        onSelectTab={onSelectTab}
        onConnectNearby={onConnectNearby}
        onRefreshNearby={onRefreshNearby}
        onGrantNearbyPermission={onGrantNearbyPermission}
        onSwitchToScan={onSwitchToScan}
        onRegenerateCode={onRegenerateCode}
        onCopyCode={onCopyCode}
        onExportTicket={onExportTicket}
        onClearTicket={onClearTicket}
        onCopyTicket={onCopyTicket}
        onClose={onClose}
      />

      <AppBottomSheet
        visible={inputSheetVisible}
        fullScreen
        onDismiss={busy ? () => {} : onClose}
      >
        <View style={s.topBar}>
          {stage === 'idle' ? (
            <Pressable
              testID="devices-pairing-back"
              accessibilityRole="button"
              accessibilityLabel={t('common:action.back')}
              disabled={busy}
              onPress={() => onSelectTab('nearby')}
              hitSlop={8}
              style={({ pressed }) => [
                s.iconBtn,
                pressed && { opacity: 0.6 },
                busy && s.disabled,
              ]}
            >
              <ArrowLeft size={21} color={c.textPrimary as string} />
            </Pressable>
          ) : null}
          <Text style={[s.title, s.flex1, { color: c.textPrimary }]} numberOfLines={1}>
            {topTitle}
          </Text>
          <Pressable
            testID="pairing-flow-close"
            accessibilityRole="button"
            accessibilityLabel={t('common:action.close')}
            disabled={busy}
            onPress={onClose}
            hitSlop={8}
            style={({ pressed }) => [
              s.iconBtn,
              pressed && { opacity: 0.6 },
              busy && s.disabled,
            ]}
          >
            <X size={20} color={c.textPrimary as string} />
          </Pressable>
        </View>

        <ScrollView
          keyboardShouldPersistTaps="handled"
          showsVerticalScrollIndicator={false}
          contentContainerStyle={s.scrollContent}
        >
          {stage === 'idle' ? (
            <>
              <Text style={[s.leadHint, { color: c.textSecondary }]}>
                {pair('enterCodeHelp')}
              </Text>

              <View style={[s.entryCard, { backgroundColor: c.surfaceHigh }]}>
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
                            backgroundColor: c.background,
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
                    placeholder={t('onboarding:guide.pair.ticketPlaceholder')}
                    placeholderTextColor={c.textSecondary}
                    autoCapitalize="none"
                    autoCorrect={false}
                    multiline
                    style={[
                      s.ticketInput,
                      {
                        backgroundColor: c.background,
                        borderColor: c.separator,
                        color: c.textPrimary,
                      },
                    ]}
                  />
                )}

                <View style={s.helperRow}>
                  <Pressable
                    testID="devices-join-ticket-mode"
                    onPress={() => setTicketMode(!ticketMode)}
                    hitSlop={8}
                  >
                    <Text style={[s.linkText, { color: c.accent }]}>
                      {pair(ticketMode ? 'switchToCode' : 'pasteTicket')}
                    </Text>
                  </Pressable>
                </View>
              </View>

              <Text style={[s.footnote, { color: c.textSecondary }]}>
                {pair('tempLabelFootnote')}
              </Text>

              {errorMessage ? (
                <View style={[s.errorBox, { backgroundColor: c.errorContainer }]}>
                  <Text style={[s.errorText, { color: c.onErrorContainer }]}>
                    {errorMessage}
                  </Text>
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
                {onSwitchToScan ? (
                  <AppHost matchContents={{ vertical: true }}>
                    <AppButton
                      testID="devices-switch-scan"
                      title={pair('switchToScanFull')}
                      variant="tonal"
                      size="large"
                      fullWidth
                      colors={{
                        containerColor: c.accentContainer,
                        contentColor: c.onAccentContainer,
                      }}
                      onPress={onSwitchToScan}
                    />
                  </AppHost>
                ) : null}
              </View>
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
        selectedPeerLabel={selectedPeerLabel}
        onApprove={onApprove}
        onReject={onReject}
        onBackToNearby={onBackToNearby}
        onClose={onClose}
      />
    </>
  );
}

const s = StyleSheet.create({
  topBar: {
    height: 52,
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 12,
    gap: 8,
  },
  iconBtn: {
    width: 40,
    height: 40,
    borderRadius: 20,
    alignItems: 'center',
    justifyContent: 'center',
  },
  disabled: {
    opacity: 0.4,
  },
  flex1: { flex: 1 },
  title: {
    fontSize: 20,
    fontWeight: '700',
    letterSpacing: -0.2,
  },
  scrollContent: {
    paddingHorizontal: 18,
    paddingTop: 4,
    paddingBottom: 24,
  },
  leadHint: {
    fontSize: 13,
    lineHeight: 18,
    paddingHorizontal: 4,
    paddingBottom: 14,
  },
  entryCard: {
    borderRadius: 24,
    padding: 18,
    gap: 12,
  },
  otpGrid: {
    flexDirection: 'row',
    gap: 8,
    justifyContent: 'space-between',
  },
  otpBox: {
    flex: 1,
    height: 52,
    borderRadius: 14,
    borderWidth: 1.5,
    fontSize: 22,
    fontWeight: '700',
    fontVariant: ['tabular-nums'],
  },
  ticketInput: {
    minHeight: 82,
    borderRadius: 14,
    borderWidth: 1,
    padding: 12,
    fontSize: 13.5,
    textAlignVertical: 'top',
  },
  helperRow: {
    flexDirection: 'row',
    justifyContent: 'space-between',
    alignItems: 'center',
  },
  linkText: {
    fontSize: 12.5,
    fontWeight: '600',
  },
  footnote: {
    fontSize: 12,
    lineHeight: 17,
    paddingTop: 7,
    paddingHorizontal: 6,
  },
  actions: {
    gap: 10,
    marginTop: 20,
  },
  errorBox: {
    marginTop: 12,
    borderRadius: 14,
    padding: 12,
  },
  errorText: {
    fontSize: 13.5,
    lineHeight: 19,
    textAlign: 'center',
  },
  outcomeWrap: {
    alignItems: 'center',
    paddingHorizontal: 6,
    paddingTop: 18,
    gap: 10,
  },
  outcomeTitle: {
    fontSize: 19,
    fontWeight: '700',
    textAlign: 'center',
  },
  outcomeBody: {
    fontSize: 13.5,
    lineHeight: 20,
    textAlign: 'center',
    maxWidth: 290,
  },
  outcomeActions: {
    width: '100%',
    gap: 8,
    marginTop: 10,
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
  subtitleCenter: {
    fontSize: 14,
    lineHeight: 20,
    textAlign: 'center',
  },
  centerAction: {
    width: '100%',
    paddingTop: 8,
  },
});
