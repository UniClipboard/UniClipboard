import { useEffect } from 'react';
import * as Haptics from 'expo-haptics';
import {
  ActivityIndicator,
  Platform,
  Pressable,
  StyleSheet,
  Text,
  View,
  type ViewStyle,
} from 'react-native';
import Animated, {
  Easing,
  useAnimatedStyle,
  useSharedValue,
  withTiming,
} from 'react-native-reanimated';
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
  nearbyPeers: readonly NearbyPairingPeer[];
  nearbyStatus: NearbyPairingStatus;
  nearbyProbing?: boolean;
  nearbyRefreshing?: boolean;
  busy?: boolean;
  showMyCodeExpanded?: boolean;
  testIDPrefix?: 'devices' | 'onboarding';
  onConnectNearby: (peer: NearbyPairingPeer) => void;
  onRefreshNearby: () => void;
  onGrantNearbyPermission: () => void;
  onPressScan?: () => void;
  onPressEnterCode: () => void;
  onPressShowMyCode: () => void;
  /** Optional inline content rendered right below the static methods list (e.g. expanded pairing code card in onboarding). */
  afterMethods?: React.ReactNode;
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

function SpinningRefreshIcon({
  spinning,
  size,
  color,
}: {
  spinning: boolean;
  size: number;
  color: string;
}) {
  const rotation = useSharedValue(0);

  useEffect(() => {
    if (!spinning) return;
    const spinOnce = () => {
      rotation.value = withTiming(rotation.value + 360, {
        duration: 600,
        easing: Easing.inOut(Easing.cubic),
      });
    };
    spinOnce();
    const timer = setInterval(spinOnce, 680);
    return () => clearInterval(timer);
  }, [spinning, rotation]);

  const animatedStyle = useAnimatedStyle(() => ({
    transform: [{ rotate: `${rotation.value}deg` }],
  }));

  return (
    <Animated.View style={animatedStyle}>
      <RefreshCw size={size} color={color} />
    </Animated.View>
  );
}

/**
 * Static pairing methods anchored at top + dynamic LAN Nearby discovery below
 * (iOS Settings / Bluetooth paradigm — 0pt layout shift on primary actions).
 * Shared by Onboarding Step 2 (iOS & Android) and the Android M3 Add Device Modal Sheet.
 */
