import {
  ActivityIndicator,
  Image,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
} from 'react-native';
import { ArrowLeft, Copy, QrCode, RefreshCw, X } from 'lucide-react-native';
import { useTranslation } from 'react-i18next';

import { AppBottomSheet } from '@/components/ui';
import type { PairingCode, SensitiveTicket } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import { NearbyPairingSection } from './NearbyPairingSection';
import {
  formatPairingCodeDisplay,
  type NearbyPairingPeer,
  type NearbyPairingStatus,
} from './pairingUtils';
import type { PairingFlowTab } from './usePairingFlow';

export interface PairingNearbySheetProps {
  visible: boolean;
  tab: 'nearby' | 'show';
  busy: boolean;
  creatingCode: boolean;
  codeError: string | null;
  pairingCode: PairingCode | null;
  countdown: string;
  localTempLabel: string;
  nearbyCountdown: string;
  nearbyPeers: readonly NearbyPairingPeer[];
  nearbyStatus: NearbyPairingStatus;
  ticket: SensitiveTicket | null;
  exportingTicket: boolean;
  onSelectTab: (tab: PairingFlowTab) => void;
  onConnectNearby: (peer: NearbyPairingPeer) => void;
  onRefreshNearby: () => void;
  onGrantNearbyPermission: () => void;
  onSwitchToScan?: () => void;
  onRegenerateCode: () => void;
  onCopyCode: () => void;
  onExportTicket: () => void;
  onClearTicket?: () => void;
  onCopyTicket: () => void;
  onClose: () => void;
}

/**
 * Material 3 Expressive Modal Bottom Sheet for non-input Add Device views
 * ("nearby" LAN discovery and "show" local pairing code / offline QR).
 * Keeps keyboard-entry ("enter") in the fullScreen PairingFlowModal sheet so
 * there is no half-sheet-to-fullscreen jump when typing.
 */
