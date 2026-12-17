import { useEffect, useState } from 'react';
import { type ColorValue, Pressable, StyleSheet, Text, View } from 'react-native';
import { Copy, Hash } from 'lucide-react-native';
import { useTranslation } from 'react-i18next';

import { unicEngineNative } from '@/engine/nativeModule';
import { useTheme } from '@/hooks/useTheme';
import { FingerprintCatSvg } from './FingerprintCatSvg';
import { fingerprintGroups } from './fingerprintCat';

export interface FingerprintVerifyPanelProps {
  fingerprint: string;
  snapshotKey?: string;
  mode?: 'verify' | 'trusted';
  compactFixedHeight?: boolean;
  surfaceColor?: ColorValue;
  fingerprintTestID?: string;
}

/**
 * Material 3 / React Native fingerprint verification panel:
 * shows the pixel cat and expands the eight-group fingerprint on demand.
 */
export function FingerprintVerifyPanel({
  fingerprint,
  snapshotKey,
  mode = 'verify',
  compactFixedHeight = false,
  surfaceColor,
  fingerprintTestID = 'devices-approve-fingerprint',
}: FingerprintVerifyPanelProps) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const c = theme.colors;
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);

  const [showHex, setShowHex] = useState(mode === 'trusted');
  const [checkedGroups, setCheckedGroups] = useState<Record<number, boolean>>({});
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    setShowHex(mode === 'trusted');
    setCheckedGroups({});
    setCopied(false);
  }, [fingerprint, snapshotKey, mode]);

  const groups = fingerprintGroups(fingerprint);
  const boxBg = surfaceColor ?? c.surfaceLow;

  const handleCopy = () => {
    void unicEngineNative.copyPlainText(fingerprint).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    });
  };

  const toggleGroup = (idx: number) => {
    setCheckedGroups((prev) => ({ ...prev, [idx]: !prev[idx] }));
  };

  if (compactFixedHeight && mode === 'verify') {
    return (
      <View style={[s.fixedContainer, { backgroundColor: boxBg }]}>
        <View style={[s.segmentedTrack, { backgroundColor: c.surfaceMid }]}>
          <Pressable
            onPress={() => setShowHex(false)}
            style={[s.segmentedBtn, !showHex ? { backgroundColor: c.surfaceLowest } : null]}
          >
            <Text style={[s.segmentedText, { color: !showHex ? c.textPrimary : c.textSecondary }]}>
              {pair('cat.pixelCatTab')}
            </Text>
          </Pressable>
          <Pressable
            testID="fingerprint-toggle-hex"
            onPress={() => setShowHex(true)}
            style={[s.segmentedBtn, showHex ? { backgroundColor: c.surfaceLowest } : null]}
          >
            <Text style={[s.segmentedText, { color: showHex ? c.textPrimary : c.textSecondary }]}>
              {pair('cat.fullFingerprint')}
            </Text>
          </Pressable>
        </View>

        <View style={s.fixedStage}>
          {!showHex ? (
            <View style={s.fixedCatWrap}>
              <FingerprintCatSvg
                testID="fingerprint-cat-svg"
                fingerprint={fingerprint}
                size={88}
              />
              <Text style={[s.fixedCaption, { color: c.textSecondary }]} numberOfLines={1}>
                {pair('cat.verifyPrompt')}
              </Text>
            </View>
          ) : (
            <View style={s.fixedHexWrap}>
              <View testID={fingerprintTestID} style={s.hexGrid}>
                {groups.map((grp, idx) => {
                  const checked = Boolean(checkedGroups[idx]);
                  return (
                    <Pressable
                      key={`${idx}-${grp}`}
                      onPress={() => toggleGroup(idx)}
                      style={[
                        s.hexCell,
                        s.fixedHexCell,
                        {
                          backgroundColor: checked ? c.successContainer : c.surfaceMid,
                          borderColor: checked ? c.success : c.separator,
                        },
                      ]}
                    >
                      <Text
                        style={[
                          s.hexCellText,
                          { color: checked ? c.success : c.textPrimary },
                        ]}
                      >
                        {grp}
                      </Text>
                    </Pressable>
                  );
                })}
              </View>
              <Pressable onPress={handleCopy} style={s.fixedCopyBtn}>
                <Copy size={13} color={c.accent as string} />
                <Text style={[s.toolChipText, { color: c.accent }]}>
                  {copied ? t('common:action.copied') : t('common:action.copy')}
                </Text>
              </Pressable>
            </View>
          )}
        </View>
      </View>
    );
  }

  return (
    <View style={[s.container, { backgroundColor: boxBg }]}>
      <View style={s.catHero}>
        <View style={[s.catStage, { backgroundColor: c.surfaceMid }]}>
          <FingerprintCatSvg
            testID="fingerprint-cat-svg"
            fingerprint={fingerprint}
            size={mode === 'trusted' ? 76 : 104}
          />
        </View>
        <Text style={[s.catTitle, { color: c.textPrimary }]}>
          {mode === 'trusted' ? pair('cat.trustedTitle') : pair('cat.verifyPrompt')}
        </Text>
      </View>

      {mode === 'verify' ? (
        <View style={s.toolRow}>
          <Pressable
            testID="fingerprint-toggle-hex"
            onPress={() => setShowHex((v) => !v)}
            style={[
              s.toolChip,
              { backgroundColor: showHex ? c.accentContainer : c.surfaceMid },
            ]}
          >
            <Hash size={14} color={(showHex ? c.accent : c.textPrimary) as string} />
            <Text style={[s.toolChipText, { color: showHex ? c.accent : c.textPrimary }]}>
              {showHex ? pair('cat.hideFullFingerprint') : pair('cat.fullFingerprint')}
            </Text>
          </Pressable>
          {showHex ? (
            <Pressable
              onPress={handleCopy}
              style={[s.toolChip, { backgroundColor: c.surfaceMid }]}
            >
              <Copy size={14} color={c.accent as string} />
              <Text style={[s.toolChipText, { color: c.accent }]}>
                {copied ? t('common:action.copied') : t('common:action.copy')}
              </Text>
            </Pressable>
          ) : null}
        </View>
      ) : null}

      {showHex ? (
        <View testID={fingerprintTestID} style={s.hexGrid}>
          {groups.map((grp, idx) => {
            const checked = Boolean(checkedGroups[idx]);
            return (
              <Pressable
                key={`${idx}-${grp}`}
                onPress={() => toggleGroup(idx)}
                style={[
                  s.hexCell,
                  {
                    backgroundColor: checked ? c.successContainer : c.surfaceMid,
                    borderColor: checked ? c.success : c.separator,
                  },
                ]}
              >
                <Text
                  style={[
                    s.hexCellText,
                    { color: checked ? c.success : c.textPrimary },
                  ]}
                >
                  {grp}
                </Text>
              </Pressable>
            );
          })}
        </View>
      ) : null}

      {mode === 'trusted' ? (
        <View style={s.toolRow}>
          <Pressable
            onPress={handleCopy}
            style={[s.toolChip, { backgroundColor: c.surfaceMid }]}
          >
            <Copy size={14} color={c.accent as string} />
            <Text style={[s.toolChipText, { color: c.accent }]}>
              {copied ? t('common:action.copied') : t('common:action.copy')}
            </Text>
          </Pressable>
        </View>
      ) : null}
    </View>
  );
}

