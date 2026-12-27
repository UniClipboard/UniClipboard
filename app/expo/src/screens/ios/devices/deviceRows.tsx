import {
  Button as SwiftUIButton,
  HStack,
  Image,
  RNHostView,
  Spacer,
  Text as SwiftUIText,
  VStack,
} from '@expo/ui/swift-ui';
import {
  accessibilityHint,
  accessibilityLabel,
  background,
  buttonStyle,
  contentShape,
  cornerRadius,
  font,
  foregroundStyle,
  frame,
  lineLimit,
  shapes,
  truncationMode,
} from '@expo/ui/swift-ui/modifiers';
import { PlatformColor } from 'react-native';
import type { SFSymbol } from 'sf-symbols-typescript';
import { useTranslation } from 'react-i18next';

import type { DeviceKind, EngineDevice } from '@/engine/types';
import { deviceStatusKind } from '@/screens/pairing/pairingUtils';
import { DeviceAvatar } from '@/screens/pairing/DeviceAvatar';
import { iosColors } from '@/theme/iosDesignTokens';
import { chevronColor, settingsTileColors, statusGreen } from '@/screens/settings/ios/common';

export const OFFLINE_DOT = '#C7C7CC';

export function deviceDisplayName(device: EngineDevice): string {
  return device.name || device.reported_name || device.id.slice(0, 8);
}

/** 设备页行的前导图标: 36pt 圆角方块，系统填充色底（对齐 v1 deviceRows.tsx） */
export function DeviceIconTile({ systemName }: { systemName: SFSymbol }) {
  return (
    <Image
      systemName={systemName}
      size={18}
      color={iosColors?.label}
      modifiers={[
        frame({ width: 36, height: 36 }),
        background(PlatformColor('tertiarySystemFill')),
        cornerRadius(9),
      ]}
    />
  );
}

export function engineDeviceStatus(
  device: EngineDevice,
  pair: (key: string) => string,
  kind = deviceStatusKind(device),
): { label: string; dot: string } {
  if (device.trust === 'pending') {
    return { label: pair('review'), dot: settingsTileColors.orange };
  }
  const dot = kind === 'connected'
    ? statusGreen
    : kind === 'paused'
      ? settingsTileColors.orange
      : kind === 'connecting' ? settingsTileColors.blue : OFFLINE_DOT;
  return { label: pair(kind), dot };
}

export function LocalDeviceRow({
  name,
  deviceID,
  subtitle,
  onCopyID,
}: {
  name: string;
  deviceID: string;
  subtitle: string;
  onCopyID?: () => void;
}) {
  const row = (
    <HStack
      testID="devices-local-identity"
      spacing={16}
      alignment="center"
      modifiers={[frame({ maxWidth: Infinity, minHeight: 48 }), contentShape(shapes.rectangle())]}
    >
      <RNHostView matchContents>
        <DeviceAvatar deviceID={deviceID} size={36} testID="devices-local-avatar" />
      </RNHostView>
      <VStack alignment="leading" spacing={2}>
        <SwiftUIText>{name}</SwiftUIText>
        <SwiftUIText
          modifiers={[
            font({ size: 12, design: 'monospaced' }),
            foregroundStyle('secondary'),
            lineLimit(1),
            truncationMode('middle'),
          ]}
        >
          {subtitle || deviceID}
        </SwiftUIText>
      </VStack>
      <Spacer />
      {onCopyID ? <Image systemName="doc.on.doc" size={14} color={chevronColor} /> : null}
    </HStack>
  );

  if (!onCopyID) return row;
  return (
    <SwiftUIButton
      onPress={onCopyID}
      modifiers={[buttonStyle('plain'), accessibilityLabel(`${name}, ${deviceID}`)]}
    >
      {row}
    </SwiftUIButton>
  );
}

/** The whole device row opens the peer details or pending approval. */
export function EngineDeviceRow({
  testID,
  device,
  subtitle,
  statusLabel,
  compatibilityLabel,
  dotColor,
  kind,
  onPress,
}: {
  testID?: string;
  device?: EngineDevice;
  subtitle?: string;
  statusLabel: string;
  compatibilityLabel?: string;
  dotColor: string | null;
  kind?: DeviceKind;
  onPress: () => void;
}) {
  const { t } = useTranslation('settingsSync');
  const title = device ? deviceDisplayName(device) : '';
  return (
    <SwiftUIButton
      testID={testID}
      onPress={onPress}
      modifiers={[
        buttonStyle('plain'),
        accessibilityLabel([title, statusLabel, compatibilityLabel].filter(Boolean).join(', ')),
        accessibilityHint(t('space.devices.manageHint')),
      ]}
    >
      <HStack
        spacing={16}
        alignment="center"
        modifiers={[frame({ maxWidth: Infinity, minHeight: 48 }), contentShape(shapes.rectangle())]}
      >
        <RNHostView matchContents>
          <DeviceAvatar
            fingerprint={device?.fingerprint}
            kind={kind}
            size={36}
            testID={testID ? `${testID}-avatar` : undefined}
          />
        </RNHostView>
        <VStack alignment="leading" spacing={1}>
          <SwiftUIText>{title}</SwiftUIText>
          <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
            {subtitle ?? statusLabel}
          </SwiftUIText>
          {compatibilityLabel ? (
            <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
              {compatibilityLabel}
            </SwiftUIText>
          ) : null}
        </VStack>
        <Spacer />
        {dotColor ? <Image systemName="circle.fill" size={8} color={dotColor} /> : null}
        <Image systemName="chevron.right" size={13} color={chevronColor} />
      </HStack>
    </SwiftUIButton>
  );
}
