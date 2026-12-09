import { useEffect, useState } from 'react';
import { Alert } from 'react-native';
import {
  DisclosureGroup,
  HStack,
  ProgressView,
  Section,
  Spacer,
  Text as SwiftUIText,
  VStack,
} from '@expo/ui/swift-ui';
import {
  font,
  foregroundStyle,
  frame,
  monospacedDigit,
  onDisappear,
  opacity,
  padding,
  tint,
} from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { IosSheetForm, IosSheetPage } from '@/components/ui';
import { useEngineStore } from '@/engine/store';
import { cloudStatusLabel } from '@/lib/cloudAuth';
import {
  computeRelayQuotaMetrics,
  formatRelayBytes,
  formatRelayResetTime,
} from '@/lib/relayQuota';
import { useCloudStore } from '@/stores/cloudStore';
import { useMessageStore } from '@/stores/messageStore';
import { SettingsNavRow, settingsTileColors, statusGreen, statusOrange } from './common';

export function AccountPage({ onClose }: { onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const [dangerZoneExpanded, setDangerZoneExpanded] = useState(false);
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
  const progressTint =
    usageMetrics?.level === 'err'
      ? settingsTileColors.red
      : usageMetrics?.level === 'warn'
        ? statusOrange
        : settingsTileColors.blue;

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
    <IosSheetPage
      title={t('settings:category.account')}
      modifiers={[onDisappear(() => setDangerZoneExpanded(false))]}
    >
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

        {isOfficialRelay && (isSignedIn || (isReauthRequired && usageMetrics)) ? (
          <Section
            header={<SwiftUIText>{t('settings:live.relayQuotaSection')}</SwiftUIText>}
            footer={<SwiftUIText>{t('settings:live.relayQuotaFooter')}</SwiftUIText>}
          >
            {cloud.usageLoading && !usageMetrics ? (
              <VStack
                testID="relay-quota-loading"
                alignment="leading"
                spacing={8}
                modifiers={[padding({ vertical: 4 }), frame({ maxWidth: Infinity, alignment: 'leading' })]}
              >
                <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
                  {t('settings:live.relayQuotaLoading')}
                </SwiftUIText>
                <ProgressView />
              </VStack>
            ) : usageMetrics ? (
              <VStack
                testID="relay-quota-meter"
                alignment="leading"
                spacing={8}
                modifiers={[
                  padding({ vertical: 4 }),
                  frame({ maxWidth: Infinity, alignment: 'leading' }),
                  ...(isReauthRequired ? [opacity(0.55)] : []),
                ]}
              >
                <HStack alignment="firstTextBaseline" modifiers={[frame({ maxWidth: Infinity })]}>
                  <SwiftUIText modifiers={[font({ size: 20, weight: 'bold' }), monospacedDigit()]}>
                    {formatRelayBytes(usageMetrics.usedBytes)}
                  </SwiftUIText>
                  <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary')]}>
                    {` ${t('settings:live.relayQuotaUsedShort')}`}
                  </SwiftUIText>
                  <Spacer />
                  <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle('secondary'), monospacedDigit()]}>
                    {t('settings:live.relayQuotaCapPct', {
                      quota: formatRelayBytes(usageMetrics.quotaBytes),
                      pct: usageMetrics.pctLabel,
                    })}
                  </SwiftUIText>
                </HStack>

                <ProgressView
                  value={Math.min(1, Math.max(0, usageMetrics.pct / 100))}
                  modifiers={[tint(progressTint)]}
                />

                <HStack modifiers={[frame({ maxWidth: Infinity })]}>
                  <SwiftUIText modifiers={[font({ size: 12 }), foregroundStyle('secondary'), monospacedDigit()]}>
                    {t('settings:live.relayQuotaRemaining', {
                      remaining: formatRelayBytes(usageMetrics.remainingBytes),
                    })}
                  </SwiftUIText>
                  <Spacer />
                  <SwiftUIText modifiers={[font({ size: 12 }), foregroundStyle('secondary')]}>
                    {t('settings:live.relayQuotaResetShort', { reset: resetText })}
                  </SwiftUIText>
                </HStack>

                {cloud.usageError ? (
                  <SwiftUIText modifiers={[font({ size: 12 }), foregroundStyle(statusOrange)]}>
                    {t('settings:live.relayQuotaCachedError')}
                  </SwiftUIText>
                ) : !isReauthRequired && usageMetrics.level === 'err' ? (
                  <SwiftUIText modifiers={[font({ size: 12 }), foregroundStyle(settingsTileColors.red)]}>
                    {t('settings:live.relayQuotaExhaustedHint')}
                  </SwiftUIText>
                ) : !isReauthRequired && usageMetrics.level === 'warn' ? (
                  <SwiftUIText modifiers={[font({ size: 12 }), foregroundStyle(statusOrange)]}>
                    {t('settings:live.relayQuotaWarningHint')}
                  </SwiftUIText>
                ) : null}
              </VStack>
            ) : cloud.usageError ? (
              <SwiftUIText modifiers={[font({ size: 13 }), foregroundStyle(statusOrange)]}>
                {t('settings:live.relayQuotaFetchError')}
              </SwiftUIText>
            ) : null}

            {isSignedIn ? (
              <SettingsNavRow
                testID="relay-quota-refresh"
                title={
                  cloud.usageLoading
                    ? t('settings:live.relayQuotaRefreshing')
                    : t('settings:live.relayQuotaRefresh')
                }
                showsChevron={false}
                disabled={cloud.usageLoading}
                onPress={() => void cloud.refreshUsage(true)}
              />
            ) : null}
          </Section>
        ) : null}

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
          footer={
            dangerZoneExpanded ? (
              <SwiftUIText>
                {isReauthRequired
                  ? t('settings:live.cloudDeleteAccountReauthHint')
                  : t('settings:live.cloudDangerZoneFooter')}
              </SwiftUIText>
            ) : undefined
          }
        >
          <DisclosureGroup
            label={t('settings:live.cloudDangerZone')}
            isExpanded={dangerZoneExpanded}
            onIsExpandedChange={setDangerZoneExpanded}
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
          </DisclosureGroup>
        </Section>
      </IosSheetForm>
    </IosSheetPage>
  );
}
