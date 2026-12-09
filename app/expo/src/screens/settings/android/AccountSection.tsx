/**
 * 账号二级页(Android) — M3 Expressive 分组列表：
 * 账号信息（邮箱 / 状态 / 当前设备 / 需重新授权时显示重新登录）→ 退出登录（二次确认）
 * → 默认折叠的危险操作区（删除账号：两次确认，第一次确认在右，第二次确认在左）。
 */
import { memo, useEffect, useState } from 'react';
import { Alert } from 'react-native';
import {
  AlertDialog,
  Box,
  Column,
  Row,
  Spacer,
  Text as ComposeText,
  TextButton,
  useMaterialColors,
} from '@expo/ui/jetpack-compose';
import {
  background,
  clip,
  fillMaxHeight,
  fillMaxWidth,
  height as heightModifier,
  Shapes,
  size,
  weight,
} from '@expo/ui/jetpack-compose/modifiers';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { openWebLink } from '@/engine/historyActions';
import { useEngineStore } from '@/engine/store';
import { useTheme } from '@/hooks/useTheme';
import { cloudStatusLabel } from '@/lib/cloudAuth';
import {
  cloudUsageManageUrl,
  computeRelayQuotaMetrics,
  formatRelayBytes,
  formatRelayResetTime,
} from '@/lib/relayQuota';
import { useCloudStore } from '@/stores/cloudStore';
import { useMessageStore } from '@/stores/messageStore';
import { SettingsSectionItem } from '../SettingsSectionItem';
import { SettingsHeroCard } from './SettingsHeroCard';
import { SettingsListRow } from './SettingsListRow';

const QUOTA_TOTAL_STYLE = { typography: 'headlineMedium' } as const;
const QUOTA_PCT_STYLE = { typography: 'labelLarge' } as const;
const QUOTA_LEGEND_STYLE = { typography: 'labelMedium' } as const;
const QUOTA_BAR_HEIGHT = 12;
const QUOTA_BAR_GAP = 3;

