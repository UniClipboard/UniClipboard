import { PairingApprovalSheet } from '@/screens/pairing/PairingApprovalSheet';
import { ActivityIndicator, ScrollView, StyleSheet, Text, View } from 'react-native';
import { Check, Clock, X } from 'lucide-react-native';
import { useTranslation } from 'react-i18next';

import { AppBottomSheet, AppButton, AppHost } from '@/components/ui';
import type { EngineDevice } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import type { PairingFlowStage } from './usePairingFlow';

export interface PairingOutcomeSheetProps {
  visible: boolean;
  stage: PairingFlowStage;
  busy: boolean;
  errorMessage: string | null;
  verifyDevice: EngineDevice | null;
  approvedPeerName: string;
  cancelledPeerName: string;
  selectedPeerLabel?: string;
  connectedPrimaryTitle?: string;
  connectedSecondaryTitle?: string;
  onConnectedPrimary?: () => void;
  onConnectedSecondary?: () => void;
  onApprove: (scope?: import('@/engine/types').ApprovalScope) => void;
  onReject: () => void;
  onBackToNearby: () => void;
  onClose: () => void;
}

/**
 * Compact non-input M3 bottom sheet for pairing approval and outcome stages
 * (connecting, verify, connected, cancelled, expired). Kept separate from the
 * fullScreen primary-input sheet in PairingFlowModal so no half-sheet contains
 * text inputs and outcomes stay concise without an empty full-screen void.
 */
export function PairingOutcomeSheet({
  visible,
  stage,
  busy,
  errorMessage,
  verifyDevice,
  approvedPeerName,
  cancelledPeerName,
  selectedPeerLabel,
  connectedPrimaryTitle,
  connectedSecondaryTitle,
  onConnectedPrimary,
  onConnectedSecondary,
  onApprove,
  onReject,
  onBackToNearby,
  onClose,
}: PairingOutcomeSheetProps) {
  const { theme } = useTheme();
  const c = theme.colors;
  const { t } = useTranslation(['settingsSync', 'common']);
  const pair = (key: string, opts?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, opts);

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
  const isOutcomeStage =
    stage === 'connecting' ||
    stage === 'waiting-remote' ||
    stage === 'connected' ||
    stage === 'cancelled' ||
    stage === 'expired';

  return (
    <AppBottomSheet visible={visible} onDismiss={busy ? () => {} : onClose}>
      <ScrollView
        keyboardShouldPersistTaps="handled"
        showsVerticalScrollIndicator={false}
        contentContainerStyle={[s.scrollContent, isOutcomeStage && s.outcomeScroll]}
      >
        {stage === 'connecting' ? (
          <View style={s.outcomeWrap}>
            <View style={[s.outcomeEmblem, { backgroundColor: c.accentContainer }]}>
              <ActivityIndicator size="small" color={c.onAccentContainer as string} />
            </View>
            <Text testID="devices-pairing-status" style={[s.outcomeTitle, { color: c.textPrimary }]}>
              {pair('connectingSimple')}
            </Text>
            <Text style={[s.outcomeBody, { color: c.textSecondary }]}>
              {selectedPeerLabel
                ? pair('connectingNearbyPeerBody', { label: selectedPeerLabel })
                : pair('connectingSimpleBody')}
            </Text>
          </View>
        ) : stage === 'waiting-remote' ? (
          <View style={s.outcomeWrap}>
            <View style={[s.outcomeEmblem, { backgroundColor: c.accentContainer }]}>
              <ActivityIndicator size="small" color={c.onAccentContainer as string} />
            </View>
            <Text style={[s.outcomeTitle, { color: c.textPrimary }]}>
              {pair('waitingRemoteHeadline', { name: approvedPeerName || pair('thisDevice') })}
            </Text>
            <Text style={[s.outcomeBody, { color: c.textSecondary }]}>
              {pair('waitingRemoteBody')}
            </Text>
            <View style={s.outcomeActions}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-approve-done"
                  title={t('common:action.close')}
                  variant="tonal"
                  size="large"
                  fullWidth
                  onPress={onClose}
                />
              </AppHost>
            </View>
          </View>
        ) : stage === 'connected' ? (
          <View style={s.outcomeWrap}>
            <View style={[s.outcomeEmblem, { backgroundColor: c.successContainer }]}>
              <Check size={28} color={c.success as string} />
            </View>
            <Text style={[s.outcomeTitle, { color: c.textPrimary }]}>
              {approvedPeerName
                ? pair('connectedHeadline', { name: approvedPeerName })
                : pair('connectedSheetTitle')}
            </Text>
            <Text style={[s.outcomeBody, { color: c.textSecondary }]}>
              {pair('connectedBody')}
            </Text>
            <View style={s.outcomeActions}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-approve-done"
                  title={connectedPrimaryTitle ?? t('common:action.done')}
                  variant="filled"
                  size="large"
                  fullWidth
                  onPress={onConnectedPrimary ?? onClose}
                />
              </AppHost>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  title={connectedSecondaryTitle ?? pair('addAnotherDevice')}
                  variant="tonal"
                  fullWidth
                  colors={{ containerColor: c.accentContainer, contentColor: c.onAccentContainer }}
                  onPress={onConnectedSecondary ?? onBackToNearby}
                />
              </AppHost>
            </View>
          </View>
        ) : (
          <View style={s.outcomeWrap}>
            <View
              style={[
                s.outcomeEmblem,
                {
                  backgroundColor:
                    stage === 'expired' ? c.warningContainer : c.errorContainer,
                },
              ]}
            >
              {stage === 'expired' ? (
                <Clock size={26} color={c.warning as string} />
              ) : (
                <X size={26} color={c.error as string} />
              )}
            </View>
            <Text testID="devices-outcome-title" style={[s.outcomeTitle, { color: c.textPrimary }]}>
              {pair(stage === 'expired' ? 'expiredTitle' : 'cancelledTitle')}
            </Text>
            <Text style={[s.outcomeBody, { color: c.textSecondary }]}>
              {stage === 'expired'
                ? pair('expiredBody')
                : pair('cancelledBody', { name: cancelledPeerName || pair('thisDevice') })}
            </Text>
            <View style={s.outcomeActions}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-outcome-primary"
                  title={pair(stage === 'expired' ? 'refreshTempLabel' : 'backToNearby')}
                  variant="filled"
                  size="large"
                  fullWidth
                  onPress={onBackToNearby}
                />
              </AppHost>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-outcome-close"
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
  );
}

const s = StyleSheet.create({
  scrollContent: {
    paddingHorizontal: 20,
    paddingBottom: 20,
    gap: 14,
  },
  outcomeScroll: {
    paddingTop: 6,
    paddingBottom: 18,
  },
  outcomeWrap: {
    alignItems: 'center',
    paddingHorizontal: 6,
    gap: 10,
  },
  outcomeEmblem: {
    width: 58,
    height: 58,
    borderRadius: 29,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 4,
  },
  outcomeTitle: {
    fontSize: 19,
    fontWeight: '700',
    textAlign: 'center',
  },
  outcomeBody: {
    fontSize: 13,
    lineHeight: 19,
    textAlign: 'center',
    maxWidth: 290,
  },
  outcomeActions: {
    width: '100%',
    gap: 8,
    marginTop: 10,
  },
});
