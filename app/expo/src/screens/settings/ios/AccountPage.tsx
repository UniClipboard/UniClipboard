import { useEffect } from 'react';
import { Alert } from 'react-native';
import { Section, Text as SwiftUIText } from '@expo/ui/swift-ui';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { IosSheetForm, IosSheetPage } from '@/components/ui';
import { cloudStatusLabel } from '@/lib/cloudAuth';
import { useCloudStore } from '@/stores/cloudStore';
import { useMessageStore } from '@/stores/messageStore';
import { SettingsNavRow, statusGreen, statusOrange } from './common';

export function AccountPage({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const cloud = useCloudStore(
    useShallow((s) => ({
      status: s.status,
      busy: s.busy,
      deleting: s.deleting,
      hydrate: s.hydrate,
      signIn: s.signIn,
      signOut: s.signOut,
      deleteAccount: s.deleteAccount,
    }))
  );

  useEffect(() => {
    void cloud.hydrate();
  }, [cloud.hydrate]);

  const email = cloudStatusLabel(cloud.status);
  const isSignedIn = Boolean(cloud.status?.signed_in);
  const isReauthRequired = Boolean(cloud.status?.reauth_required);
  const deviceName = cloud.status?.device_name?.trim() || '';

  const handleReauth = () => {
    if (cloud.busy) return;
    void cloud
      .signIn()
      .then(() =>
        Alert.alert(
          t('settings:live.cloudSignInSuccessTitle'),
          t('settings:live.cloudSignInSuccessBody')
        )
      )
      .catch((error) =>
        Alert.alert(
          t('settings:live.cloudSignInFailed'),
          error instanceof Error ? error.message : undefined
        )
      );
  };

  const handleSignOut = () => {
    if (cloud.busy) return;
    Alert.alert(
      t('settings:live.cloudSignOutConfirmTitle'),
      t('settings:live.cloudSignOutConfirmBody'),
      [
        { text: t('common:action.cancel'), style: 'cancel' },
        {
          text: t('settings:live.cloudSignOut'),
          style: 'destructive',
          onPress: () => {
            void cloud
              .signOut()
              .then(() => {
                onClose();
              })
              .catch((error) =>
                Alert.alert(
                  t('settingsStorage:setFailed'),
                  error instanceof Error ? error.message : undefined
                )
              );
          },
        },
      ]
    );
  };

  const executeDeleteAccount = () => {
    if (cloud.busy) return;
    void cloud
      .deleteAccount()
      .then(() => {
        useMessageStore
          .getState()
          .showMessage(t('settings:live.cloudDeleteAccountSuccess'), 'success');
        onClose();
      })
      .catch(() => {
        const nextStatus = useCloudStore.getState().status;
        const message = nextStatus?.reauth_required
          ? t('settings:live.cloudDeleteAccountReauthFailed')
          : t('settings:live.cloudDeleteAccountFailed');
        Alert.alert(t('settings:live.cloudDeleteAccount'), message);
      });
  };

  const handleDeleteAccount = () => {
    if (cloud.busy || !isSignedIn) return;
    // First confirmation: Cancel on the left, Continue (destructive) on the right.
    Alert.alert(
      t('settings:live.cloudDeleteConfirm1Title'),
      t('settings:live.cloudDeleteConfirm1Body', { email }),
      [
        { text: t('common:action.cancel'), style: 'cancel' },
        {
          text: t('settings:live.cloudDeleteConfirm1Action'),
          style: 'destructive',
          onPress: () => {
            // Second confirmation: Delete permanently (destructive) on the left, Cancel on the right.
            // Use style: 'default' for Cancel so UIKit does not force it back to the left slot.
            Alert.alert(
              t('settings:live.cloudDeleteConfirm2Title'),
              t('settings:live.cloudDeleteConfirm2Body', { email }),
              [
                {
                  text: t('settings:live.cloudDeleteConfirm2Action'),
                  style: 'destructive',
                  onPress: executeDeleteAccount,
                },
                { text: t('common:action.cancel'), style: 'default' },
              ]
            );
          },
        },
      ]
    );
  };

  return (
    <IosSheetPage title={t('settings:category.account')}>
      <IosSheetForm>
        <Section
          header={<SwiftUIText>{t('settings:category.account')}</SwiftUIText>}
          footer={
            isReauthRequired ? (
              <SwiftUIText>{t('settings:live.cloudReauthRequiredDesc')}</SwiftUIText>
            ) : undefined
          }
        >
          <SettingsNavRow
            testID="cloud-account-email"
            title={t('settings:live.cloudAccountEmail')}
            value={email}
            readOnly
          />
          <SettingsNavRow
            testID="cloud-account-status"
            title={t('settings:live.cloudAccountStatus')}
            value={
              isSignedIn
                ? t('settings:live.cloudSignedIn')
                : t('settings:live.cloudReauthRequired')
            }
            valueColor={isSignedIn ? statusGreen : statusOrange}
            readOnly
          />
          {deviceName ? (
            <SettingsNavRow
              testID="cloud-account-device"
              title={t('settings:live.cloudAccountDevice')}
              value={deviceName}
              readOnly
            />
          ) : null}
          {isReauthRequired ? (
            <SettingsNavRow
              testID="cloud-reauth"
              title={
                cloud.busy
                  ? t('settings:live.cloudSigningIn')
                  : t('settings:live.cloudReauthAction')
              }
              showsChevron={!cloud.busy}
              disabled={cloud.busy}
              onPress={handleReauth}
            />
          ) : null}
        </Section>

        <Section>
          <SettingsNavRow
            testID="cloud-sign-out"
            title={t('settings:live.cloudSignOut')}
            showsChevron={false}
            disabled={cloud.busy}
            onPress={handleSignOut}
          />
        </Section>

        <Section
          header={<SwiftUIText>{t('settings:live.cloudDangerZone')}</SwiftUIText>}
          footer={
            <SwiftUIText>
              {isReauthRequired
                ? t('settings:live.cloudDeleteAccountReauthHint')
                : t('settings:live.cloudDangerZoneFooter')}
            </SwiftUIText>
          }
        >
          <SettingsNavRow
            testID="cloud-delete-account"
            title={
              cloud.deleting
                ? t('settings:live.cloudDeleteAccountPending')
                : t('settings:live.cloudDeleteAccount')
            }
            destructive
            showsChevron={false}
            disabled={cloud.busy || !isSignedIn}
            onPress={handleDeleteAccount}
          />
        </Section>
      </IosSheetForm>
    </IosSheetPage>
  );
}
