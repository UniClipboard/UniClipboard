import { useTranslation } from 'react-i18next';
import { SettingsSectionItem } from '../SettingsSectionItem';
import { useExternalAccess } from '../useExternalAccess';
import type { AndroidSettingFieldEdit } from './SettingsFieldDialog';
import { SettingsListRow } from './SettingsListRow';
import { SettingsSwitchRow } from './SettingsSwitchRow';

export function ExternalAccessSection({ onEdit }: { onEdit: (edit: AndroidSettingFieldEdit) => void }) {
  const { t } = useTranslation();
  const api = useExternalAccess(onEdit);
  return (
    <>
      <SettingsSectionItem variant="grouped" title={t('settings:category.externalAccess')} footer={t('settings:external.summary')}>
        {api.toggles.map(row => (
          <SettingsSwitchRow key={row.key} testID={'external-' + row.key} title={row.label}
            disabled={!api.ready} value={row.value} onValueChange={row.change} />
        ))}
        <SettingsListRow testID="external-status" title={t('settings:external.refresh')}
          description={api.status} descriptionMinLines={2} onPress={api.refresh} />
      </SettingsSectionItem>
      <SettingsSectionItem variant="grouped" footer={t('settings:external.warning')}>
        {api.rows.map(row => (
          <SettingsListRow key={row.key} testID={'external-' + row.key} title={row.title}
            description={row.detail} disabled={!api.ready} onPress={row.press} />
        ))}
        {api.token ? <SettingsListRow title={t('settings:external.token')} description={api.token} /> : null}
      </SettingsSectionItem>
    </>
  );
}
