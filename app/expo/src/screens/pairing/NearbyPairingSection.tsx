import { useEffect, useRef } from 'react';
import {
  Animated,
  Easing,
  Pressable,
  StyleSheet,
  Text,
  View,
  type ColorValue,
  type ViewStyle,
} from 'react-native';
import {
  AlertTriangle,
  ChevronRight,
  Clock,
  Hash,
  Lock,
  QrCode,
  Radio,
  RefreshCw,
  ScanLine,
  Smartphone,
  WifiOff,
} from 'lucide-react-native';
import { useTranslation } from 'react-i18next';

import { useTheme } from '@/hooks/useTheme';
import { NEARBY_PLATFORM_COPY } from './nearbyPermission';
import {
  hasDuplicateNearbyLabels,
  type NearbyPairingPeer,
  type NearbyPairingStatus,
} from './pairingUtils';

export interface NearbyPairingSectionProps {
  /** Whether to render Material 3 Expressive segmented cards (Android) vs iOS Inset Grouped card. */
  segmented: boolean;
  /** Visual surface context: full-screen onboarding page vs bottom sheet. */
  surface: 'onboarding' | 'sheet';
  localTempLabel: string;
  nearbyCountdown: string;
  nearbyPeers: readonly NearbyPairingPeer[];
  nearbyStatus: NearbyPairingStatus;
  busy?: boolean;
  showMyCodeExpanded?: boolean;
  testIDPrefix?: 'devices' | 'onboarding';
  onConnectNearby: (peer: NearbyPairingPeer) => void;
  onRefreshNearby: () => void;
  onGrantNearbyPermission: () => void;
  onPressScan?: () => void;
  onPressEnterCode: () => void;
  onPressShowMyCode: () => void;
  /** Optional inline content rendered right below the methods list (e.g. expanded pairing code card in onboarding). */
  afterMethods?: React.ReactNode;
}

function PulseDot({ color, animate }: { color: ColorValue; animate: boolean }) {
  const pulse = useRef(new Animated.Value(0)).current;

  useEffect(() => {
    if (!animate) {
      pulse.setValue(0);
      return;
    }
    const loop = Animated.loop(
      Animated.timing(pulse, {
        toValue: 1,
        duration: 1800,
        easing: Easing.out(Easing.ease),
        useNativeDriver: true,
      }),
    );
    loop.start();
    return () => loop.stop();
  }, [animate, pulse]);

  const ringScale = pulse.interpolate({ inputRange: [0, 1], outputRange: [0.8, 2.3] });
  const ringOpacity = pulse.interpolate({ inputRange: [0, 1], outputRange: [0.55, 0] });

  return (
    <View style={s.pulseWrap}>
      {animate ? (
        <Animated.View
          style={[
            s.pulseRing,
            {
              backgroundColor: color,
              opacity: ringOpacity,
              transform: [{ scale: ringScale }],
            },
          ]}
        />
      ) : null}
      <View style={[s.pulseDot, { backgroundColor: color }]} />
    </View>
  );
}

function RadarEmblem({
  bg,
  fg,
  scanning,
}: {
  bg: ColorValue;
  fg: ColorValue;
  scanning: boolean;
}) {
  const ring1 = useRef(new Animated.Value(0)).current;
  const ring2 = useRef(new Animated.Value(0)).current;

  useEffect(() => {
    if (!scanning) {
      ring1.setValue(0);
      ring2.setValue(0);
      return;
    }
    const anim1 = Animated.loop(
      Animated.timing(ring1, {
        toValue: 1,
        duration: 2200,
        easing: Easing.out(Easing.ease),
        useNativeDriver: true,
      }),
    );
    let anim2: Animated.CompositeAnimation | null = null;
    const delayTimer = setTimeout(() => {
      anim2 = Animated.loop(
        Animated.timing(ring2, {
          toValue: 1,
          duration: 2200,
          easing: Easing.out(Easing.ease),
          useNativeDriver: true,
        }),
      );
      anim2.start();
    }, 1100);
    anim1.start();
    return () => {
      clearTimeout(delayTimer);
      anim1.stop();
      anim2?.stop();
    };
  }, [scanning, ring1, ring2]);

  const styleFor = (val: Animated.Value) => ({
    borderColor: fg,
    opacity: val.interpolate({ inputRange: [0, 1], outputRange: [0.55, 0] }),
    transform: [{ scale: val.interpolate({ inputRange: [0, 1], outputRange: [0.65, 1.65] }) }],
  });

  return (
    <View style={[s.radarEmblem, { backgroundColor: bg }]}>
      {scanning ? (
        <>
          <Animated.View pointerEvents="none" style={[s.radarRing, styleFor(ring1)]} />
          <Animated.View pointerEvents="none" style={[s.radarRing, styleFor(ring2)]} />
        </>
      ) : null}
      <Radio size={18} color={fg as string} />
    </View>
  );
}

