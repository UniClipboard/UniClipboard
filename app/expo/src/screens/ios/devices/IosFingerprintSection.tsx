import { useEffect, useState } from 'react';
import { PlatformColor } from 'react-native';
import {
  Button as SwiftUIButton,
  HStack,
  Image,
  Picker,
  RNHostView,
  Section,
  Text as SwiftUIText,
  VStack,
} from '@expo/ui/swift-ui';
import {
  background,
  font,
  foregroundStyle,
  frame,
  lineLimit,
  multilineTextAlignment,
  padding,
  pickerStyle,
  shapes,
  tag,
  truncationMode,
} from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';

import { unicEngineNative } from '@/engine/nativeModule';
import { FingerprintCatSvg } from '@/screens/pairing/FingerprintCatSvg';
import { formatFingerprintLines } from '@/screens/pairing/pairingUtils';
import { SettingsNavRow, settingsTileColors } from '@/screens/settings/ios/common';

export interface IosFingerprintSectionProps {
  fingerprint: string;
  deviceID?: string;
  snapshotKey?: string;
  mode?: 'verify' | 'trusted';
  fixedStage?: boolean;
  footerText?: string;
  fingerprintTestID?: string;
}

/**
 * Native SwiftUI fingerprint verification section for iOS sheets:
 * hosts the pixel cat via RNHostView and expands the full eight-group
 * monospaced fingerprint on demand.
 */
export function IosFingerprintSection({
  fingerprint,
  deviceID,
  snapshotKey,
  mode = 'verify',
  fixedStage = false,
  footerText,
  fingerprintTestID = 'devices-approve-fingerprint',
}: IosFingerprintSectionProps) {
  const { t } = useTranslation();
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);

  const [showHex, setShowHex] = useState(mode === 'trusted');
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    setShowHex(mode === 'trusted');
    setCopied(false);
  }, [fingerprint, snapshotKey, mode]);

  const handleCopy = () => {
    void unicEngineNative.copyPlainText(fingerprint).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    });
  };

  if (fixedStage && mode === 'verify') {
    const viewMode = showHex ? 'hex' : 'cat';
    return (
      <Section footer={footerText ? <SwiftUIText>{footerText}</SwiftUIText> : undefined}>
        <VStack
          alignment="center"
          spacing={10}
          modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 4 })]}
        >
          <Picker
            testID="fingerprint-toggle-hex"
            selection={viewMode}
            onSelectionChange={(value) => setShowHex(String(value) === 'hex')}
            modifiers={[pickerStyle('segmented')]}
            label={<SwiftUIText>{pair('fingerprintLabel')}</SwiftUIText>}
          >
            <SwiftUIText modifiers={[tag('cat')]}>{pair('cat.pixelCatTab')}</SwiftUIText>
            <SwiftUIText modifiers={[tag('hex')]}>{pair('cat.fullFingerprint')}</SwiftUIText>
          </Picker>

          <VStack
            alignment="center"
            spacing={8}
            modifiers={[
              frame({ maxWidth: Infinity, height: 132 }),
              padding({ horizontal: 12, vertical: 8 }),
              background(
                PlatformColor('tertiarySystemFill'),
                shapes.roundedRectangle({ cornerRadius: 14 }),
              ),
            ]}
          >
            {!showHex ? (
              <>
                <RNHostView matchContents>
                  <FingerprintCatSvg
                    testID="fingerprint-cat-svg"
                    fingerprint={fingerprint}
                    size={84}
                  />
                </RNHostView>
                <SwiftUIText
                  modifiers={[
                    font({ size: 12 }),
                    foregroundStyle('secondary'),
                    multilineTextAlignment('center'),
                  ]}
                >
                  {pair('cat.verifyPrompt')}
                </SwiftUIText>
              </>
            ) : (
              <>
                <SwiftUIText
                  testID={fingerprintTestID}
                  modifiers={[
                    font({ size: 16, weight: 'semibold', design: 'monospaced' }),
                    multilineTextAlignment('center'),
                  ]}
                >
                  {formatFingerprintLines(fingerprint)}
                </SwiftUIText>
                <SwiftUIButton onPress={handleCopy}>
                  <HStack spacing={4}>
                    <Image systemName="doc.on.doc" size={13} />
                    <SwiftUIText modifiers={[font({ size: 13, weight: 'medium' })]}>
                      {copied ? t('common:action.copied') : t('common:action.copy')}
                    </SwiftUIText>
                  </HStack>
                </SwiftUIButton>
              </>
            )}
          </VStack>
        </VStack>
      </Section>
    );
  }

  return (
    <Section
      header={mode === 'trusted' ? <SwiftUIText>{pair('fingerprintLabel')}</SwiftUIText> : undefined}
      footer={footerText ? <SwiftUIText>{footerText}</SwiftUIText> : undefined}
    >
      <VStack
        alignment="center"
        spacing={10}
        modifiers={[frame({ maxWidth: Infinity }), padding({ vertical: 8 })]}
      >
        <VStack
          alignment="center"
          modifiers={[
            padding({ horizontal: 14, vertical: 10 }),
            background(
              PlatformColor('tertiarySystemFill'),
              shapes.roundedRectangle({ cornerRadius: 16 }),
            ),
          ]}
        >
          <RNHostView matchContents>
            <FingerprintCatSvg
              testID="fingerprint-cat-svg"
              fingerprint={fingerprint}
              size={mode === 'trusted' ? 76 : 104}
            />
          </RNHostView>
        </VStack>
        <SwiftUIText modifiers={[font({ size: 15, weight: 'semibold' }), multilineTextAlignment('center')]}>
          {mode === 'trusted' ? pair('cat.trustedTitle') : pair('cat.verifyPrompt')}
        </SwiftUIText>

        {showHex ? (
          <VStack
            alignment="center"
            spacing={8}
            modifiers={[
              frame({ maxWidth: Infinity }),
              padding({ horizontal: 14, vertical: 12 }),
              background(
                PlatformColor('tertiarySystemFill'),
                shapes.roundedRectangle({ cornerRadius: 12 }),
              ),
            ]}
          >
            <SwiftUIText
              testID={fingerprintTestID}
              modifiers={[
                font({ size: 17, weight: 'semibold', design: 'monospaced' }),
                multilineTextAlignment('center'),
              ]}
            >
              {formatFingerprintLines(fingerprint)}
            </SwiftUIText>
            <SwiftUIButton onPress={handleCopy}>
              <HStack spacing={4}>
                <Image systemName="doc.on.doc" size={13} />
                <SwiftUIText modifiers={[font({ size: 13, weight: 'medium' })]}>
                  {copied ? t('common:action.copied') : t('common:action.copy')}
                </SwiftUIText>
              </HStack>
            </SwiftUIButton>
          </VStack>
        ) : null}

        {deviceID ? (
          <SwiftUIText
            modifiers={[
              font({ size: 12, design: 'monospaced' }),
              foregroundStyle('secondary'),
              lineLimit(1),
              truncationMode('middle'),
            ]}
          >
            {pair('deviceID', { id: deviceID })}
          </SwiftUIText>
        ) : null}
      </VStack>

      {mode === 'verify' ? (
        <SettingsNavRow
          icon="number"
          iconColor={settingsTileColors.gray}
          title={showHex ? pair('cat.hideFullFingerprint') : pair('cat.fullFingerprint')}
          showsChevron={false}
          onPress={() => setShowHex((v) => !v)}
        />
      ) : null}
    </Section>
  );
}
