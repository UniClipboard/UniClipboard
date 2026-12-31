import { Section, Text } from '@expo/ui/swift-ui';
import { disabled } from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';
import { IosSheetForm, IosSheetPage } from '@/components/ui';
import { useExternalAccess } from '../useExternalAccess';
import { SettingsNavRow, SettingsToggle } from './common';
import type { IosSettingFieldEdit } from './types';

export function ExternalAccessPage({ onEdit }: { onEdit: (edit: IosSettingFieldEdit) => void }) {
  const { t } = useTranslation();
  const api = useExternalAccess(onEdit);
  return (
    <IosSheetPage title={t('settings:category.externalAccess')}>
      <IosSheetForm>
        <Section footer={<Text>{t('settings:external.summary')}</Text>}>
          {api.toggles.map(row => (
            <SettingsToggle key={row.key} testID={'external-' + row.key} label={row.label}
              modifiers={[disabled(!api.ready)]} isOn={row.value} onIsOnChange={row.change} />
          ))}
          <SettingsNavRow testID="external-status" title={t('settings:external.refresh')}
            subtitle={api.status} subtitleLines={2} showsChevron={false} onPress={api.refresh} />
        </Section>
        <Section footer={<Text>{t('settings:external.warning')}</Text>}>
          {api.rows.map(row => (
            <SettingsNavRow key={row.key} testID={'external-' + row.key} title={row.title}
              value={row.detail} disabled={!api.ready} onPress={row.press} />
          ))}
          {api.token ? <Text>{api.token}</Text> : null}
        </Section>
      </IosSheetForm>
    </IosSheetPage>
  );
}
