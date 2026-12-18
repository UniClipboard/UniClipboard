import { ActivityIndicator, ScrollView, StyleSheet, Text, View } from 'react-native';
import { Check, Clock, Laptop, X } from 'lucide-react-native';
import { useTranslation } from 'react-i18next';

import { AppBottomSheet, AppButton, AppHost } from '@/components/ui';
import type { EngineDevice } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import { FingerprintVerifyPanel } from './FingerprintVerifyPanel';
import { deviceApprovalKey, deviceDisplayName } from './pairingUtils';
import type { PairingFlowStage } from './usePairingFlow';

export interface PairingOutcomeSheetProps {
  visible: boolean;
  stage: PairingFlowStage;
  busy: boolean;
  errorMessage: string | null;
  verifyDevice: EngineDevice | null;
  approvedPeerName: string;
  cancelledPeerName: string;
  onApprove: () => void;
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

  const canReject = Boolean(verifyDevice?.lan_request_id || verifyDevice?.trust === 'pending');
  const isOutcomeStage =
    stage === 'connecting' ||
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
              {pair('connectingSimpleBody')}
            </Text>
          </View>
        ) : stage === 'verify' && verifyDevice ? (
          <>
            <View style={s.verifyHeader}>
              <View style={[s.verifyBadge, { backgroundColor: c.warningContainer }]}>
                <Laptop size={22} color={c.warning as string} />
              </View>
              <View style={s.flex1}>
                <Text style={[s.title, { color: c.textPrimary }]}>
                  {pair('approveSheetTitle')}
                </Text>
                <Text style={[s.subtitle, { color: c.textSecondary }]}>
                  {pair('incomingSubtitle')}
                </Text>
              </View>
            </View>

            <View style={[s.fpCard, { backgroundColor: c.surfaceMid }]}>
              <View style={s.peerRow}>
                <Text style={[s.peerName, { color: c.textPrimary }]} numberOfLines={1}>
                  {deviceDisplayName(verifyDevice)}
                </Text>
                <Text style={[s.peerId, { color: c.textSecondary }]} numberOfLines={1}>
                  {verifyDevice.id.slice(0, 12)}
                </Text>
              </View>
              <FingerprintVerifyPanel
                fingerprint={verifyDevice.fingerprint}
                snapshotKey={deviceApprovalKey(verifyDevice)}
                compactFixedHeight
                surfaceColor={c.surfaceLow}
              />
            </View>

            <View style={[s.scopeRowCard, { backgroundColor: c.surfaceMid }]}>
              <Text style={[s.scopeTitle, { color: c.textPrimary }]}>
                {pair(verifyDevice.lan_request_id ? 'scopeLanOnly' : 'scopeCrossOnly')}
              </Text>
              <Text style={[s.scopeSub, { color: c.textSecondary }]}>
                {pair(verifyDevice.lan_request_id ? 'scopeLanOnlyHint' : 'scopeCrossOnlyHint')}
              </Text>
            </View>

            {errorMessage ? (
              <View style={[s.errorBox, { backgroundColor: c.errorContainer }]}>
                <Text style={[s.errorText, { color: c.onErrorContainer }]}>{errorMessage}</Text>
              </View>
            ) : null}

            <View style={s.actions}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-approve-confirm"
                  title={pair(verifyDevice.lan_request_id ? 'allowLan' : 'approve')}
                  variant="filled"
                  size="large"
                  fullWidth
                  disabled={busy}
                  onPress={onApprove}
                />
              </AppHost>
              <View style={s.escapeRow}>
                {canReject ? (
                  <View style={s.flex1}>
                    <AppHost matchContents={{ vertical: true }}>
                      <AppButton
                        testID="devices-approve-reject"
                        title={pair('reject')}
                        variant="text"
                        fullWidth
                        colors={{ contentColor: c.error }}
                        disabled={busy}
                        onPress={onReject}
                      />
                    </AppHost>
                  </View>
                ) : null}
                <View style={s.flex1}>
                  <AppHost matchContents={{ vertical: true }}>
                    <AppButton
                      testID="devices-approve-cancel"
                      title={verifyDevice.lan_request_id ? t('common:action.close') : pair('later')}
                      variant="text"
                      fullWidth
                      disabled={busy}
                      onPress={onClose}
                    />
                  </AppHost>
                </View>
              </View>
            </View>
          </>
        ) : stage === 'connected' ? (
          <View style={s.outcomeWrap}>
            <View style={[s.outcomeEmblem, { backgroundColor: c.successContainer }]}>
              <Check size={28} color={c.success as string} />
            </View>
            <Text style={[s.outcomeTitle, { color: c.textPrimary }]}>
              {pair('connectedSheetTitle')}
            </Text>
            <Text style={[s.outcomeBody, { color: c.textSecondary }]}>
              {pair('connectedLanBody', { name: approvedPeerName })}
            </Text>
            <View style={s.outcomeActions}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-approve-done"
                  title={t('common:action.done')}
                  variant="filled"
                  size="large"
                  fullWidth
                  onPress={onClose}
                />
              </AppHost>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  title={pair('addAnotherDevice')}
                  variant="text"
                  fullWidth
                  onPress={onBackToNearby}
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
    width: 56,
    height: 56,
    borderRadius: 18,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 2,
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
    gap: 4,
    marginTop: 10,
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
  scopeRowCard: {
    borderRadius: 18,
    paddingHorizontal: 15,
    paddingVertical: 12,
  },
  scopeTitle: {
    fontSize: 15,
    fontWeight: '600',
  },
  scopeSub: {
    fontSize: 12.5,
    marginTop: 2,
  },
  actions: {
    gap: 8,
  },
  escapeRow: {
    flexDirection: 'row',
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
});