export function NearbyPairingSection({
  segmented,
  surface,
  localTempLabel,
  nearbyPeers,
  nearbyStatus,
  nearbyProbing = false,
  nearbyRefreshing = false,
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
  const isProbing = !isDenied && !isExpired && !isUnavailable && nearbyProbing;
  const isDup =
    !isDenied &&
    !isExpired &&
    !isUnavailable &&
    !isProbing &&
    (nearbyStatus === 'duplicate' || hasDuplicateNearbyLabels(nearbyPeers));
  const isSearching = !isDenied && !isExpired && !isUnavailable && !isProbing && !isDup;

  const iosCardBg = c.surfaceLow;
  const m3SegBg = isSheet ? c.surfaceHigh : c.surfaceMid;
  const m3MethodIconBg = isSheet ? c.surfaceLow : c.surfaceHighest;
  const chipBg = segmented ? c.surfaceHigh : c.fillTertiary;
  const miniRefreshBg = segmented ? (isSheet ? c.surfaceLow : c.surfaceHighest) : c.surfaceLow;
  const actionBtnBg = segmented ? (isSheet ? c.surfaceHighest : c.surfaceHigh) : c.fillTertiary;
  const spinnerColor = (segmented ? c.accent : c.textSecondary) as string;
  const inlineSpinnerSize = Platform.OS === 'android' ? 14 : ('small' as const);
  const inlineSpinnerStyle = Platform.OS === 'android' ? undefined : s.tinySpinner;

  const handleRefreshNearby = () => {
    if (nearbyRefreshing) return;
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
    onRefreshNearby();
  };

  const idPrefix = testIDPrefix === 'onboarding' ? 'onboarding' : 'devices';

  // Static primary pairing methods (anchored at top — never shift vertically)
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

  // Nearby section header trailing badge / local temp identity pill
  const renderNearbyHeaderRight = () => {
    if (isProbing) {
      return (
        <View style={[s.liveChip, { backgroundColor: chipBg }]}>
          <Text style={[s.liveChipText, { color: c.textSecondary }]}>
            {pair('nearbyStatusChipProbing')}
          </Text>
        </View>
      );
    }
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
    if (!localTempLabel) return null;

    return (
      <View style={[s.idChip, { backgroundColor: chipBg }]}>
        <Text style={[s.idChipPrefix, { color: c.textSecondary }]}>
          {pair('localLabelChipPrefix')}
        </Text>
        <Text
          testID={`${idPrefix}-local-temp-label`}
          style={[s.idChipDigits, { color: segmented ? c.accent : c.textPrimary }]}
        >
          {localTempLabel}
        </Text>
        <Pressable
          testID={`${idPrefix}-nearby-refresh`}
          accessibilityRole="button"
          accessibilityLabel={pair('refreshTempLabel')}
          onPress={handleRefreshNearby}
          hitSlop={8}
          style={({ pressed }) => [
            s.miniRefreshBtn,
            { backgroundColor: miniRefreshBg },
            pressed && !nearbyRefreshing && s.pressedScale,
          ]}
        >
          <SpinningRefreshIcon
            spinning={nearbyRefreshing}
            size={11}
            color={c.textSecondary as string}
          />
        </Pressable>
      </View>
    );
  };

  // Compact single-row nearby state renderer
  const renderCompactStateRow = () => {
    const rowStyle = segmented ? s.m3PeerRow : s.iosPeerRow;

    if (isProbing) {
      return (
        <View style={rowStyle}>
          <View
            style={[
              segmented ? s.m3CircleIcon : s.iosTile,
              { backgroundColor: segmented ? c.accentContainer : c.fillTertiary },
            ]}
          >
            <Radio
              size={18}
              color={(segmented ? c.onAccentContainer : c.textPrimary) as string}
            />
          </View>
          <View style={s.rowMeta}>
            <Text style={[s.rowTitle, { color: c.textPrimary }]} numberOfLines={1}>
              {pair('nearbyProbingTitle')}
            </Text>
            <Text style={[s.rowSub, { color: c.textSecondary }]} numberOfLines={2}>
              {pair('nearbyProbingSub')}
            </Text>
          </View>
        </View>
      );
    }

    if (isDenied) {
      return (
        <View style={rowStyle}>
          <View
            style={[
              segmented ? s.m3CircleIcon : s.iosTile,
              { backgroundColor: segmented ? c.warningContainer : c.warning },
            ]}
          >
            <Lock size={17} color={segmented ? (c.warning as string) : '#FFFFFF'} />
          </View>
          <View style={s.rowMeta}>
            <Text style={[s.rowTitle, { color: c.textPrimary }]} numberOfLines={1}>
              {pair('nearbyDeniedTitle')}
            </Text>
            <Text style={[s.rowSub, { color: c.textSecondary }]} numberOfLines={2}>
              {pair('nearbyDeniedCompactSub')}
            </Text>
          </View>
          <Pressable
            testID={`${idPrefix}-nearby-grant`}
            onPress={onGrantNearbyPermission}
            style={({ pressed }) => [
              s.compactPillBtn,
              { backgroundColor: segmented ? c.accentContainer : c.fillTertiary },
              pressed && s.pressedScale,
            ]}
          >
            <Text
              style={[
                s.compactPillText,
                { color: segmented ? c.onAccentContainer : c.accent },
              ]}
            >
              {pair('nearbyAllowShort')}
            </Text>
          </Pressable>
        </View>
      );
    }

    if (isExpired) {
      return (
        <View style={rowStyle}>
          <View
            style={[
              segmented ? s.m3CircleIcon : s.iosTile,
              { backgroundColor: c.warningContainer },
            ]}
          >
            <Clock size={17} color={c.warning as string} />
          </View>
          <View style={s.rowMeta}>
            <Text style={[s.rowTitle, { color: c.textPrimary }]} numberOfLines={1}>
              {pair('nearbyExpiredCompactTitle')}
            </Text>
            <Text style={[s.rowSub, { color: c.textSecondary }]} numberOfLines={2}>
              {pair('nearbyExpiredCompactSub')}
            </Text>
          </View>
          <Pressable
            testID={`${idPrefix}-nearby-refresh-expired`}
            disabled={nearbyRefreshing}
            onPress={handleRefreshNearby}
            style={({ pressed }) => [
              s.compactPillBtn,
              { backgroundColor: actionBtnBg },
              pressed && !nearbyRefreshing && s.pressedScale,
            ]}
          >
            {nearbyRefreshing ? (
              <ActivityIndicator
                size={inlineSpinnerSize}
                color={spinnerColor}
                style={inlineSpinnerStyle}
              />
            ) : (
              <Text style={[s.compactPillText, { color: c.textPrimary }]}>
                {pair('nearbyRestartShort')}
              </Text>
            )}
          </Pressable>
        </View>
      );
    }

    if (isUnavailable) {
      return (
        <View style={rowStyle}>
          <View
            style={[
              segmented ? s.m3CircleIcon : s.iosTile,
              { backgroundColor: segmented ? c.surfaceHighest : c.fillTertiary },
            ]}
          >
            <WifiOff size={17} color={c.textSecondary as string} />
          </View>
          <View style={s.rowMeta}>
            <Text style={[s.rowTitle, { color: c.textPrimary }]} numberOfLines={1}>
              {pair('nearbyUnavailableCompactTitle')}
            </Text>
            <Text style={[s.rowSub, { color: c.textSecondary }]} numberOfLines={2}>
              {pair('nearbyUnavailableCompactSub')}
            </Text>
          </View>
          <View style={s.unavailActions}>
            <Pressable
              testID={
                NEARBY_PLATFORM_COPY.treatDeniedAsUnavailable
                  ? `${idPrefix}-nearby-refresh`
                  : `${idPrefix}-nearby-retry`
              }
              accessibilityRole="button"
              accessibilityLabel={
                NEARBY_PLATFORM_COPY.treatDeniedAsUnavailable
                  ? t('common:action.refresh')
                  : t('common:action.retry')
              }
              onPress={handleRefreshNearby}
              hitSlop={8}
              style={({ pressed }) => [
                s.refreshCircleBtn,
                { backgroundColor: actionBtnBg },
                pressed && !nearbyRefreshing && s.pressedScale,
              ]}
            >
              <SpinningRefreshIcon
                spinning={nearbyRefreshing}
                size={14}
                color={c.textSecondary as string}
              />
            </Pressable>
            {NEARBY_PLATFORM_COPY.treatDeniedAsUnavailable ? (
              <Pressable
                testID={`${idPrefix}-nearby-grant`}
                onPress={onGrantNearbyPermission}
                hitSlop={6}
                style={({ pressed }) => [s.linkBtn, pressed && { opacity: 0.6 }]}
              >
                <Text style={[s.linkBtnText, { color: c.info }]}>
                  {pair('settingsShort')}
                </Text>
              </Pressable>
            ) : null}
          </View>
        </View>
      );
    }

    return (
      <View style={rowStyle}>
        <View
          style={[
            segmented ? s.m3CircleIcon : s.iosTile,
            { backgroundColor: segmented ? c.accentContainer : c.fillTertiary },
          ]}
        >
          <Radio
            size={18}
            color={(segmented ? c.onAccentContainer : c.textPrimary) as string}
          />
        </View>
        <View style={s.rowMeta}>
          <Text style={[s.rowTitle, { color: c.textPrimary }]} numberOfLines={1}>
            {pair('nearbyScanning')}
          </Text>
          <Text style={[s.rowSub, { color: c.textSecondary }]} numberOfLines={2}>
            {pair('nearbyScanningCompactSub')}
          </Text>
        </View>
      </View>
    );
  };

  // Inline duplicate warning bar inside the nearby card
  const renderDupInlineRow = () => (
    <View
      style={[
        s.dupInlineRow,
        {
          backgroundColor: c.warningContainer,
          borderBottomColor: c.warningContainerBorder,
        },
        !segmented && s.dupInlineBorder,
      ]}
    >
      <AlertTriangle size={15} color={c.onWarningContainer as string} />
      <Text style={[s.dupInlineText, { color: c.onWarningContainer }]}>
        {pair(NEARBY_PLATFORM_COPY.duplicateBannerKey)}
      </Text>
      <Pressable
        testID={`${idPrefix}-nearby-dup-refresh`}
        disabled={nearbyRefreshing}
        onPress={handleRefreshNearby}
        style={({ pressed }) => [
          s.dupRefreshBtn,
          { backgroundColor: c.warningContainerBorder },
          pressed && !nearbyRefreshing && { opacity: 0.72 },
        ]}
      >
        <Text style={[s.dupRefreshText, { color: c.onWarningContainer }]}>
          {pair('nearbyRefreshShort')}
        </Text>
      </Pressable>
    </View>
  );

  // Peer row renderer
  const renderPeerRow = (peer: NearbyPairingPeer, idx: number, showTopDivider: boolean) => (
    <View
      key={peer.handle}
      style={[
        segmented ? s.m3PeerRow : s.iosPeerRow,
        !segmented && showTopDivider && s.iosRowWithDivider,
      ]}
    >
      {!segmented && showTopDivider ? (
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

  // Build nearby card / segmented group
  const renderNearbyCard = () => {
    const isEmptyOrState =
      isProbing || isDenied || isExpired || isUnavailable || nearbyPeers.length === 0;

    if (!segmented) {
      return (
        <View
          style={[
            s.iosCard,
            { backgroundColor: iosCardBg, borderColor: c.separator },
          ]}
        >
          {isEmptyOrState ? (
            renderCompactStateRow()
          ) : (
            <View style={s.iosNearbyBody}>
              {isDup ? renderDupInlineRow() : null}
              {nearbyPeers.map((peer, idx) => renderPeerRow(peer, idx, idx > 0))}
            </View>
          )}
        </View>
      );
    }

    const segments: Array<{ key: string; isWarn?: boolean; node: React.ReactNode }> = [];
    if (isEmptyOrState) {
      segments.push({ key: 'state', node: renderCompactStateRow() });
    } else {
      if (isDup) {
        segments.push({ key: 'dup', isWarn: true, node: renderDupInlineRow() });
      }
      nearbyPeers.forEach((peer, idx) => {
        segments.push({ key: peer.handle, node: renderPeerRow(peer, idx, false) });
      });
    }

    return (
      <View style={s.m3SegGroup}>
        {segments.map((seg, idx) => (
          <View
            key={seg.key}
            style={[
              s.m3SegItem,
              segCorners(idx, segments.length),
              { backgroundColor: seg.isWarn ? c.warningContainer : m3SegBg },
            ]}
          >
            {seg.node}
          </View>
        ))}
      </View>
    );
  };

  const nearbyFooterText = isProbing
    ? ''
    : isDenied
      ? pair(NEARBY_PLATFORM_COPY.deniedHintKey)
      : isUnavailable
        ? pair('nearbyUnavailableFooter')
        : isExpired || isDup
          ? ''
          : nearbyPeers.length > 0 && localTempLabel
              ? pair('nearbyReadyFooter', { label: localTempLabel })
              : localTempLabel
                ? pair('nearbyScanningFooter', { label: localTempLabel })
                : pair('nearbyFooter');

  return (
    <View>
      {/* 1. Static primary pairing methods anchored at top (0pt shift across all nearby transitions) */}
      <View style={s.secHead}>
        <Text
          style={[
            s.secLabel,
            s.secLabelShrink,
            { color: segmented ? c.accent : c.textSecondary },
          ]}
        >
          {pair('chooseMethodHeading')}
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

      {/* 2. Dynamic LAN nearby discovery below (grows naturally downward) */}
      <View style={s.nearbyBlock}>
        <View style={s.nearbySecHead}>
          <View style={s.secTitleWrap}>
            <Text
              style={[
                s.secLabel,
                s.secLabelShrink,
                { color: segmented ? c.accent : c.textSecondary },
              ]}
              numberOfLines={1}
            >
              {pair('nearbySectionHeading')}
            </Text>
            {isProbing || isSearching ? (
              <ActivityIndicator
                size={inlineSpinnerSize}
                color={spinnerColor}
                style={inlineSpinnerStyle}
              />
            ) : null}
          </View>
          {renderNearbyHeaderRight()}
        </View>

        {renderNearbyCard()}

        {nearbyFooterText ? (
          <Text style={[s.nearbyFooter, { color: c.textSecondary }]}>
            {nearbyFooterText}
          </Text>
        ) : null}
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
  nearbySecHead: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 4,
    height: 28,
    marginBottom: 8,
    gap: 8,
  },
  secTitleWrap: {
    flex: 1,
    minWidth: 0,
    height: 28,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
  },
  secLabel: {
    fontSize: 13,
    fontWeight: '600',
    letterSpacing: 0.1,
  },
  secLabelShrink: {
    flexShrink: 1,
  },
  tinySpinner: {
    transform: [{ scale: 0.72 }],
  },
  liveChip: {
    height: 28,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 5,
    paddingHorizontal: 10,
    borderRadius: 999,
    flexShrink: 0,
  },
  liveChipText: {
    fontSize: 12,
    fontWeight: '600',
  },
  idChip: {
    height: 28,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 5,
    paddingLeft: 10,
    paddingRight: 3,
    borderRadius: 999,
    flexShrink: 0,
  },
  idChipPrefix: {
    fontSize: 11,
    fontWeight: '600',
  },
  idChipDigits: {
    fontSize: 12,
    fontWeight: '700',
    letterSpacing: 0.6,
    fontVariant: ['tabular-nums'],
  },
  miniRefreshBtn: {
    width: 22,
    height: 22,
    borderRadius: 11,
    alignItems: 'center',
    justifyContent: 'center',
  },

  iosCard: {
    borderRadius: 20,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  iosNearbyBody: {
    paddingVertical: 0,
  },
  iosPeerRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
    minHeight: 62,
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
    flexShrink: 0,
  },
  iosConnectBtn: {
    height: 32,
    paddingHorizontal: 15,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  iosConnectDisabled: {
    opacity: 0.32,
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
    minHeight: 66,
  },
  m3CircleIcon: {
    width: 40,
    height: 40,
    borderRadius: 20,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  m3ConnectBtn: {
    height: 36,
    paddingHorizontal: 16,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  m3ConnectDisabled: {
    opacity: 0.36,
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

  compactPillBtn: {
    height: 32,
    paddingHorizontal: 13,
    borderRadius: 999,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  compactPillText: {
    fontSize: 12.5,
    fontWeight: '600',
  },
  unavailActions: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    flexShrink: 0,
  },
  refreshCircleBtn: {
    width: 32,
    height: 32,
    borderRadius: 16,
    alignItems: 'center',
    justifyContent: 'center',
  },
  linkBtn: {
    paddingHorizontal: 6,
    paddingVertical: 6,
  },
  linkBtnText: {
    fontSize: 13,
    fontWeight: '600',
  },

  dupInlineRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 9,
    paddingHorizontal: 14,
    paddingVertical: 10,
  },
  dupInlineBorder: {
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  dupInlineText: {
    flex: 1,
    fontSize: 12,
    lineHeight: 17,
    fontWeight: '500',
  },
  dupRefreshBtn: {
    borderRadius: 999,
    paddingHorizontal: 11,
    paddingVertical: 5,
    flexShrink: 0,
  },
  dupRefreshText: {
    fontSize: 12,
    fontWeight: '600',
  },

  nearbyBlock: {
    marginTop: 22,
  },
  nearbyFooter: {
    fontSize: 12,
    lineHeight: 17,
    paddingHorizontal: 6,
    paddingTop: 7,
  },
  pressedScale: {
    transform: [{ scale: 0.96 }],
    opacity: 0.88,
  },
});
