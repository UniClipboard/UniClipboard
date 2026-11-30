import { useMemo } from 'react';
import { StyleSheet, View } from 'react-native';
import { Laptop, MonitorSmartphone, Smartphone, Tablet } from 'lucide-react-native';

import type { DeviceKind } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';

import { PixelCatSvg } from './FingerprintCatSvg';
import { catFeaturesOf, localAvatarCatFeatures } from './fingerprintCat';

type AvatarSource =
  | { fingerprint?: string; deviceID?: never }
  | { deviceID: string; fingerprint?: never };

type DeviceAvatarProps = AvatarSource & {
  kind?: DeviceKind;
  size?: number;
  testID?: string;
};

const categoryGlyphs = { computer: Laptop, phone: Smartphone, tablet: Tablet };

export function DeviceAvatar({ fingerprint, deviceID, kind, size = 40, testID }: DeviceAvatarProps) {
  const { theme } = useTheme();
  const colors = theme.colors;
  const CategoryGlyph = kind && kind !== 'unknown' ? categoryGlyphs[kind] : null;
  const features = useMemo(() => {
    if (deviceID !== undefined) return localAvatarCatFeatures(deviceID);
    return fingerprint ? catFeaturesOf(fingerprint) : null;
  }, [deviceID, fingerprint]);

  return (
    <View
      testID={testID}
      pointerEvents="none"
      style={[
        styles.tile,
        { width: size, height: size, borderRadius: size / 4, backgroundColor: colors.surfaceHigh },
      ]}
    >
      {features ? (
        <PixelCatSvg features={features} size={size - 6} />
      ) : (
        <MonitorSmartphone size={size / 2} color={colors.textSecondary} />
      )}
      {CategoryGlyph ? (
        <View
          style={[
            styles.badge,
            { backgroundColor: colors.accentContainer, borderColor: colors.surfaceHigh },
          ]}
        >
          <CategoryGlyph size={10} color={colors.onAccentContainer} />
        </View>
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  tile: { alignItems: 'center', justifyContent: 'center' },
  badge: {
    position: 'absolute',
    right: 0,
    bottom: 0,
    width: 16,
    height: 16,
    borderRadius: 8,
    borderWidth: 1,
    alignItems: 'center',
    justifyContent: 'center',
  },
});