function segCorners(index: number, total: number): ViewStyle {
  const isFirst = index === 0;
  const isLast = index === total - 1;
  return {
    borderTopLeftRadius: isFirst ? 24 : 6,
    borderTopRightRadius: isFirst ? 24 : 6,
    borderBottomLeftRadius: isLast ? 24 : 6,
    borderBottomRightRadius: isLast ? 24 : 6,
  };
}

/**
 * Unified Nearby Discovery + Local Identity + Other Methods block shared by
 * Onboarding Step 1/2 (iOS & Android) and the Android M3 Add Device Modal Sheet.
 */
export function NearbyPairingSection({
  segmented,
  surface,
  localTempLabel,
  nearbyCountdown,
  nearbyPeers,
  nearbyStatus,
  busy = false,
  showMyCodeExpanded = false,
  testIDPrefix = 'devices',
  onConnectNearby,
  onRefreshNearby,
  onGrantNearbyPermission,
  onPressScan,
  onPressEnterCode,
  onPressShowMyCode,
  afterMethods,
}: NearbyPairingSectionProps) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const c = theme.colors;
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);

  const isSheet = surface === 'sheet';
  const isDenied =
    !NEARBY_PLATFORM_COPY.treatDeniedAsUnavailable && nearbyStatus === 'denied';
  const isExpired = nearbyStatus === 'expired' || nearbyStatus === 'closed';
  const isUnavailable =
    nearbyStatus === 'failed' ||
    (NEARBY_PLATFORM_COPY.treatDeniedAsUnavailable && nearbyStatus === 'denied');
  const isDup =
    !isDenied &&
    !isExpired &&
    !isUnavailable &&
    (nearbyStatus === 'duplicate' || hasDuplicateNearbyLabels(nearbyPeers));
  const showSelf = !isDenied && !isExpired && !isUnavailable;

  // Surface colors matching the mockup tokens in both Light & Dark themes
  const iosCardBg = c.surfaceLow;
  const m3SegBg = isSheet ? c.surfaceHigh : c.surfaceMid;
  const m3SelfBg = isSheet ? c.surfaceHighest : c.surfaceHigh;
  const m3MethodIconBg = isSheet ? c.surfaceLow : c.surfaceHighest;
  const chipBg = segmented ? c.surfaceHigh : c.fillTertiary;
  const refreshBg = segmented ? (isSheet ? c.surfaceHigh : c.surfaceHighest) : c.fillTertiary;

  const idPrefix = testIDPrefix === 'onboarding' ? 'onboarding' : 'devices';

  // Live Status Chip in section header
  const renderStatusChip = () => {
    if (isDenied) {
      return (
        <View style={[s.liveChip, { backgroundColor: c.warningContainer }]}>
          <Text style={[s.liveChipText, { color: c.onWarningContainer }]}>
            {pair('nearbyStatusChipDenied')}
          </Text>
        </View>
      );
    }
    if (isExpired) {
      return (
        <View style={[s.liveChip, { backgroundColor: c.warningContainer }]}>
          <Text style={[s.liveChipText, { color: c.onWarningContainer }]}>
            {pair('nearbyStatusChipExpired')}
          </Text>
        </View>
      );
    }
    if (isUnavailable) {
      return (
        <View style={[s.liveChip, { backgroundColor: chipBg }]}>
          <Text style={[s.liveChipText, { color: c.textSecondary }]}>
            {pair('nearbyStatusChipUnavailable')}
          </Text>
        </View>
      );
    }
    const label = nearbyPeers.length > 0 ? pair('nearbySameLan') : pair('nearbyStatusChipScanning');
    return (
      <View style={[s.liveChip, { backgroundColor: chipBg }]}>
        <PulseDot color={c.success} animate={nearbyPeers.length === 0} />
        <Text style={[s.liveChipText, { color: c.textSecondary }]}>
          {nearbyCountdown ? `${label} · ${nearbyCountdown}` : label}
        </Text>
      </View>
    );
  };

  // Nearby state box (denied / expired / unavailable / scanning)
  const renderStateBox = () => {
    if (isDenied) {
      return (
        <View style={s.stateBox}>
          <View
            style={[
              s.stateEmblem,
              segmented && s.stateEmblemRound,
              { backgroundColor: segmented ? c.warningContainer : c.warning },
            ]}
          >
            <Lock size={18} color={segmented ? (c.warning as string) : '#FFFFFF'} />
          </View>
          <Text style={[s.stateTitle, { color: c.textPrimary }]}>{pair('nearbyDeniedTitle')}</Text>
          <Text style={[s.stateDesc, { color: c.textSecondary }]}>
            {pair(NEARBY_PLATFORM_COPY.deniedHintKey)}
          </Text>
          <Pressable
            testID={`${idPrefix}-nearby-grant`}
            onPress={onGrantNearbyPermission}
            style={({ pressed }) => [
              s.stateCta,
              { backgroundColor: c.accent },
              pressed && s.pressedScale,
            ]}
          >
            <Text style={[s.stateCtaText, { color: c.onAccent }]}>
              {pair(NEARBY_PLATFORM_COPY.deniedActionKey)}
            </Text>
          </Pressable>
        </View>
      );
    }

    if (isExpired) {
      return (
        <View style={s.stateBox}>
          <View
            style={[
              s.stateEmblem,
              segmented && s.stateEmblemRound,
              { backgroundColor: c.warningContainer },
            ]}
          >
            <Clock size={18} color={c.warning as string} />
          </View>
          <Text style={[s.stateTitle, { color: c.textPrimary }]}>{pair('nearbyExpiredTitle')}</Text>
          <Text style={[s.stateDesc, { color: c.textSecondary }]}>{pair('nearbyExpiredBody')}</Text>
          <Pressable
            testID={`${idPrefix}-nearby-refresh-expired`}
            onPress={onRefreshNearby}
            style={({ pressed }) => [
              s.stateCta,
              { backgroundColor: c.accent },
              pressed && s.pressedScale,
            ]}
          >
            <RefreshCw size={14} color={c.onAccent as string} />
            <Text style={[s.stateCtaText, { color: c.onAccent }]}>
              {pair('nearbyRefreshAndContinue')}
            </Text>
          </Pressable>
        </View>
      );
    }

    if (isUnavailable) {
      return (
        <View style={s.stateBox}>
          <View
            style={[
              s.stateEmblem,
              segmented && s.stateEmblemRound,
              { backgroundColor: segmented ? c.surfaceHighest : c.fillTertiary },
            ]}
          >
            <WifiOff size={18} color={c.textSecondary as string} />
          </View>
          <Text style={[s.stateTitle, { color: c.textPrimary }]}>{pair('nearbyUnavailable')}</Text>
          <Text style={[s.stateDesc, { color: c.textSecondary }]}>
            {pair(NEARBY_PLATFORM_COPY.unavailableHintKey)}
          </Text>
          <View style={s.stateActions}>
            <Pressable
              testID={
                NEARBY_PLATFORM_COPY.treatDeniedAsUnavailable
                  ? `${idPrefix}-nearby-refresh`
                  : `${idPrefix}-nearby-retry`
              }
              onPress={onRefreshNearby}
              style={({ pressed }) => [
                s.stateCta,
                { backgroundColor: c.accent },
                pressed && s.pressedScale,
              ]}
            >
              <RefreshCw size={14} color={c.onAccent as string} />
              <Text style={[s.stateCtaText, { color: c.onAccent }]}>
                {NEARBY_PLATFORM_COPY.treatDeniedAsUnavailable
                  ? t('common:action.refresh')
                  : t('common:action.retry')}
              </Text>
            </Pressable>
            {NEARBY_PLATFORM_COPY.treatDeniedAsUnavailable ? (
              <Pressable
                testID={`${idPrefix}-nearby-grant`}
                onPress={onGrantNearbyPermission}
                style={({ pressed }) => [
                  s.stateSecondaryCta,
                  pressed && s.pressedScale,
                ]}
              >
                <Text style={[s.stateCtaText, { color: c.accent }]}>
                  {t('settingsPermissions:action.openSettings')}
                </Text>
              </Pressable>
            ) : null}
          </View>
        </View>
      );
    }

    return (
      <View style={s.stateBox}>
        <RadarEmblem
          bg={segmented ? c.accentContainer : c.fillTertiary}
          fg={segmented ? c.onAccentContainer : c.textPrimary}
          scanning
        />
        <Text style={[s.stateTitle, { color: c.textPrimary }]}>{pair('nearbyScanning')}</Text>
        <Text style={[s.stateDesc, { color: c.textSecondary }]}>{pair('nearbyScanningHint')}</Text>
      </View>
    );
  };

  // Peer row renderer
  const renderPeerRow = (peer: NearbyPairingPeer, idx: number) => (
    <View
      key={peer.handle}
      style={[
        segmented ? s.m3PeerRow : s.iosPeerRow,
        !segmented && idx > 0 && s.iosRowWithDivider,
      ]}
    >
      {!segmented && idx > 0 ? (
        <View style={[s.iosInsetDivider, { backgroundColor: c.separator }]} />
      ) : null}
      <View
        style={[
          segmented ? s.m3CircleIcon : s.iosTile,
          {
            backgroundColor: isDup
              ? segmented
                ? c.warningContainer
                : c.warning
              : segmented
                ? c.accentContainer
                : c.fillTertiary,
          },
        ]}
      >
        <Radio
          size={18}
          color={
            (isDup
              ? segmented
                ? c.warning
                : '#FFFFFF'
              : segmented
                ? c.onAccentContainer
                : c.textPrimary) as string
          }
        />
      </View>
      <View style={s.rowMeta}>
        <Text style={[s.rowTitle, { color: c.textPrimary }]} numberOfLines={1}>
          {`${pair('nearbyTitle')} · ${peer.label}`}
        </Text>
        <Text
          style={[
            s.rowSub,
            { color: isDup ? c.warning : c.textSecondary },
            isDup && s.rowSubWarn,
          ]}
          numberOfLines={1}
        >
          {isDup ? pair('nearbyDuplicateRow') : pair('nearbySameLan')}
        </Text>
      </View>
      <Pressable
        testID={`${idPrefix}-nearby-connect-${peer.label}`}
        disabled={isDup || busy}
        onPress={() => onConnectNearby(peer)}
        style={({ pressed }) => [
          segmented ? s.m3ConnectBtn : s.iosConnectBtn,
          { backgroundColor: c.accent },
          (isDup || busy) && (segmented ? s.m3ConnectDisabled : s.iosConnectDisabled),
          pressed && !isDup && !busy && s.pressedScale,
        ]}
      >
        <Text style={[s.connectBtnText, { color: c.onAccent }]}>{pair('connectShort')}</Text>
      </Pressable>
    </View>
  );

  // Integrated local identity strip
  const renderSelfStrip = () => (
    <View
      style={[
        segmented ? s.m3SelfRow : s.iosSelfStrip,
        !segmented && {
          backgroundColor: c.fillQuaternary,
          borderTopWidth: StyleSheet.hairlineWidth,
          borderTopColor: c.separator,
        },
      ]}
    >
      <View style={s.rowMeta}>
        <Text
          style={[segmented ? s.m3SelfTitle : s.iosSelfTitle, { color: c.textPrimary }]}
          numberOfLines={1}
        >
          {pair('localLabelTitle')}
        </Text>
        <Text style={[s.rowSub, { color: c.textSecondary }]} numberOfLines={1}>
          {pair('localLabelHint')}
        </Text>
      </View>
      <Text
        testID={`${idPrefix}-local-temp-label`}
        style={[s.selfDigits, { color: segmented ? c.accent : c.textPrimary }]}
      >
        {localTempLabel}
      </Text>
      <Pressable
        testID={`${idPrefix}-nearby-refresh`}
        accessibilityRole="button"
        accessibilityLabel={pair('refreshTempLabel')}
        onPress={onRefreshNearby}
        hitSlop={8}
        style={({ pressed }) => [
          s.refreshBtn,
          { backgroundColor: refreshBg },
          pressed && s.pressedScale,
        ]}
      >
        <RefreshCw size={14} color={c.textSecondary as string} />
      </Pressable>
    </View>
  );

  // Build nearby card / segmented group
  const renderNearbyCard = () => {
    if (!segmented) {
      return (
        <View
          style={[
            s.iosCard,
            { backgroundColor: iosCardBg, borderColor: c.separator },
          ]}
        >
          {isDenied || isExpired || isUnavailable || nearbyPeers.length === 0 ? (
            renderStateBox()
          ) : (
            <View style={s.iosNearbyBody}>
              {nearbyPeers.map((peer, idx) => renderPeerRow(peer, idx))}
            </View>
          )}
          {showSelf ? renderSelfStrip() : null}
        </View>
      );
    }

    const segments: Array<{ key: string; isSelf?: boolean; node: React.ReactNode }> = [];
    if (isDenied || isExpired || isUnavailable || nearbyPeers.length === 0) {
      segments.push({ key: 'state', node: renderStateBox() });
    } else {
      nearbyPeers.forEach((peer, idx) => {
        segments.push({ key: peer.handle, node: renderPeerRow(peer, idx) });
      });
    }
    if (showSelf) {
      segments.push({ key: 'self', isSelf: true, node: renderSelfStrip() });
    }

    return (
      <View style={s.m3SegGroup}>
        {segments.map((seg, idx) => (
          <View
            key={seg.key}
            style={[
              s.m3SegItem,
              segCorners(idx, segments.length),
              { backgroundColor: seg.isSelf ? m3SelfBg : m3SegBg },
            ]}
          >
            {seg.node}
          </View>
        ))}
      </View>
    );
  };

  // Methods list
  const methods: Array<{
    key: string;
    testID: string;
    iosTileColor: string;
    icon: React.ReactNode;
    title: string;
    subtitle: string;
    onPress: () => void;
    disabled?: boolean;
  }> = [];

  if (onPressScan) {
    methods.push({
      key: 'scan',
      testID: testIDPrefix === 'onboarding' ? 'onboarding-pair-scan' : 'devices-other-scan',
      iosTileColor: '#007AFF',
      icon: <ScanLine size={17} color={segmented ? (c.textSecondary as string) : '#FFFFFF'} />,
      title: pair('scanQrRowTitle'),
      subtitle: pair('scanQrRowSub'),
      onPress: onPressScan,
      disabled: busy,
    });
  }

  methods.push(
    {
      key: 'enter',
      testID: testIDPrefix === 'onboarding' ? 'onboarding-pair-code' : 'devices-other-enter',
      iosTileColor: '#5856D6',
      icon: <Hash size={17} color={segmented ? (c.textSecondary as string) : '#FFFFFF'} />,
      title: pair('enterCodeRowTitle'),
      subtitle: pair('enterCodeRowSub'),
      onPress: onPressEnterCode,
    },
    {
      key: 'show',
      testID: testIDPrefix === 'onboarding' ? 'onboarding-pair-my-code' : 'devices-other-show',
      iosTileColor: '#34C759',
      icon: isSheet ? (
        <QrCode size={17} color={segmented ? (c.textSecondary as string) : '#FFFFFF'} />
      ) : (
        <Smartphone size={17} color={segmented ? (c.textSecondary as string) : '#FFFFFF'} />
      ),
      title: isSheet ? pair('showMyCodeRow') : t('onboarding:guide.pair.myCodeRowTitle'),
      subtitle: isSheet
        ? pair('showMyCodeRowSub')
        : showMyCodeExpanded
          ? t('onboarding:guide.pair.myCodeHide')
          : t('onboarding:guide.pair.myCodeRowSub'),
      onPress: onPressShowMyCode,
      disabled: !isSheet && busy,
    },
  );

  return (
    <View>
      <View style={s.secHead}>
        <Text
          style={[
            s.secLabel,
            { color: segmented ? c.accent : c.textSecondary },
          ]}
        >
          {pair('nearbyTitle')}
        </Text>
        {renderStatusChip()}
      </View>

      {renderNearbyCard()}

      {isDup ? (
        <View
          style={[
            s.dupBanner,
            {
              backgroundColor: c.warningContainer,
              borderRadius: segmented ? 16 : 14,
            },
          ]}
        >
          <AlertTriangle size={16} color={c.onWarningContainer as string} />
          <Text style={[s.dupBannerText, { color: c.onWarningContainer }]}>
            {pair(NEARBY_PLATFORM_COPY.duplicateBannerKey)}
          </Text>
          <Pressable
            testID={`${idPrefix}-nearby-dup-refresh`}
            onPress={onRefreshNearby}
            style={({ pressed }) => [
              s.dupRefreshBtn,
              { backgroundColor: c.warningContainerBorder },
              pressed && { opacity: 0.72 },
            ]}
          >
            <Text style={[s.dupRefreshText, { color: c.onWarningContainer }]}>
              {pair('nearbyRefreshShort')}
            </Text>
          </Pressable>
        </View>
      ) : null}

      <View style={s.methodsBlock}>
        <View style={s.secHead}>
          <Text
            style={[
              s.secLabel,
              { color: segmented ? c.accent : c.textSecondary },
            ]}
          >
            {pair('otherMethodsHeading')}
          </Text>
        </View>

        {!segmented ? (
          <View
            style={[
              s.iosCard,
              { backgroundColor: iosCardBg, borderColor: c.separator },
            ]}
          >
            {methods.map((m, idx) => (
              <Pressable
                key={m.key}
                testID={m.testID}
                disabled={m.disabled}
                onPress={m.onPress}
                style={({ pressed }) => [
                  s.iosMethodRow,
                  pressed && { backgroundColor: c.fillQuaternary },
                ]}
              >
                {idx > 0 ? (
                  <View style={[s.iosInsetDivider, { backgroundColor: c.separator }]} />
                ) : null}
                <View style={[s.iosTile, { backgroundColor: m.iosTileColor }]}>{m.icon}</View>
                <View style={s.rowMeta}>
                  <Text style={[s.rowTitle, { color: c.textPrimary }]} numberOfLines={1}>
                    {m.title}
                  </Text>
                  <Text style={[s.rowSub, { color: c.textSecondary }]} numberOfLines={1}>
                    {m.subtitle}
                  </Text>
                </View>
                <ChevronRight size={16} color={c.textTertiary as string} />
              </Pressable>
            ))}
          </View>
        ) : (
          <View style={s.m3SegGroup}>
            {methods.map((m, idx) => (
              <View
                key={m.key}
                style={[
                  s.m3SegItem,
                  segCorners(idx, methods.length),
                  { backgroundColor: m3SegBg },
                ]}
              >
                <Pressable
                  testID={m.testID}
                  disabled={m.disabled}
                  onPress={m.onPress}
                  style={({ pressed }) => [
                    s.m3MethodRow,
                    pressed && { opacity: 0.72 },
                  ]}
                >
                  <View style={[s.m3CircleIcon, { backgroundColor: m3MethodIconBg }]}>
                    {m.icon}
                  </View>
                  <View style={s.rowMeta}>
                    <Text style={[s.rowTitle, { color: c.textPrimary }]} numberOfLines={1}>
                      {m.title}
                    </Text>
                    <Text style={[s.rowSub, { color: c.textSecondary }]} numberOfLines={1}>
                      {m.subtitle}
                    </Text>
                  </View>
                  <ChevronRight size={16} color={c.textTertiary as string} />
                </Pressable>
              </View>
            ))}
          </View>
        )}

        {afterMethods}
      </View>
    </View>
  );
}

