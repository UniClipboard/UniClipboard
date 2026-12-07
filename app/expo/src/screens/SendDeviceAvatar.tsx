import { useEffect, useMemo } from "react";
import { StyleSheet, View, type ColorValue } from "react-native";
import Animated, {
  Easing,
  useAnimatedProps,
  useSharedValue,
  withTiming,
} from "react-native-reanimated";
import Svg, { Circle, Path } from "react-native-svg";
import {
  AlertCircle,
  Check,
  Cloud,
  Laptop,
  MonitorSmartphone,
  Smartphone,
  Tablet,
  X,
} from "lucide-react-native";

import type { DeviceKind, EngineDevice } from "@/engine/types";
import { useTheme } from "@/hooks/useTheme";
import { PixelCatSvg } from "@/screens/pairing/FingerprintCatSvg";
import { catFeaturesOf, localAvatarCatFeatures } from "@/screens/pairing/fingerprintCat";
import type { HistorySendPhase } from "./useHistorySend";

const AnimatedCircle = Animated.createAnimatedComponent(Circle);
const AnimatedPath = Animated.createAnimatedComponent(Path);

function roundedRectRingPath(size: number, strokeWidth: number, cornerRadius: number) {
  const inset = strokeWidth / 2;
  const side = size - strokeWidth;
  const r = Math.max(0, Math.min(cornerRadius, side / 2));
  const left = inset;
  const top = inset;
  const right = inset + side;
  const bottom = inset + side;
  const midX = size / 2;

  // Trace clockwise from 12 o'clock so progress sweeps identically to the circular ring.
  const d = [
    `M ${midX} ${top}`,
    `H ${right - r}`,
    `A ${r} ${r} 0 0 1 ${right} ${top + r}`,
    `V ${bottom - r}`,
    `A ${r} ${r} 0 0 1 ${right - r} ${bottom}`,
    `H ${left + r}`,
    `A ${r} ${r} 0 0 1 ${left} ${bottom - r}`,
    `V ${top + r}`,
    `A ${r} ${r} 0 0 1 ${left + r} ${top}`,
    `Z`,
  ].join(" ");

  const perimeter = 4 * (side - 2 * r) + 2 * Math.PI * r;
  return { d, perimeter };
}

const categoryGlyphs = {
  computer: Laptop,
  phone: Smartphone,
  tablet: Tablet,
} as const;

export interface SendDeviceAvatarProps {
  device: EngineDevice;
  phase: HistorySendPhase;
  /** 0..1 normalized progress for the outer ring. */
  progress: number;
  /** Outer ring diameter (dp/pt). */
  ringSize?: number;
  /** Stroke width of the progress ring (2.5 on iOS, 4 on Android). */
  strokeWidth?: number;
  /** Outer ring corner radius; omit for a circular ring (default). */
  ringBorderRadius?: number;
  /** Inner avatar container radius (defaults to circle). */
  innerBorderRadius?: number;
  /** Inner avatar background fill. */
  innerBackgroundColor?: ColorValue;
  /** Ring track color. */
  trackColor?: string;
  /** Ring active color while preparing/sending/confirming. */
  activeRingColor?: string;
  /** Ring success color. */
  successRingColor?: string;
  /** Ring relay-stored color. */
  relayRingColor?: string;
  /** Ring failure color. */
  failedRingColor?: string;
  /** Corner badge border color (usually tile surface color). */
  badgeBorderColor?: ColorValue;
  /** Idle corner badge fill color. */
  badgeIdleBg?: ColorValue;
  /** Idle corner badge icon color. */
  badgeIdleFg?: string;
  /** First tap while sending: show red X confirmation state; second tap cancels. */
  pendingCancel?: boolean;
}

