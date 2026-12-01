/**
 * 账号二级页(Android) — M3 Expressive 分组列表：
 * 账号信息（邮箱 / 状态 / 当前设备 / 需重新授权时显示重新登录）→ 退出登录（二次确认）
 * → 危险操作区（删除账号：两次确认，第一次确认在右，第二次确认在左）。
 */
import { memo, useEffect, useState } from 'react';
import { Alert } from 'react-native';
import {
  AlertDialog,
  Column,
  Spacer,
  Text as ComposeText,
  TextButton,
  useMaterialColors,
} from '@expo/ui/jetpack-compose';
import { fillMaxWidth, height as heightModifier } from '@expo/ui/jetpack-compose/modifiers';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { useTheme } from '@/hooks/useTheme';
import { cloudStatusLabel } from '@/lib/cloudAuth';
import { useCloudStore } from '@/stores/cloudStore';
import { useMessageStore } from '@/stores/messageStore';
import { SettingsSectionItem } from '../SettingsSectionItem';
import { SettingsListRow } from './SettingsListRow';

export const AccountSection = memo(function AccountSection({
  onClose,
}: {
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const colors = useMaterialColors();
  const { theme } = useTheme();
  const [showSignOutDialog, setShowSignOutDialog] = useState(false);
  const [deleteStep, setDeleteStep] = useState<0 | 1 | 2>(0);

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

  const confirmSignOut = () => {
    setShowSignOutDialog(false);
    if (cloud.busy) return;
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
  };

  const executeDeleteAccount = () => {
    setDeleteStep(0);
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

  return (
    <Column modifiers={[fillMaxWidth()]}>
      {/* ── 账号信息 ── */}
      <SettingsSectionItem
        variant="grouped"
        title={t('settings:category.account')}
        footer={isReauthRequired ? t('settings:live.cloudReauthRequiredDesc') : undefined}
      >
        <SettingsListRow
          key="cloud-account-email"
          testID="cloud-account-email"
          title={t('settings:live.cloudAccountEmail')}
          description={email}
          trailing="none"
        />
        <SettingsListRow
          key="cloud-account-status"
          testID="cloud-account-status"
          title={t('settings:live.cloudAccountStatus')}
          trailing={{
            text: isSignedIn
              ? t('settings:live.cloudSignedIn')
              : t('settings:live.cloudReauthRequired'),
            color: isSignedIn ? undefined : (theme.colors.warning as string),
          }}
        />
        {deviceName ? (
          <SettingsListRow
            key="cloud-account-device"
            testID="cloud-account-device"
            title={t('settings:live.cloudAccountDevice')}
            description={deviceName}
            trailing="none"
          />
        ) : null}
        {isReauthRequired ? (
          <SettingsListRow
            key="cloud-reauth"
            testID="cloud-reauth"
            title={
              cloud.busy
                ? t('settings:live.cloudSigningIn')
                : t('settings:live.cloudReauthAction')
            }
            trailing={cloud.busy ? 'none' : 'chevron'}
            disabled={cloud.busy}
            onPress={handleReauth}
          />
        ) : null}
      </SettingsSectionItem>

      <Spacer modifiers={[heightModifier(16)]} />

      {/* ── 会话操作 ── */}
      <SettingsSectionItem
        variant="grouped"
        dialogs={
          showSignOutDialog ? (
            <AlertDialog onDismissRequest={() => setShowSignOutDialog(false)}>
              <AlertDialog.Title>
                <ComposeText>{t('settings:live.cloudSignOutConfirmTitle')}</ComposeText>
              </AlertDialog.Title>
              <AlertDialog.Text>
                <ComposeText>{t('settings:live.cloudSignOutConfirmBody')}</ComposeText>
              </AlertDialog.Text>
              <AlertDialog.DismissButton>
                <TextButton onClick={() => setShowSignOutDialog(false)}>
                  <ComposeText>{t('common:action.cancel')}</ComposeText>
                </TextButton>
              </AlertDialog.DismissButton>
              <AlertDialog.ConfirmButton>
                <TextButton onClick={confirmSignOut}>
                  <ComposeText color={colors.error}>{t('settings:live.cloudSignOut')}</ComposeText>
                </TextButton>
              </AlertDialog.ConfirmButton>
            </AlertDialog>
          ) : undefined
        }
      >
        <SettingsListRow
          key="cloud-sign-out"
          testID="cloud-sign-out"
          title={t('settings:live.cloudSignOut')}
          disabled={cloud.busy}
          trailing="none"
          onPress={() => setShowSignOutDialog(true)}
        />
      </SettingsSectionItem>

      <Spacer modifiers={[heightModifier(16)]} />

      {/* ── 危险操作区 ── */}
      <SettingsSectionItem
        variant="grouped"
        title={t('settings:live.cloudDangerZone')}
        footer={
          isReauthRequired
            ? t('settings:live.cloudDeleteAccountReauthHint')
            : t('settings:live.cloudDangerZoneFooter')
        }
        dialogs={
          deleteStep === 1 ? (
            // First confirmation: Cancel on the left (DismissButton), Continue on the right (ConfirmButton).
            <AlertDialog onDismissRequest={() => setDeleteStep(0)}>
              <AlertDialog.Title>
                <ComposeText>{t('settings:live.cloudDeleteConfirm1Title')}</ComposeText>
              </AlertDialog.Title>
              <AlertDialog.Text>
                <ComposeText>
                  {t('settings:live.cloudDeleteConfirm1Body', { email })}
                </ComposeText>
              </AlertDialog.Text>
              <AlertDialog.DismissButton>
                <TextButton onClick={() => setDeleteStep(0)}>
                  <ComposeText>{t('common:action.cancel')}</ComposeText>
                </TextButton>
              </AlertDialog.DismissButton>
              <AlertDialog.ConfirmButton>
                <TextButton onClick={() => setDeleteStep(2)}>
                  <ComposeText color={colors.error}>
                    {t('settings:live.cloudDeleteConfirm1Action')}
                  </ComposeText>
                </TextButton>
              </AlertDialog.ConfirmButton>
            </AlertDialog>
          ) : deleteStep === 2 ? (
            // Second confirmation: Delete permanently on the left (DismissButton), Cancel on the right (ConfirmButton).
            <AlertDialog onDismissRequest={() => setDeleteStep(0)}>
              <AlertDialog.Title>
                <ComposeText>{t('settings:live.cloudDeleteConfirm2Title')}</ComposeText>
              </AlertDialog.Title>
              <AlertDialog.Text>
                <ComposeText>
                  {t('settings:live.cloudDeleteConfirm2Body', { email })}
                </ComposeText>
              </AlertDialog.Text>
              <AlertDialog.DismissButton>
                <TextButton onClick={executeDeleteAccount}>
                  <ComposeText color={colors.error}>
                    {t('settings:live.cloudDeleteConfirm2Action')}
                  </ComposeText>
                </TextButton>
              </AlertDialog.DismissButton>
              <AlertDialog.ConfirmButton>
                <TextButton onClick={() => setDeleteStep(0)}>
                  <ComposeText>{t('common:action.cancel')}</ComposeText>
                </TextButton>
              </AlertDialog.ConfirmButton>
            </AlertDialog>
          ) : undefined
        }
      >
        <SettingsListRow
          key="cloud-delete-account"
          testID="cloud-delete-account"
          title={
            cloud.deleting
              ? t('settings:live.cloudDeleteAccountPending')
              : t('settings:live.cloudDeleteAccount')
          }
          description={t('settings:live.cloudDeleteAccountDesc')}
          destructive
          disabled={cloud.busy || !isSignedIn}
          trailing="none"
          onPress={() => setDeleteStep(1)}
        />
      </SettingsSectionItem>
    </Column>
  );
});