const s = StyleSheet.create({
  secHead: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 4,
    paddingBottom: 8,
    gap: 8,
  },
  secLabel: {
    fontSize: 13,
    fontWeight: '600',
    letterSpacing: 0.1,
  },
  liveChip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
    paddingHorizontal: 8,
    paddingVertical: 2.5,
    borderRadius: 999,
  },
  liveChipText: {
    fontSize: 11.5,
    fontWeight: '600',
    fontVariant: ['tabular-nums'],
  },
  pulseWrap: {
    width: 10,
    height: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  pulseDot: {
    width: 6.5,
    height: 6.5,
    borderRadius: 3.25,
  },
  pulseRing: {
    position: 'absolute',
    width: 6.5,
    height: 6.5,
    borderRadius: 3.25,
  },

  iosCard: {
    borderRadius: 20,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  iosNearbyBody: {
    paddingVertical: 2,
  },
  iosPeerRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
    position: 'relative',
  },
  iosRowWithDivider: {
    position: 'relative',
  },
  iosInsetDivider: {
    position: 'absolute',
    top: 0,
    left: 60,
    right: 0,
    height: StyleSheet.hairlineWidth,
  },
  iosTile: {
    width: 34,
    height: 34,
    borderRadius: 9,
    alignItems: 'center',
    justifyContent: 'center',
  },
  iosConnectBtn: {
    height: 32,
    paddingHorizontal: 15,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
  },
  iosConnectDisabled: {
    opacity: 0.32,
  },
  iosSelfStrip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 11,
  },
  iosSelfTitle: {
    fontSize: 13,
    fontWeight: '600',
  },
  iosMethodRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
    position: 'relative',
  },

  m3SegGroup: {
    gap: 3,
  },
  m3SegItem: {
    overflow: 'hidden',
  },
  m3PeerRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 13,
    paddingHorizontal: 15,
    paddingVertical: 13,
  },
  m3CircleIcon: {
    width: 40,
    height: 40,
    borderRadius: 20,
    alignItems: 'center',
    justifyContent: 'center',
  },
  m3ConnectBtn: {
    height: 36,
    paddingHorizontal: 16,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
  },
  m3ConnectDisabled: {
    opacity: 0.36,
  },
  m3SelfRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 15,
    paddingVertical: 12,
  },
  m3SelfTitle: {
    fontSize: 13.5,
    fontWeight: '600',
  },
  m3MethodRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 13,
    paddingHorizontal: 15,
    paddingVertical: 13,
  },

  rowMeta: {
    flex: 1,
    minWidth: 0,
  },
  rowTitle: {
    fontSize: 15,
    lineHeight: 20,
    fontWeight: '600',
    fontVariant: ['tabular-nums'],
  },
  rowSub: {
    fontSize: 12,
    lineHeight: 16,
    marginTop: 1,
  },
  rowSubWarn: {
    fontWeight: '500',
  },
  connectBtnText: {
    fontSize: 13,
    fontWeight: '600',
  },
  selfDigits: {
    fontSize: 20,
    fontWeight: '700',
    letterSpacing: 3,
    fontVariant: ['tabular-nums'],
  },
  refreshBtn: {
    width: 30,
    height: 30,
    borderRadius: 15,
    alignItems: 'center',
    justifyContent: 'center',
  },

  stateBox: {
    alignItems: 'center',
    paddingTop: 20,
    paddingHorizontal: 18,
    paddingBottom: 18,
    gap: 7,
  },
  radarEmblem: {
    width: 44,
    height: 44,
    borderRadius: 22,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 2,
  },
  radarRing: {
    position: 'absolute',
    width: 44,
    height: 44,
    borderRadius: 22,
    borderWidth: 1.5,
  },
  stateEmblem: {
    width: 42,
    height: 42,
    borderRadius: 13,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 2,
  },
  stateEmblemRound: {
    borderRadius: 21,
  },
  stateTitle: {
    fontSize: 14.5,
    fontWeight: '600',
    textAlign: 'center',
  },
  stateDesc: {
    fontSize: 12.5,
    lineHeight: 18,
    textAlign: 'center',
    maxWidth: 270,
  },
  stateActions: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 10,
    flexWrap: 'wrap',
  },
  stateCta: {
    marginTop: 6,
    height: 36,
    paddingHorizontal: 18,
    borderRadius: 999,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
  },
  stateSecondaryCta: {
    marginTop: 6,
    height: 36,
    paddingHorizontal: 12,
    borderRadius: 999,
    flexDirection: 'row',
    alignItems: 'center',
  },
  stateCtaText: {
    fontSize: 13,
    fontWeight: '600',
  },

  dupBanner: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 13,
    paddingVertical: 10,
    marginTop: 10,
  },
  dupBannerText: {
    flex: 1,
    fontSize: 12,
    lineHeight: 17,
  },
  dupRefreshBtn: {
    borderRadius: 999,
    paddingHorizontal: 11,
    paddingVertical: 5,
  },
  dupRefreshText: {
    fontSize: 12,
    fontWeight: '600',
  },

  methodsBlock: {
    marginTop: 22,
  },
  pressedScale: {
    transform: [{ scale: 0.96 }],
    opacity: 0.88,
  },
});