export function PairingNearbySheet({
  visible,
  tab,
  busy,
  creatingCode,
  codeError,
  pairingCode,
  countdown,
  localTempLabel,
  nearbyCountdown,
  nearbyPeers,
  nearbyStatus,
  ticket,
  exportingTicket,
  onSelectTab,
  onConnectNearby,
  onRefreshNearby,
  onGrantNearbyPermission,
  onSwitchToScan,
  onRegenerateCode,
  onCopyCode,
  onExportTicket,
  onClearTicket,
  onCopyTicket,
  onClose,
}: PairingNearbySheetProps) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const c = theme.colors;
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);

  const isShowTab = tab === 'show';
  const title = isShowTab ? pair('showMyCodeRow') : pair('addDeviceTitle');

  return (
    <AppBottomSheet visible={visible} onDismiss={busy ? () => {} : onClose}>
      <View style={s.navbar}>
        {isShowTab ? (
          <Pressable
            testID="devices-pairing-back"
            accessibilityRole="button"
            accessibilityLabel={t('common:action.back')}
            disabled={busy}
            onPress={() => onSelectTab('nearby')}
            hitSlop={8}
            style={({ pressed }) => [
              s.iconBtn,
              s.backBtnOffset,
              pressed && { opacity: 0.6 },
              busy && s.disabled,
            ]}
          >
            <ArrowLeft size={21} color={c.textPrimary as string} />
          </Pressable>
        ) : null}
        <Text style={[s.title, { color: c.textPrimary }]} numberOfLines={1}>
          {title}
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
        {tab === 'nearby' ? (
          <>
            <Text style={[s.leadHint, { color: c.textSecondary }]}>
              {pair('addDeviceLeadHint')}
            </Text>
            <NearbyPairingSection
              segmented
              surface="sheet"
              testIDPrefix="devices"
              localTempLabel={localTempLabel}
              nearbyCountdown={nearbyCountdown}
              nearbyPeers={nearbyPeers}
              nearbyStatus={nearbyStatus}
              busy={busy}
              onConnectNearby={onConnectNearby}
              onRefreshNearby={onRefreshNearby}
              onGrantNearbyPermission={onGrantNearbyPermission}
              onPressScan={onSwitchToScan}
              onPressEnterCode={() => onSelectTab('enter')}
              onPressShowMyCode={() => onSelectTab('show')}
            />
          </>
        ) : (
          <>
            <View style={[s.myCodeBox, { backgroundColor: c.surfaceHigh }]}>
              <Text style={[s.myCodeLabel, { color: c.textSecondary }]}>
                {pair('myCodeCardLabel')}
              </Text>
              {creatingCode && !pairingCode ? (
                <ActivityIndicator size="large" color={c.accent} style={s.codeSpinner} />
              ) : pairingCode ? (
                <>
                  <Text
                    testID="devices-my-code-value"
                    selectable
                    style={[s.myCodeDigits, { color: c.textPrimary }]}
                  >
                    {formatPairingCodeDisplay(pairingCode.code)}
                  </Text>
                  {countdown ? (
                    <Text style={[s.myCodeCountdown, { color: c.textSecondary }]}>
                      {pair('codeExpiresIn', { time: countdown })}
                    </Text>
                  ) : null}
                  <View style={s.pillActionRow}>
                    <Pressable
                      testID="devices-copy-code"
                      onPress={onCopyCode}
                      style={({ pressed }) => [
                        s.smallPillBtn,
                        { backgroundColor: c.accentContainer },
                        pressed && s.pressedScale,
                      ]}
                    >
                      <Copy size={13} color={c.onAccentContainer as string} />
                      <Text style={[s.smallPillText, { color: c.onAccentContainer }]}>
                        {pair('copyCode')}
                      </Text>
                    </Pressable>
                    <Pressable
                      testID="devices-create-code"
                      onPress={onRegenerateCode}
                      style={({ pressed }) => [
                        s.smallPillBtn,
                        { backgroundColor: c.surfaceHighest },
                        pressed && s.pressedScale,
                      ]}
                    >
                      <RefreshCw size={13} color={c.textPrimary as string} />
                      <Text style={[s.smallPillText, { color: c.textPrimary }]}>
                        {pair('regenerateCode')}
                      </Text>
                    </Pressable>
                  </View>
                </>
              ) : (
                <>
                  <Text style={[s.centerHint, { color: c.textSecondary }]}>
                    {codeError || pair('codeInstructions')}
                  </Text>
                  <Pressable
                    testID="devices-create-code"
                    onPress={onRegenerateCode}
                    style={({ pressed }) => [
                      s.smallPillBtn,
                      { backgroundColor: c.accent },
                      pressed && s.pressedScale,
                    ]}
                  >
                    <Text style={[s.smallPillText, { color: c.onAccent }]}>
                      {pair('generateCode')}
                    </Text>
                  </Pressable>
                </>
              )}
            </View>

            <Text style={[s.codeFootnote, { color: c.textSecondary }]}>
              {pair('myCodeAutoPopupHint')}
            </Text>

            <View style={s.offlineBlock}>
              <Text style={[s.sectionLabel, { color: c.accent }]}>
                {pair('offlineSectionTitle')}
              </Text>
              <View style={[s.offlineCard, { backgroundColor: c.surfaceHigh }]}>
                <Text style={[s.offlineHint, { color: c.textSecondary }]}>
                  {pair('offlineSectionHelp')}
                </Text>
                {ticket ? (
                  <>
                    {ticket.qr_png ? (
                      <View style={s.qrBox}>
                        <Image
                          testID="devices-pairing-qr"
                          accessibilityLabel={pair('ticketTitle')}
                          source={{ uri: `data:image/png;base64,${ticket.qr_png}` }}
                          style={s.qrImage}
                        />
                      </View>
                    ) : null}
                    <View style={s.qrActionRow}>
                      <Pressable
                        testID="devices-copy-ticket"
                        onPress={onCopyTicket}
                        style={({ pressed }) => [
                          s.qrPrimaryBtn,
                          { backgroundColor: c.accentContainer },
                          pressed && s.pressedScale,
                        ]}
                      >
                        <Copy size={13} color={c.onAccentContainer as string} />
                        <Text style={[s.smallPillText, { color: c.onAccentContainer }]}>
                          {pair('copyTicket')}
                        </Text>
                      </Pressable>
                      {onClearTicket ? (
                        <Pressable
                          testID="devices-hide-qr"
                          onPress={onClearTicket}
                          style={({ pressed }) => [
                            s.qrSecondaryBtn,
                            { backgroundColor: c.surfaceHighest },
                            pressed && s.pressedScale,
                          ]}
                        >
                          <Text style={[s.smallPillText, { color: c.textPrimary }]}>
                            {pair('collapseQr')}
                          </Text>
                        </Pressable>
                      ) : null}
                    </View>
                  </>
                ) : (
                  <Pressable
                    testID="devices-export-ticket"
                    disabled={exportingTicket}
                    onPress={onExportTicket}
                    style={({ pressed }) => [
                      s.showQrBtn,
                      { backgroundColor: c.surfaceHighest },
                      exportingTicket && s.disabled,
                      pressed && !exportingTicket && s.pressedScale,
                    ]}
                  >
                    <QrCode size={16} color={c.textPrimary as string} />
                    <Text style={[s.smallPillText, { color: c.textPrimary }]}>
                      {exportingTicket ? pair('preparingQR') : pair('showOfflineQR')}
                    </Text>
                  </Pressable>
                )}
              </View>
            </View>
          </>
        )}
      </ScrollView>
    </AppBottomSheet>
  );
}

