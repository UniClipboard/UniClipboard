import { StyleSheet, View } from 'react-native';
import { Link, Text } from '@expo/ui/swift-ui';
import { font, foregroundStyle } from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';

import { AppHost } from '@/components/ui';
import { useTheme } from '@/hooks/useTheme';
import { IOS_PRIVACY_POLICY_URL } from '@/lib/privacyPolicy';

export function OnboardingPrivacyLink() {
  const { t } = useTranslation('settings');
  const { theme } = useTheme();

  return (
    <View style={s.wrap}>
      <AppHost matchContents>
        <Link destination={IOS_PRIVACY_POLICY_URL} testID="onboarding-privacy-policy">
          <Text
            modifiers={[
              font({ size: 15, weight: 'medium' }),
              foregroundStyle(theme.colors.info),
            ]}
          >
            {t('ios.about.privacyPolicy')}
          </Text>
        </Link>
      </AppHost>
    </View>
  );
}

const s = StyleSheet.create({
  wrap: {
    alignItems: 'center',
  },
});