export const AccountSection = memo(function AccountSection({
  onClose,
}: {
  onClose: () => void;
}) {
  const { t, i18n } = useTranslation();
  const colors = useMaterialColors();
  const { theme } = useTheme();
  const [showSignOutDialog, setShowSignOutDialog] = useState(false);
  const [dangerZoneExpanded, setDangerZoneExpanded] = useState(false);
  const [deleteStep, setDeleteStep] = useState<0 | 1 | 2>(0);
  const relayUrl = useEngineStore((s) => s.snapshot?.settings.value.sync.relay?.url?.trim() ?? '');

  const cloud = useCloudStore(
    useShallow((s) => ({
      status: s.status,
      busy: s.busy,
      deleting: s.deleting,
      usage: s.usage,
      usageLoading: s.usageLoading,
      usageError: s.usageError,
      hydrate: s.hydrate,
      refreshUsage: s.refreshUsage,
      signIn: s.signIn,
      signOut: s.signOut,
      deleteAccount: s.deleteAccount,
    }))
  );

  useEffect(() => {
    void cloud.hydrate().then(() => {
      void useCloudStore.getState().refreshUsage(false);
    });
  }, [cloud.hydrate]);

  const email = cloudStatusLabel(cloud.status);
  const isSignedIn = Boolean(cloud.status?.signed_in);
  const isReauthRequired = Boolean(cloud.status?.reauth_required);
  const deviceName = cloud.status?.device_name?.trim() || '';
  const isOfficialRelay = !relayUrl;
  const usageMetrics =
    cloud.usage && cloud.usage.quota_bytes > 0 ? computeRelayQuotaMetrics(cloud.usage) : null;
  const resetText = formatRelayResetTime(cloud.usage?.period_end, i18n.language);
  const usedBarColor =
    usageMetrics?.level === 'err'
      ? colors.error
      : usageMetrics?.level === 'warn'
        ? (theme.colors.warning as string)
        : colors.primary;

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

      {isOfficialRelay && (isSignedIn || (isReauthRequired && usageMetrics)) ? (
        <>
          <Spacer modifiers={[heightModifier(16)]} />
          <SettingsHeroCard>
            {cloud.usageLoading && !usageMetrics ? (
              <Column>
                <ComposeText style={QUOTA_TOTAL_STYLE}>
                  {t('common:state.loading')}
                </ComposeText>
                <ComposeText color={colors.onSurfaceVariant}>
                  {t('settings:live.relayQuotaLoading')}
                </ComposeText>
              </Column>
            ) : usageMetrics ? (
              <>
                <Row verticalAlignment="center" modifiers={[fillMaxWidth()]}>
                  <Column modifiers={[weight(1)]}>
                    <ComposeText style={QUOTA_TOTAL_STYLE}>
                      {formatRelayBytes(usageMetrics.usedBytes)}
                    </ComposeText>
                    <ComposeText color={colors.onSurfaceVariant}>
                      {t('settings:live.relayQuotaAndroidSub', {
                        quota: formatRelayBytes(usageMetrics.quotaBytes),
                      })}
                    </ComposeText>
                  </Column>
                  <ComposeText style={QUOTA_PCT_STYLE} color={usedBarColor}>
                    {usageMetrics.pctLabel}
                  </ComposeText>
                </Row>

                {(() => {
                  const segments = [
                    { key: 'used', bytes: usageMetrics.usedBytes, color: usedBarColor },
                    {
                      key: 'free',
                      bytes: usageMetrics.remainingBytes,
                      color: colors.surfaceContainerHighest,
                    },
                  ].filter((s) => s.bytes > 0);
                  const totalBar = segments.reduce((sum, s) => sum + s.bytes, 0);
                  return (
                    <Row
                      horizontalArrangement={{ spacedBy: QUOTA_BAR_GAP }}
                      modifiers={[
                        fillMaxWidth(),
                        heightModifier(QUOTA_BAR_HEIGHT),
                        clip(Shapes.RoundedCorner(QUOTA_BAR_HEIGHT / 2)),
                        ...(segments.length === 0
                          ? [background(colors.surfaceContainerHighest)]
                          : []),
                      ]}
                    >
                      {totalBar > 0
                        ? segments.map((seg) => (
                            <Box
                              key={seg.key}
                              modifiers={[
                                weight(seg.bytes / totalBar),
                                fillMaxHeight(),
                                background(seg.color),
                              ]}
                            />
                          ))
                        : null}
                    </Row>
                  );
                })()}

                <Row horizontalArrangement={{ spacedBy: 16 }}>
                  <Row verticalAlignment="center">
                    <Box modifiers={[size(8, 8), clip(Shapes.Circle), background(usedBarColor)]} />
                    <Spacer modifiers={[size(6, 1)]} />
                    <ComposeText color={colors.onSurfaceVariant} style={QUOTA_LEGEND_STYLE}>
                      {`${t('settings:live.relayQuotaUsedShort')} ${formatRelayBytes(usageMetrics.usedBytes)}`}
                    </ComposeText>
                  </Row>
                  <Row verticalAlignment="center">
                    <Box
                      modifiers={[
                        size(8, 8),
                        clip(Shapes.Circle),
                        background(colors.surfaceContainerHighest),
                      ]}
                    />
                    <Spacer modifiers={[size(6, 1)]} />
                    <ComposeText color={colors.onSurfaceVariant} style={QUOTA_LEGEND_STYLE}>
                      {t('settings:live.relayQuotaRemaining', {
                        remaining: formatRelayBytes(usageMetrics.remainingBytes),
                      })}
                    </ComposeText>
                  </Row>
                </Row>

                <ComposeText color={colors.onSurfaceVariant} style={QUOTA_LEGEND_STYLE}>
                  {t('settings:live.relayQuotaResetFull', { reset: resetText })}
                </ComposeText>

                {cloud.usageError ? (
                  <ComposeText color={theme.colors.warning as string} style={QUOTA_LEGEND_STYLE}>
                    {t('settings:live.relayQuotaCachedError')}
                  </ComposeText>
                ) : !isReauthRequired && usageMetrics.level === 'err' ? (
                  <ComposeText color={colors.error} style={QUOTA_LEGEND_STYLE}>
                    {t('settings:live.relayQuotaExhaustedHint')}
                  </ComposeText>
                ) : !isReauthRequired && usageMetrics.level === 'warn' ? (
                  <ComposeText color={theme.colors.warning as string} style={QUOTA_LEGEND_STYLE}>
                    {t('settings:live.relayQuotaWarningHint')}
                  </ComposeText>
                ) : null}
              </>
            ) : cloud.usageError ? (
              <ComposeText color={theme.colors.warning as string}>
                {t('settings:live.relayQuotaFetchError')}
              </ComposeText>
            ) : null}
          </SettingsHeroCard>

          {isSignedIn ? (
            <>
              <Spacer modifiers={[heightModifier(12)]} />
              <SettingsSectionItem
                variant="grouped"
                footer={t('settings:live.relayQuotaFooter')}
              >
                <SettingsListRow
                  key="relay-quota-refresh"
                  testID="relay-quota-refresh"
                  title={
                    cloud.usageLoading
                      ? t('settings:live.relayQuotaRefreshing')
                      : t('settings:live.relayQuotaRefresh')
                  }
                  description={t('settings:live.relayQuotaRefreshDesc')}
                  disabled={cloud.usageLoading}
                  trailing={{
                    text: cloud.usageLoading
                      ? t('common:state.loading')
                      : t('settings:live.relayQuotaRefreshAction'),
                    color: colors.primary,
                  }}
                  onPress={() => void cloud.refreshUsage(true)}
                />
                <SettingsListRow
                  key="relay-quota-manage"
                  testID="relay-quota-manage"
                  title={t('settings:live.relayQuotaManageWeb')}
                  description={t('settings:live.relayQuotaManageWebDesc')}
                  trailing="chevron"
                  onPress={() => void openWebLink(cloudUsageManageUrl(cloud.status))}
                />
              </SettingsSectionItem>
            </>
          ) : null}
        </>
      ) : null}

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
        footer={
          dangerZoneExpanded
            ? t(
                isReauthRequired
                  ? 'settings:live.cloudDeleteAccountReauthHint'
                  : 'settings:live.cloudDangerZoneFooter'
              )
            : undefined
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
          key="cloud-danger-zone"
          title={t('settings:live.cloudDangerZone')}
          trailing={{ expanded: dangerZoneExpanded }}
          onPress={() => setDangerZoneExpanded((expanded) => !expanded)}
        />
        {dangerZoneExpanded ? (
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
            onPress={() => setDeleteStep(1)}
          />
        ) : null}
      </SettingsSectionItem>
    </Column>
  );
});
