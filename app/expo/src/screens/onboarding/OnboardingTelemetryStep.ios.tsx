import { ScrollView, StyleSheet, Text, View } from 'react-native';
import { Button, HStack, Spacer, Text as SwiftUIText } from '@expo/ui/swift-ui';
import {
  buttonBorderShape,
  buttonStyle,
  controlSize,
  disabled as disabledModifier,
  font,
  foregroundStyle,
  frame,
  tint,
} from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';
import { BarChart3, Lock, ShieldCheck } from 'lucide-react-native';

import { AppHost } from '@/components/ui';
import { useTheme } from '@/hooks/useTheme';
import { OnboardingPrivacyLink } from './OnboardingPrivacyLink';
import type { OnboardingTelemetryStepProps } from './OnboardingTelemetryStep.types';

export function OnboardingTelemetryStep({
  finishing,
  error,
  onChoose,
}: OnboardingTelemetryStepProps) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const c = theme.colors;

  const rows = [
    {
      key: 'shared',
      Icon: BarChart3,
      tileBg: c.infoContainer,
      iconColor: c.info as string,
    },
    {
      key: 'clipboard',
      Icon: Lock,
      tileBg: c.successContainer,
      iconColor: c.success as string,
    },
  ] as const;

  const buttonModifiers = [
    buttonStyle('bordered'),
    tint(c.info),
    foregroundStyle(c.info),
    controlSize('large'),
    buttonBorderShape('capsule'),
    frame({ maxWidth: Infinity }),
    ...(finishing ? [disabledModifier(true)] : []),
  ];

  return (
    <>
      <ScrollView
        contentContainerStyle={s.scrollContent}
        showsVerticalScrollIndicator={false}
      >
        <View style={s.hero}>
          <View
            style={[
              s.emblem,
              {
                backgroundColor: c.infoContainer,
                borderColor: c.infoContainerBorder,
              },
            ]}
            accessibilityElementsHidden
            importantForAccessibility="no-hide-descendants"
          >
            <ShieldCheck size={32} strokeWidth={2} color={c.info as string} />
          </View>
          <Text accessibilityRole="header" style={[s.title, { color: c.textPrimary }]}>
            {t('onboarding:guide.telemetry.title')}
          </Text>
          <Text style={[s.subtitle, { color: c.textSecondary }]}>
            {t('onboarding:guide.telemetry.body')}
          </Text>
        </View>

        <View
          style={[
            s.card,
            {
              backgroundColor: c.surfaceLowest,
              borderColor: c.separator,
            },
          ]}
        >
          {rows.map(({ key, Icon, tileBg, iconColor }, index) => (
            <View key={key}>
              {index > 0 ? (
                <View style={[s.divider, { backgroundColor: c.separator }]} />
              ) : null}
              <View style={s.row}>
                <View
                  style={[s.iconTile, { backgroundColor: tileBg }]}
                  accessibilityElementsHidden
                  importantForAccessibility="no-hide-descendants"
                >
                  <Icon size={18} strokeWidth={2} color={iconColor} />
                </View>
                <View style={s.rowBody}>
                  <Text style={[s.rowTitle, { color: c.textPrimary }]}>
                    {t(`onboarding:guide.telemetry.${key}Title`)}
                  </Text>
                  <Text style={[s.rowSub, { color: c.textSecondary }]}>
                    {t(`onboarding:guide.telemetry.${key}Body`)}
                  </Text>
                </View>
              </View>
            </View>
          ))}
        </View>

        <View style={s.linkWrap}>
          <OnboardingPrivacyLink />
        </View>
      </ScrollView>

      <View style={s.footer}>
        <Text style={[s.note, { color: c.textSecondary }]}>
          {t('onboarding:guide.telemetry.settingsNote')}
        </Text>
        {error ? (
          <Text accessibilityRole="alert" style={[s.errorText, { color: c.error }]}>
            {error}
          </Text>
        ) : null}
        <View style={s.actions}>
          {([true, false] as const).map((share) => (
            <AppHost
              key={String(share)}
              style={s.actionHost}
              matchContents={{ vertical: true }}
            >
              <Button
                testID={share ? 'onboarding-telemetry-accept' : 'onboarding-telemetry-decline'}
                onPress={() => onChoose(share)}
                modifiers={buttonModifiers}
              >
                <HStack modifiers={[frame({ maxWidth: Infinity, minHeight: 28 })]}>
                  <Spacer />
                  <SwiftUIText modifiers={[font({ size: 17, weight: 'semibold' })]}>
                    {t(
                      share
                        ? 'onboarding:guide.telemetry.accept'
                        : 'onboarding:guide.telemetry.decline',
                    )}
                  </SwiftUIText>
                  <Spacer />
                </HStack>
              </Button>
            </AppHost>
          ))}
        </View>
      </View>
    </>
  );
}

const s = StyleSheet.create({
  scrollContent: {
    flexGrow: 1,
    paddingHorizontal: 20,
    paddingTop: 12,
    paddingBottom: 24,
    alignSelf: 'center',
    width: '100%',
    maxWidth: 460,
  },
  hero: {
    alignItems: 'center',
    paddingTop: 14,
    paddingBottom: 28,
  },
  emblem: {
    width: 68,
    height: 68,
    borderRadius: 20,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 18,
  },
  title: {
    fontSize: 28,
    lineHeight: 34,
    fontWeight: '700',
    letterSpacing: -0.4,
    textAlign: 'center',
  },
  subtitle: {
    fontSize: 15,
    lineHeight: 22,
    textAlign: 'center',
    marginTop: 8,
    maxWidth: 304,
  },
  card: {
    borderRadius: 18,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  divider: {
    height: StyleSheet.hairlineWidth,
    marginLeft: 66,
  },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 14,
    paddingHorizontal: 16,
    paddingVertical: 16,
  },
  iconTile: {
    width: 36,
    height: 36,
    borderRadius: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  rowBody: {
    flex: 1,
    gap: 2,
  },
  rowTitle: {
    fontSize: 15.5,
    lineHeight: 21,
    fontWeight: '600',
  },
  rowSub: {
    fontSize: 13.5,
    lineHeight: 19,
  },
  linkWrap: {
    alignItems: 'center',
    marginTop: 18,
  },
  footer: {
    paddingHorizontal: 20,
    paddingTop: 10,
    paddingBottom: 14,
    alignSelf: 'center',
    width: '100%',
    maxWidth: 460,
    gap: 12,
  },
  note: {
    fontSize: 12.5,
    lineHeight: 18,
    textAlign: 'center',
    paddingHorizontal: 12,
  },
  errorText: {
    fontSize: 13.5,
    textAlign: 'center',
  },
  actions: {
    gap: 10,
  },
  actionHost: {
    minHeight: 50,
    width: '100%',
  },
});