export function SendDeviceAvatar({
  device,
  phase,
  progress,
  ringSize = 66,
  strokeWidth = 2.5,
  ringBorderRadius,
  innerBorderRadius,
  innerBackgroundColor,
  trackColor = "rgba(120, 120, 128, 0.14)",
  activeRingColor = "#007AFF",
  successRingColor = "#34C759",
  relayRingColor = "#007AFF",
  failedRingColor = "#FF3B30",
  badgeBorderColor,
  badgeIdleBg,
  badgeIdleFg,
  pendingCancel = false,
}: SendDeviceAvatarProps) {
  const { theme } = useTheme();
  const colors = theme.colors;

  const features = useMemo(() => {
    if (device.fingerprint) {
      const fromFp = catFeaturesOf(device.fingerprint);
      if (fromFp) return fromFp;
    }
    return localAvatarCatFeatures(device.id);
  }, [device.fingerprint, device.id]);

  // Leave generous clearance between inner avatar + corner badge and outer progress ring
  const innerSize = ringSize - 14;
  const resolvedRadius = innerBorderRadius ?? innerSize / 2;
  const radius = (ringSize - strokeWidth) / 2;
  const roundedRing = useMemo(
    () =>
      ringBorderRadius !== undefined
        ? roundedRectRingPath(ringSize, strokeWidth, ringBorderRadius)
        : null,
    [ringSize, strokeWidth, ringBorderRadius],
  );
  const circumference = roundedRing ? roundedRing.perimeter : 2 * Math.PI * radius;

  const targetFraction =
    phase === "idle"
      ? 0
      : phase === "failed" || phase === "remote_discarded"
        ? 1
        : Math.max(0, Math.min(1, progress));
  const animatedProgress = useSharedValue(targetFraction);

  useEffect(() => {
    animatedProgress.value = withTiming(targetFraction, {
      duration: targetFraction === 0 ? 120 : 220,
      easing: Easing.out(Easing.cubic),
    });
  }, [targetFraction, animatedProgress]);

  const animatedStrokeProps = useAnimatedProps(
    () => ({
      strokeDashoffset: circumference * (1 - animatedProgress.value),
    }),
    [circumference],
  );

  const ringColor = pendingCancel
    ? failedRingColor
    : phase === "success"
      ? successRingColor
      : phase === "relay_stored"
        ? relayRingColor
        : phase === "failed" || phase === "unconfirmed" || phase === "remote_discarded"
          ? failedRingColor
          : activeRingColor;

  const kind = device.device_info?.kind as DeviceKind | undefined;
  const CategoryGlyph =
    kind && kind !== "unknown" && kind in categoryGlyphs
      ? categoryGlyphs[kind as keyof typeof categoryGlyphs]
      : MonitorSmartphone;

  let cornerBg: ColorValue = badgeIdleBg ?? colors.surfaceHigh;
  let cornerFg: string = badgeIdleFg ?? (colors.textSecondary as string);
  let CornerIcon: typeof Check = CategoryGlyph;

  if (pendingCancel || phase === "remote_discarded") {
    cornerBg = failedRingColor;
    cornerFg = "#FFFFFF";
    CornerIcon = X;
  } else if (phase === "success") {
    cornerBg = successRingColor;
    cornerFg = "#FFFFFF";
    CornerIcon = Check;
  } else if (phase === "relay_stored") {
    cornerBg = relayRingColor;
    cornerFg = "#FFFFFF";
    CornerIcon = Cloud;
  } else if (phase === "failed" || phase === "unconfirmed") {
    cornerBg = failedRingColor;
    cornerFg = "#FFFFFF";
    CornerIcon = AlertCircle;
  }

  return (
    <View style={[styles.wrap, { width: ringSize, height: ringSize }]} pointerEvents="none">
      <Svg
        width={ringSize}
        height={ringSize}
        viewBox={`0 0 ${ringSize} ${ringSize}`}
        style={styles.ringSvg}
      >
        {roundedRing ? (
          <>
            <Path
              d={roundedRing.d}
              stroke={trackColor}
              strokeWidth={strokeWidth}
              fill="none"
            />
            {phase !== "idle" ? (
              <AnimatedPath
                d={roundedRing.d}
                stroke={ringColor}
                strokeWidth={strokeWidth}
                strokeLinecap="round"
                strokeDasharray={`${circumference} ${circumference}`}
                animatedProps={animatedStrokeProps}
                fill="none"
              />
            ) : null}
          </>
        ) : (
          <>
            <Circle
              cx={ringSize / 2}
              cy={ringSize / 2}
              r={radius}
              stroke={trackColor}
              strokeWidth={strokeWidth}
              fill="none"
            />
            {phase !== "idle" ? (
              <AnimatedCircle
                cx={ringSize / 2}
                cy={ringSize / 2}
                r={radius}
                stroke={ringColor}
                strokeWidth={strokeWidth}
                strokeLinecap="round"
                strokeDasharray={`${circumference} ${circumference}`}
                animatedProps={animatedStrokeProps}
                fill="none"
                rotation={-90}
                originX={ringSize / 2}
                originY={ringSize / 2}
              />
            ) : null}
          </>
        )}
      </Svg>

      <View
        style={[
          styles.inner,
          {
            width: innerSize,
            height: innerSize,
            borderRadius: resolvedRadius,
            backgroundColor: innerBackgroundColor ?? colors.fillQuaternary,
          },
        ]}
      >
        {pendingCancel ? (
          <View
            style={[
              styles.cancelOverlay,
              {
                borderRadius: resolvedRadius,
                backgroundColor: failedRingColor,
              },
            ]}
          >
            <X size={Math.round(innerSize * 0.48)} color="#FFFFFF" strokeWidth={2.8} />
          </View>
        ) : features ? (
          <PixelCatSvg features={features} size={Math.round(innerSize * 0.72)} />
        ) : (
          <MonitorSmartphone size={Math.round(innerSize * 0.44)} color={colors.textSecondary} />
        )}
        <View
          style={[
            styles.badge,
            {
              backgroundColor: cornerBg,
              borderColor: badgeBorderColor ?? colors.surfaceLowest,
            },
          ]}
        >
          <CornerIcon size={10} color={cornerFg} strokeWidth={2.5} />
        </View>
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  wrap: {
    alignItems: "center",
    justifyContent: "center",
  },
  ringSvg: {
    position: "absolute",
    inset: 0,
  },
  inner: {
    alignItems: "center",
    justifyContent: "center",
  },
  cancelOverlay: {
    ...StyleSheet.absoluteFill,
    alignItems: "center",
    justifyContent: "center",
  },
  badge: {
    position: "absolute",
    right: -1,
    bottom: -1,
    width: 18,
    height: 18,
    borderRadius: 9,
    borderWidth: 1.8,
    alignItems: "center",
    justifyContent: "center",
  },
});
