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
    <AppHost matchContents>
      <Link destination={IOS_PRIVACY_POLICY_URL} testID="onboarding-privacy-policy">
        <Text modifiers={[font({ size: 14, weight: 'semibold' }), foregroundStyle(theme.colors.accent)]}>
          {t('ios.about.privacyPolicy')}
        </Text>
      </Link>
    </AppHost>
  );
}