const s = StyleSheet.create({
  container: {
    borderRadius: 14,
    padding: 14,
    gap: 12,
  },
  catHero: {
    alignItems: 'center',
    gap: 8,
  },
  catStage: {
    borderRadius: 18,
    paddingHorizontal: 14,
    paddingVertical: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  catTitle: {
    fontSize: 15,
    fontWeight: '600',
    textAlign: 'center',
  },
  toolRow: {
    flexDirection: 'row',
    justifyContent: 'center',
    flexWrap: 'wrap',
    gap: 8,
  },
  toolChip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    borderRadius: 99,
    paddingHorizontal: 12,
    paddingVertical: 7,
  },
  toolChipText: {
    fontSize: 12,
    fontWeight: '600',
  },
  hexGrid: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: 6,
  },
  hexCell: {
    width: '23%',
    flexGrow: 1,
    borderRadius: 10,
    borderWidth: 1,
    paddingVertical: 8,
    alignItems: 'center',
  },
  hexCellText: {
    fontSize: 13,
    fontWeight: '700',
    fontVariant: ['tabular-nums'],
  },
  fixedContainer: {
    borderRadius: 16,
    paddingHorizontal: 12,
    paddingVertical: 10,
    height: 174,
    alignItems: 'center',
    justifyContent: 'space-between',
  },
  segmentedTrack: {
    flexDirection: 'row',
    borderRadius: 99,
    padding: 2,
    gap: 2,
  },
  segmentedBtn: {
    borderRadius: 99,
    paddingHorizontal: 12,
    paddingVertical: 4,
  },
  segmentedText: {
    fontSize: 12,
    fontWeight: '600',
  },
  fixedStage: {
    flex: 1,
    width: '100%',
    justifyContent: 'center',
    alignItems: 'center',
  },
  fixedCatWrap: {
    alignItems: 'center',
    gap: 6,
  },
  fixedCaption: {
    fontSize: 12,
    fontWeight: '500',
    textAlign: 'center',
  },
  fixedHexWrap: {
    width: '100%',
    alignItems: 'center',
    gap: 6,
  },
  fixedHexCell: {
    paddingVertical: 6,
  },
  fixedCopyBtn: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 5,
    paddingVertical: 2,
    paddingHorizontal: 8,
  },
});
