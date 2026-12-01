import { Alert, StyleSheet, View } from 'react-native';
import { useTranslation } from 'react-i18next';

import { AppButton, AppHost } from '@/components/ui';
import { useTheme } from '@/hooks/useTheme';

export function OnboardingPrivacyLink() {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const title = t('onboarding:guide.telemetry.privacyTitle');

  return (
    <View style={s.wrap}>
      <AppHost matchContents>
        <AppButton
          testID="onboarding-privacy-notice"
          title={title}
          variant="text"
          colors={{ contentColor: theme.colors.accent }}
          onPress={() =>
            Alert.alert(title, t('onboarding:guide.telemetry.privacyBody'), [
              { text: t('common:action.close') },
            ])
          }
        />
      </AppHost>
    </View>
  );
}

const s = StyleSheet.create({
  wrap: {
    alignItems: 'center',
  },
});
