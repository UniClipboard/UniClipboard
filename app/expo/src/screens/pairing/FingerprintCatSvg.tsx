import { useMemo } from 'react';
import { StyleSheet, Text, View } from 'react-native';
import Svg, { Rect } from 'react-native-svg';
import { useTranslation } from 'react-i18next';

import { useTheme } from '@/hooks/useTheme';

import {
  type CatFeatures,
  catFeaturesOf,
  encodeQRMatrix,
  verificationQRPayload,
} from './fingerprintCat';

import { buildCatPixels } from './catPixels';

export function useCatDescription(fingerprint: string): {
  features: CatFeatures | null;
  coat: string;
  summary: string;
  accessibilityLabel: string;
} {
  const { t } = useTranslation();
  const features = useMemo(() => catFeaturesOf(fingerprint), [fingerprint]);
  if (!features) {
    return { features: null, coat: '', summary: '', accessibilityLabel: '' };
  }
  const coat = t(`settingsSync:pairing.cat.coat.${features.coat}`);
  const traits = [
    t(`settingsSync:pairing.cat.ears.${features.ears}`),
    t(`settingsSync:pairing.cat.eyes.${features.eyes}`),
    t(`settingsSync:pairing.cat.mouth.${features.mouth}`),
    t(`settingsSync:pairing.cat.tail.${features.tail}`),
    t(`settingsSync:pairing.cat.accessory.${features.accessory}`),
    coat,
  ];
  const summary = traits.join(' · ');
  const accessibilityLabel = t('settingsSync:pairing.cat.ariaLabel', { traits: summary });
  return { features, coat, summary, accessibilityLabel };
}

export function FingerprintCatSvg({
  fingerprint,
  size = 96,
  testID,
}: {
  fingerprint: string;
  size?: number;
  testID?: string;
}) {
  const { features, coat, accessibilityLabel } = useCatDescription(fingerprint);
  const { theme } = useTheme();
  if (!features) return null;

  return (
    <View testID={testID} style={catStyles.figure} accessible accessibilityRole="image" accessibilityLabel={accessibilityLabel}>
      <PixelCatSvg features={features} size={size} />
      <Text style={[catStyles.coat, { color: theme.colors.textSecondary }]}>{coat}</Text>
    </View>
  );
}

const catStyles = StyleSheet.create({
  figure: { alignItems: 'center' },
  coat: { marginTop: 4, textAlign: 'center' },
});

export function PixelCatSvg({ features, size }: { features: CatFeatures; size: number }) {
  const pixels = useMemo(() => buildCatPixels(features), [features]);
  const height = Math.round((size * 21) / 23);
  return (
    <Svg width={size} height={height} viewBox="-1.5 -1.5 23 21">
      {pixels.map((p) => (
        <Rect key={`${p.x}-${p.y}`} x={p.x} y={p.y} width={1.03} height={1.03} fill={p.fill} />
      ))}
    </Svg>
  );
}

export function VerificationQRSvg({
  fingerprint,
  size = 156,
  testID,
}: {
  fingerprint: string;
  size?: number;
  testID?: string;
}) {
  const { t } = useTranslation();
  const matrix = useMemo(() => {
    const payload = verificationQRPayload(fingerprint);
    return payload ? encodeQRMatrix(payload) : null;
  }, [fingerprint]);

  if (!matrix) return null;
  const n = matrix.length;
  const pad = 2;

  return (
    <View
      testID={testID}
      accessible
      accessibilityRole="image"
      accessibilityLabel={t('settingsSync:pairing.cat.qrLabel')}
      style={[qrStyles.frame, { width: size, height: size }]}
    >
      <Svg width={size - 12} height={size - 12} viewBox={`${-pad} ${-pad} ${n + pad * 2} ${n + pad * 2}`}>
        <Rect x={-pad} y={-pad} width={n + pad * 2} height={n + pad * 2} fill="#ffffff" />
        {matrix.map((row, y) =>
          row.map((on, x) =>
            on ? <Rect key={`${x}-${y}`} x={x} y={y} width={1} height={1} fill="#111111" /> : null,
          ),
        )}
      </Svg>
    </View>
  );
}

const qrStyles = StyleSheet.create({
  frame: {
    backgroundColor: '#ffffff',
    borderRadius: 12,
    padding: 6,
    alignItems: 'center',
    justifyContent: 'center',
  },
});
