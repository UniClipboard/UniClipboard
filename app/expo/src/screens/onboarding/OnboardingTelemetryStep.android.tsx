import { ScrollView, StyleSheet, Text, View } from 'react-native';
import { useTranslation } from 'react-i18next';
import { BarChart3, Lock, ShieldCheck } from 'lucide-react-native';

import { AppButton, AppHost } from '@/components/ui';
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
      circleBg: c.accentContainer,
      iconColor: c.onAccentContainer as string,
    },
    {
      key: 'clipboard',
      Icon: Lock,
      circleBg: c.successContainer,
      iconColor: c.onSuccessContainer as string,
    },
  ] as const;

  return (
    <>
      <ScrollView
        contentContainerStyle={s.scrollContent}
        showsVerticalScrollIndicator={false}
      >
        <View style={s.hero}>
          <View
            style={[s.emblem, { backgroundColor: c.accentContainer }]}
            accessibilityElementsHidden
            importantForAccessibility="no-hide-descendants"
          >
            <ShieldCheck size={32} strokeWidth={2} color={c.onAccentContainer as string} />
          </View>
          <Text accessibilityRole="header" style={[s.title, { color: c.textPrimary }]}>
            {t('onboarding:guide.telemetry.title')}
          </Text>
          <Text style={[s.subtitle, { color: c.textSecondary }]}>
            {t('onboarding:guide.telemetry.body')}
          </Text>
        </View>

        <View style={s.segmentedList}>
          {rows.map(({ key, Icon, circleBg, iconColor }, index) => {
            const isFirst = index === 0;
            const isLast = index === rows.length - 1;
            return (
              <View
                key={key}
                style={[
                  s.segmentedRow,
                  {
                    backgroundColor: c.surfaceMid,
                    borderTopLeftRadius: isFirst ? 24 : 6,
                    borderTopRightRadius: isFirst ? 24 : 6,
                    borderBottomLeftRadius: isLast ? 24 : 6,
                    borderBottomRightRadius: isLast ? 24 : 6,
                  },
                ]}
              >
                <View
                  style={[s.iconCircle, { backgroundColor: circleBg }]}
                  accessibilityElementsHidden
                  importantForAccessibility="no-hide-descendants"
                >
                  <Icon size={20} strokeWidth={2} color={iconColor} />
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
            );
          })}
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
              <AppButton
                testID={share ? 'onboarding-telemetry-accept' : 'onboarding-telemetry-decline'}
                title={t(
                  share ? 'onboarding:guide.telemetry.accept' : 'onboarding:guide.telemetry.decline',
                )}
                variant="tonal"
                fullWidth
                size="large"
                colors={{ containerColor: c.accentContainer, contentColor: c.onAccentContainer }}
                disabled={finishing}
                onPress={() => onChoose(share)}
              />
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
    paddingTop: 10,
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
    borderRadius: 24,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 18,
  },
  title: {
    fontSize: 26,
    lineHeight: 33,
    fontWeight: '700',
    textAlign: 'center',
  },
  subtitle: {
    fontSize: 14.5,
    lineHeight: 21,
    textAlign: 'center',
    marginTop: 8,
    maxWidth: 312,
  },
  segmentedList: {
    gap: 3,
  },
  segmentedRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 14,
    paddingHorizontal: 18,
    paddingVertical: 16,
    minHeight: 76,
  },
  iconCircle: {
    width: 42,
    height: 42,
    borderRadius: 21,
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
    marginTop: 14,
  },
  footer: {
    paddingHorizontal: 20,
    paddingTop: 10,
    paddingBottom: 16,
    alignSelf: 'center',
    width: '100%',
    maxWidth: 460,
    gap: 12,
  },
  note: {
    fontSize: 13,
    lineHeight: 18.5,
    textAlign: 'center',
    paddingHorizontal: 8,
  },
  errorText: {
    fontSize: 13.5,
    textAlign: 'center',
  },
  actions: {
    gap: 10,
  },
  actionHost: {
    minHeight: 56,
    width: '100%',
  },
});
