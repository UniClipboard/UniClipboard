import { useMemo } from 'react';
import { StyleSheet, View } from 'react-native';
import Svg, { Rect } from 'react-native-svg';
import { useTranslation } from 'react-i18next';

import {
  type CatFeatures,
  catFeaturesOf,
  encodeQRMatrix,
  verificationQRPayload,
} from './fingerprintCat';

const PALETTE: Record<string, string> = {
  c: '#e8a45c',
  d: '#c9803a',
  i: '#2a2330',
  p: '#f4a6b7',
  w: '#ffffff',
  y: '#f5c518',
  r: '#e5484d',
  b: '#3e7bfa',
  v: '#8e4ec6',
};

const W = 20;
const H = 18;

function buildCatPixels(f: CatFeatures): Array<{ x: number; y: number; fill: string }> {
  const g: (string | null)[][] = Array.from({ length: H }, () => Array(W).fill(null));
  const px = (x: number, y: number, c: string) => {
    if (x >= 0 && x < W && y >= 0 && y < H) g[y][x] = c;
  };
  const rect = (x: number, y: number, w: number, h: number, c: string) => {
    for (let j = 0; j < h; j++) for (let i = 0; i < w; i++) px(x + i, y + j, c);
  };
  const mirror = (x: number, y: number, w: number, h: number, c: string) => {
    rect(x, y, w, h, c);
    rect(W - x - w, y, w, h, c);
  };

  // Tail
  if (f.tail === 0) {
    rect(16, 5, 2, 12, 'c');
    rect(15, 15, 1, 2, 'c');
  } else if (f.tail === 1) {
    rect(15, 14, 5, 2, 'c');
  } else if (f.tail === 2) {
    rect(15, 15, 4, 2, 'c');
    rect(18, 11, 2, 5, 'c');
    rect(16, 11, 3, 2, 'c');
  } else {
    rect(15, 15, 2, 2, 'c');
  }

  // Body & head
  rect(5, 12, 10, 6, 'c');
  rect(5, 17, 10, 1, 'd');
  rect(4, 4, 12, 8, 'c');

  // Ears
  if (f.ears === 0) {
    mirror(4, 3, 4, 1, 'c');
    mirror(4, 2, 3, 1, 'c');
    mirror(4, 1, 2, 1, 'c');
    mirror(4, 0, 1, 1, 'c');
    mirror(5, 2, 1, 2, 'p');
  } else if (f.ears === 1) {
    mirror(5, 0, 2, 1, 'c');
    mirror(4, 1, 4, 3, 'c');
    mirror(5, 2, 2, 1, 'p');
  } else if (f.ears === 2) {
    mirror(4, 3, 4, 1, 'c');
    mirror(3, 2, 5, 1, 'c');
    mirror(2, 1, 3, 1, 'c');
    mirror(2, 2, 1, 1, 'c');
    mirror(5, 2, 1, 1, 'p');
  } else {
    mirror(4, 0, 1, 1, 'c');
    mirror(6, 0, 1, 1, 'c');
    mirror(4, 1, 4, 3, 'c');
    mirror(5, 2, 2, 1, 'p');
  }

  // Eyes
  const eyeOpen = (x: number) => {
    rect(x, 6, 2, 3, 'i');
    px(x, 6, 'w');
  };
  const eyeClosed = (x: number) => {
    px(x - 1, 6, 'i');
    px(x, 7, 'i');
    px(x + 1, 7, 'i');
    px(x + 2, 6, 'i');
  };
  if (f.eyes === 0) {
    eyeOpen(6);
    eyeOpen(12);
  } else if (f.eyes === 1) {
    rect(5, 7, 4, 1, 'i');
    rect(11, 7, 4, 1, 'i');
  } else if (f.eyes === 2) {
    eyeClosed(6);
    eyeClosed(12);
  } else {
    eyeOpen(6);
    eyeClosed(12);
  }

  // Nose
  rect(9, 8, 2, 1, 'p');

  // Mouth
  if (f.mouth === 0) {
    px(7, 9, 'i');
    px(12, 9, 'i');
    rect(8, 10, 4, 1, 'i');
  } else if (f.mouth === 1) {
    rect(8, 9, 4, 3, 'i');
    rect(9, 11, 2, 1, 'p');
  } else if (f.mouth === 2) {
    px(7, 9, 'i');
    px(12, 9, 'i');
    rect(8, 10, 4, 1, 'i');
    rect(9, 11, 2, 1, 'p');
  } else {
    rect(8, 10, 4, 1, 'i');
  }

  // Accessory
  if (f.accessory === 1) {
    rect(6, 12, 8, 1, 'r');
    rect(9, 13, 2, 2, 'y');
    px(9, 13, 'w');
  } else if (f.accessory === 2) {
    rect(5, 12, 10, 2, 'b');
    rect(12, 14, 2, 3, 'b');
  } else if (f.accessory === 3) {
    rect(7, 12, 2, 2, 'v');
    rect(11, 12, 2, 2, 'v');
    rect(9, 12, 2, 2, 'r');
  }

  const out: Array<{ x: number; y: number; fill: string }> = [];
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      const code = g[y][x];
      if (code && PALETTE[code]) {
        out.push({ x, y, fill: PALETTE[code] });
      }
    }
  }
  return out;
}

export function useCatDescription(fingerprint: string): {
  features: CatFeatures | null;
  summary: string;
  accessibilityLabel: string;
} {
  const { t } = useTranslation();
  const features = useMemo(() => catFeaturesOf(fingerprint), [fingerprint]);
  if (!features) {
    return { features: null, summary: '', accessibilityLabel: '' };
  }
  const traits = [
    t(`settingsSync:pairing.cat.ears.${features.ears}`),
    t(`settingsSync:pairing.cat.eyes.${features.eyes}`),
    t(`settingsSync:pairing.cat.mouth.${features.mouth}`),
    t(`settingsSync:pairing.cat.tail.${features.tail}`),
    t(`settingsSync:pairing.cat.accessory.${features.accessory}`),
  ];
  const summary = traits.join(' · ');
  const accessibilityLabel = t('settingsSync:pairing.cat.ariaLabel', { traits: summary });
  return { features, summary, accessibilityLabel };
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
  const { features, accessibilityLabel } = useCatDescription(fingerprint);
  if (!features) return null;

  return (
    <View testID={testID} accessible accessibilityRole="image" accessibilityLabel={accessibilityLabel}>
      <PixelCatSvg features={features} size={size} />
    </View>
  );
}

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
