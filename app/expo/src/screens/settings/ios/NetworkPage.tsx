import { useEffect } from 'react';
import { Alert } from 'react-native';
import { Section, Text as SwiftUIText } from '@expo/ui/swift-ui';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { IosSheetForm, IosSheetPage } from '@/components/ui';
import { unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import { cloudStatusLabel } from '@/lib/cloudAuth';
import { computeRelayQuotaMetrics, formatRelayBytes } from '@/lib/relayQuota';
import { useCloudStore } from '@/stores/cloudStore';
import { managedDERPView, setManagedDERP } from '../managedDERP';
import { SettingsNavRow, SettingsToggle, settingsTileColors, statusGreen, statusOrange } from './common';
import type { IosSettingFieldEdit } from './types';

const DEFAULT_RELAY_MAX_MB = 25;

export function NetworkPage({
  onEdit,
  onOpenAccount,
}: {
  onEdit: (edit: IosSettingFieldEdit) => void;
  onOpenAccount?: () => void;
}) {
  const { t } = useTranslation();
  const cloud = useCloudStore(
    useShallow((s) => ({
      status: s.status,
      busy: s.busy,
      usage: s.usage,
      usageLoading: s.usageLoading,
      hydrate: s.hydrate,
      refreshUsage: s.refreshUsage,
      signIn: s.signIn,
      ensureRelay: s.ensureRelay,
    }))
  );
  const state = useEngineStore(
    useShallow((s) => ({
      snapshot: s.snapshot,
      devices: s.devices,
      updateSettings: s.updateSettings,
    }))
  );

  useEffect(() => {
    void useEngineStore.getState().refreshSnapshot();
    void cloud.hydrate().then(() => {
      void useCloudStore.getState().refreshUsage(false);
    });
  }, [cloud.hydrate]);

  const settings = state.snapshot?.settings.value;
  const bindings = state.devices
    .flatMap((device) => device.bindings ?? [])
    .filter((binding) => binding.instance_id === 'builtin.tailcat');
  const connected = bindings.filter((binding) => binding.connection === 'connected').length;
  const relayReady = bindings.filter((binding) => Boolean(binding.relay_route_ready)).length;
  const runtime = state.snapshot?.runtime;
  const relay = settings?.sync.relay ?? { enabled: false };
  const derp = managedDERPView(state.snapshot);
  const isOfficialRelay = !relay.url?.trim();
  const relayMaxMB = relay.max_bytes && relay.max_bytes > 0
    ? Math.max(1, Math.round(relay.max_bytes / (1024 * 1024)))
    : DEFAULT_RELAY_MAX_MB;

  const run = (promise: Promise<unknown>) => {
    void promise.catch((error) =>
      Alert.alert(
        t('settingsStorage:setFailed'),
        error instanceof Error ? error.message : undefined
      )
    );
  };

  const handleCloudAction = (autoEnableRelay = true) => {
    if (cloud.busy) return;
    const action = cloud.status?.signed_in
      ? cloud.ensureRelay()
      : cloud.signIn({ autoEnableRelay });
    void action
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

  const handleRelayToggle = (enabled: boolean) => {
    if (!enabled) {
      run(
        state.updateSettings((old) => ({
          ...old,
          sync: {
            ...old.sync,
            relay: { ...(old.sync.relay ?? { enabled: false }), enabled: false },
          },
        }))
      );
      return;
    }
    if (!isOfficialRelay || relay.has_access_key) {
      run(
        state.updateSettings((old) => ({
          ...old,
          sync: {
            ...old.sync,
            relay: { ...(old.sync.relay ?? { enabled: false }), enabled: true },
          },
        }))
      );
      return;
    }
    if (cloud.status?.signed_in) {
      run(cloud.ensureRelay());
      return;
    }
    handleCloudAction(true);
  };

  return (
    <IosSheetPage title={t('settings:category.network')}>
      <IosSheetForm>
        <Section>
          <SettingsNavRow
            testID="network-runtime"
            title={t('settings:live.runtime')}
            value={runtime ? t(`settings:live.status.${runtime}`) : '—'}
            valueColor={runtime === 'active' ? statusGreen : statusOrange}
            readOnly
          />
          <SettingsNavRow
            testID="network-tailcat"
            title={t('settings:live.tailcat')}
            value={t('settings:live.connected', { connected, total: bindings.length })}
            readOnly
          />
          <SettingsNavRow
            testID="network-relay-ready"
            title={t('settings:live.relayReadyTitle')}
            value={t('settings:live.relayReadyCount', { ready: relayReady, total: bindings.length })}
            valueColor={relay.enabled && relayReady > 0 ? statusGreen : undefined}
            readOnly
          />
        </Section>

        {settings ? (
          <>
            <Section>
              <SettingsNavRow
                testID="rendezvous-url"
                title={t('settings:live.rendezvous')}
                value={settings.rendezvous_url || t('settings:live.default')}
                onPress={() =>
                  onEdit({
                    id: 'rendezvous-url',
                    title: t('settings:live.rendezvous'),
                    value: settings.rendezvous_url,
                    placeholder: t('settings:live.default'),
                    save: (next) =>
                      state.updateSettings((old) => ({ ...old, rendezvous_url: next.trim() })),
                  })
                }
              />
              <SettingsNavRow
                testID="rendezvous-reset"
                title={t('settings:live.resetRendezvous')}
                showsChevron={false}
                onPress={() =>
                  run(state.updateSettings((old) => ({ ...old, rendezvous_url: '' })))
                }
              />
            </Section>

            <Section
              header={<SwiftUIText>{t('settings:live.relaySection')}</SwiftUIText>}
              footer={<SwiftUIText>{t('settings:live.relayFooter')}</SwiftUIText>}
            >
              <SettingsToggle
                testID="relay-enabled"
                label={t('settings:live.relayEnabled')}
                isOn={Boolean(relay.enabled)}
                onIsOnChange={handleRelayToggle}
              />
              <SettingsNavRow
                testID="relay-url"
                title={t('settings:live.relayUrl')}
                value={relay.url || t('settings:live.relayDefault')}
                onPress={() =>
                  onEdit({
                    id: 'relay-url',
                    title: t('settings:live.relayUrl'),
                    value: relay.url ?? '',
                    placeholder: 'https://relay.uniclipboard.app',
                    save: (next) =>
                      state.updateSettings((old) => ({
                        ...old,
                        sync: {
                          ...old.sync,
                          relay: {
                            ...(old.sync.relay ?? { enabled: false }),
                            url: next.trim(),
                          },
                        },
                      })),
                  })
                }
              />
              {relay.url ? (
                <SettingsNavRow
                  testID="relay-url-reset"
                  title={t('settings:live.relayResetUrl')}
                  showsChevron={false}
                  onPress={() =>
                    run(
                      state.updateSettings((old) => ({
                        ...old,
                        sync: {
                          ...old.sync,
                          relay: { ...(old.sync.relay ?? { enabled: false }), url: '' },
                        },
                      }))
                    )
                  }
                />
              ) : null}
              {derp.visible ? (
                <>
                  <SettingsToggle
                    testID="relay-managed-derp"
                    label={t('settings:live.managedDERP')}
                    isOn={derp.enabled}
                    onIsOnChange={(enabled) => {
                      if (enabled && !derp.canEnable) {
                        Alert.alert(t('settings:live.derpNeedsKey'));
                        return;
                      }
                      run(state.updateSettings((old) => setManagedDERP(old, enabled)));
                    }}
                  />
                  <SettingsNavRow
                    title={t('settings:live.derpState')}
                    value={t(`settings:live.derpStatus.${derp.status}`)}
                    readOnly
                    showsChevron={false}
                  />
                  {derp.restart ? (
                    <SettingsNavRow
                      title={t('settings:live.derpRestart')}
                      showsChevron={false}
                      onPress={() => run(useEngineStore.getState().restartForDERP())}
                    />
                  ) : null}
                  {derp.canSwitch || derp.canRollback || derp.canCancel ? (
                    <SettingsNavRow
                      title={t(derp.canCancel ? 'common:action.cancel' : derp.canRollback ? 'settings:live.derpRollback' : 'settings:live.derpSwitch')}
                      showsChevron={false}
                      onPress={() => run(unicEngineNative.requestDERPTransition(derp.canRollback || derp.canCancel)
                        .then(() => useEngineStore.getState().refreshSnapshot()))}
                    />
                  ) : null}
                </>
              ) : null}
              <SettingsNavRow
                testID="relay-max-bytes"
                title={t('settings:live.relayMaxSize')}
                value={`${relayMaxMB} MB`}
                onPress={() =>
                  onEdit({
                    id: 'relay-max-bytes',
                    title: t('settings:live.relayMaxSize'),
                    value: String(relayMaxMB),
                    placeholder: String(DEFAULT_RELAY_MAX_MB),
                    save: async (next) => {
                      const mb = Number.parseInt(next.trim(), 10);
                      if (!Number.isFinite(mb) || mb < 1 || mb > 4096) {
                        throw new Error(t('settings:live.relayMaxSizeInvalid'));
                      }
                      await state.updateSettings((old) => ({
                        ...old,
                        sync: {
                          ...old.sync,
                          relay: {
                            ...(old.sync.relay ?? { enabled: false }),
                            max_bytes: mb * 1024 * 1024,
                          },
                        },
                      }));
                    },
                  })
                }
              />
              {isOfficialRelay ? (
                cloud.status?.signed_in ? (
                  <>
                    {(() => {
                      const usageMetrics =
                        cloud.usage && cloud.usage.quota_bytes > 0
                          ? computeRelayQuotaMetrics(cloud.usage)
                          : null;
                      const valueColor =
                        usageMetrics?.level === 'err'
                          ? settingsTileColors.red
                          : usageMetrics?.level === 'warn'
                            ? statusOrange
                            : undefined;
                      const valueText = usageMetrics
                        ? `${formatRelayBytes(usageMetrics.usedBytes)} / ${formatRelayBytes(usageMetrics.quotaBytes)}`
                        : cloud.usageLoading
                          ? t('settings:live.loading')
                          : '—';
                      return (
                        <SettingsNavRow
                          testID="relay-monthly-usage"
                          title={t('settings:live.relayQuotaMonthly')}
                          value={valueText}
                          valueColor={valueColor}
                          showsChevron={Boolean(onOpenAccount)}
                          onPress={onOpenAccount ?? (() => void cloud.refreshUsage(true))}
                        />
                      );
                    })()}
                    <SettingsNavRow
                      testID="relay-cloud-login"
                      title={cloudStatusLabel(cloud.status)}
                      value={t('settings:live.cloudSignedIn')}
                      valueColor={statusGreen}
                      readOnly
                    />
                  </>
                ) : cloud.status?.reauth_required ? (
                  <SettingsNavRow
                    testID="relay-cloud-login"
                    title={
                      cloud.busy
                        ? t('settings:live.cloudSigningIn')
                        : t('settings:live.cloudReauthAction')
                    }
                    value={t('settings:live.cloudReauthRequired')}
                    valueColor={statusOrange}
                    showsChevron={!cloud.busy}
                    disabled={cloud.busy}
                    onPress={() => handleCloudAction(true)}
                  />
                ) : (
                  <SettingsNavRow
                    testID="relay-cloud-login"
                    title={
                      cloud.busy ? t('settings:live.cloudSigningIn') : t('settings:live.cloudSignIn')
                    }
                    value={
                      relay.has_access_key
                        ? t('settings:live.relayManualFallbackShort')
                        : undefined
                    }
                    showsChevron={!cloud.busy}
                    disabled={cloud.busy}
                    onPress={() => handleCloudAction(true)}
                  />
                )
              ) : (
                <>
                  <SettingsNavRow
                    testID="relay-access-key"
                    title={t('settings:live.relayAccessKey')}
                    value={
                      relay.has_access_key
                        ? t('settings:live.relayKeyConfigured')
                        : t('settings:live.relayKeyNotSet')
                    }
                    valueColor={relay.has_access_key ? statusGreen : undefined}
                    onPress={() =>
                      onEdit({
                        id: 'relay-access-key',
                        title: t('settings:live.relayAccessKey'),
                        value: '',
                        placeholder: t('settings:live.relayAccessKeyPlaceholder'),
                        save: async (next) => {
                          const trimmed = next.trim();
                          if (!trimmed) {
                            throw new Error(t('settings:live.relayAccessKeyEmpty'));
                          }
                          await state.updateSettings((old) => old, { relayAccessKey: trimmed });
                        },
                      })
                    }
                  />
                  {relay.has_access_key ? (
                    <SettingsNavRow
                      testID="relay-access-key-clear"
                      title={t('settings:live.relayClearAccessKey')}
                      showsChevron={false}
                      onPress={() =>
                        run(state.updateSettings((old) => old, { relayAccessKey: '' }))
                      }
                    />
                  ) : null}
                </>
              )}
            </Section>
          </>
        ) : null}
      </IosSheetForm>
    </IosSheetPage>
  );
}