const s = StyleSheet.create({
  navbar: {
    height: 52,
    paddingLeft: 18,
    paddingRight: 12,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  backBtnOffset: {
    marginLeft: -6,
  },
  title: {
    flex: 1,
    fontSize: 20,
    fontWeight: '700',
    letterSpacing: -0.2,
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
  scrollContent: {
    paddingHorizontal: 18,
    paddingTop: 2,
    paddingBottom: 14,
  },
  leadHint: {
    fontSize: 13,
    lineHeight: 18,
    paddingHorizontal: 4,
    paddingBottom: 14,
  },

  myCodeBox: {
    marginTop: 2,
    paddingHorizontal: 16,
    paddingVertical: 20,
    borderRadius: 22,
    alignItems: 'center',
    gap: 8,
  },
  myCodeLabel: {
    fontSize: 12,
    fontWeight: '600',
  },
  codeSpinner: {
    marginVertical: 12,
  },
  myCodeDigits: {
    fontSize: 32,
    fontWeight: '800',
    letterSpacing: 4,
    fontVariant: ['tabular-nums'],
  },
  myCodeCountdown: {
    fontSize: 12.5,
    fontVariant: ['tabular-nums'],
  },
  pillActionRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    marginTop: 4,
  },
  smallPillBtn: {
    height: 34,
    paddingHorizontal: 14,
    borderRadius: 999,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
  },
  smallPillText: {
    fontSize: 12.5,
    fontWeight: '600',
  },
  centerHint: {
    fontSize: 13,
    lineHeight: 18,
    textAlign: 'center',
  },
  codeFootnote: {
    fontSize: 12,
    lineHeight: 17,
    textAlign: 'center',
    paddingTop: 7,
    paddingHorizontal: 6,
  },

  offlineBlock: {
    marginTop: 18,
    gap: 8,
  },
  sectionLabel: {
    fontSize: 13,
    fontWeight: '600',
    paddingHorizontal: 4,
  },
  offlineCard: {
    borderRadius: 24,
    padding: 16,
    gap: 10,
  },
  offlineHint: {
    fontSize: 12.5,
    lineHeight: 18,
  },
  qrBox: {
    width: 156,
    height: 156,
    borderRadius: 16,
    backgroundColor: '#FFFFFF',
    padding: 12,
    alignItems: 'center',
    justifyContent: 'center',
    alignSelf: 'center',
    marginTop: 6,
    marginBottom: 4,
  },
  qrImage: {
    width: 132,
    height: 132,
  },
  qrActionRow: {
    flexDirection: 'row',
    gap: 8,
  },
  qrPrimaryBtn: {
    flex: 1,
    height: 40,
    borderRadius: 999,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 5,
  },
  qrSecondaryBtn: {
    height: 40,
    paddingHorizontal: 16,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
  },
  showQrBtn: {
    height: 42,
    borderRadius: 999,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 6,
  },
  pressedScale: {
    transform: [{ scale: 0.96 }],
    opacity: 0.88,
  },
});
