import { useRef, useState } from 'react';
import { Alert, Linking, Text, TextInput, View } from 'react-native';
import { useIsFocused, useNavigation } from '@react-navigation/native';
import type { NativeStackNavigationProp } from '@react-navigation/native-stack';
import { useTranslation } from 'react-i18next';

import { AppBottomSheet, AppButton, AppHost } from '@/components/ui';
import { parseEngineError, unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import type { EngineCandidate } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import type { RootStackParamList, SpaceDeviceTarget } from '@/navigation/AppNavigator.types';
import { DeviceAvatar } from '@/screens/pairing/DeviceAvatar';
import { PairingFlowModal } from '@/screens/pairing/PairingFlowModal';
import { usePairingUIStore } from '@/screens/pairing/pairingStore';
import {
  bindingName,
  lanRestoreAction,
  deviceCategory,
  deviceDisplayName,
  formatDeviceInfoLabel,
  formatFingerprintLines,
  formatFingerprintShort,
  needsDeviceApproval,
  trustedDeviceRows,
  syncCompatibilityLabel,
} from '@/screens/pairing/pairingUtils';
import { usePairingFlow } from '@/screens/pairing/usePairingFlow';
import { SettingsPage } from '@/screens/settings/SettingsPage';

export function DevicesScreen(_props: SpaceDeviceTarget) {
  const { t } = useTranslation();
  const pair = (key: string, values?: Record<string, string | number>) =>
    t(`settingsSync:pairing.${key}`, values);
  const { theme } = useTheme();
  const navigation = useNavigation<NativeStackNavigationProp<RootStackParamList>>();
  const focused = useIsFocused();

  const mode = useEngineStore((s) => s.mode);
  const self = useEngineStore((s) => s.snapshot?.self);
  const devices = useEngineStore((s) => s.devices);
  const candidates = useEngineStore((s) => s.candidates);

  const flow = usePairingFlow(focused);
  const scanningRef = useRef(false);
  const [selectedDeviceID, setSelectedDeviceID] = useState<string | null>(null);
  const [selectedCandidate, setSelectedCandidate] = useState<EngineCandidate | null>(null);
  const [name, setName] = useState('');

  const errorText = (error: unknown) => {
    const code = parseEngineError(error).code;
    return t(`errors:engine.${code}`, { defaultValue: t('errors:engine.internal') });
  };

  const handleScanJoin = async () => {
    if (scanningRef.current) return;
    scanningRef.current = true;
    try {
      const scanned = await unicEngineNative.scanQRCode(
        t('common:action.cancel'),
        t('settingsSync:lan.qr.hint'),
      );
      if (scanned) flow.submitInput(scanned);
    } catch (error) {
      const parsed = parseEngineError(error);
      if (parsed.code === 'permission_denied') {
        Alert.alert(t('settingsSync:lan.qr.permissionTitle'), pair('cameraPermission'), [
          { text: t('common:action.cancel'), style: 'cancel' },
          { text: pair('openSettings'), onPress: () => void Linking.openSettings() },
        ]);
      } else if (parsed.code === 'unsupported') {
        Alert.alert(pair('actionFailed'), t('home:toast.cameraUnavailable'));
      } else {
        Alert.alert(pair('actionFailed'), errorText(error));
      }
    } finally {
      scanningRef.current = false;
    }
  };

  const run = async (action: () => Promise<unknown>) => {
    try {
      await action();
    } catch (error) {
      Alert.alert(pair('actionFailed'), errorText(error));
    }
  };

  const store = useEngineStore.getState();
  const pendingDevices = devices.filter(needsDeviceApproval);
  const trustedDevices = trustedDeviceRows(devices);
  const trusted = trustedDevices.find(({ device }) => device.id === selectedDeviceID)?.device;

  const titleStyle = { color: theme.colors.textPrimary, fontSize: 18, fontWeight: '700' as const };
  const inputStyle = {
    borderRadius: 12,
    padding: 12,
    backgroundColor: theme.colors.surface,
    color: theme.colors.textPrimary,
  };

  return (
    <>
      <SettingsPage
        title={t('home:nav.devices')}
        groups={[
          {
            title: pair('newDevice'),
            footer: pair('overviewEmptyBody'),
            rows: [
              { id: 'devices-scan', title: pair('scanShort'), onPress: () => void handleScanJoin() },
              {
                id: 'devices-join',
                title: pair('codeShort'),
                onPress: flow.openAddDevice,
              },
            ],
          },
          ...(pendingDevices.length
            ? [
                {
                  title: `${pair('pending')} · ${pendingDevices.length}`,
                  rows: pendingDevices.map((device) => ({
                    id: `pending-${device.id}`,
                    leading: (
                      <DeviceAvatar
                        fingerprint={device.fingerprint}
                        testID={`pending-${device.id}-avatar`}
                      />
                    ),
                    title: deviceDisplayName(device),
                    description: device.lan_request_restore ? pair('restoreLAN') : formatFingerprintShort(device.fingerprint),
                    value: pair('reviewNow'),
                    onPress: () => usePairingUIStore.getState().openManualApproval(device.id),
                  })),
                },
              ]
            : []),
          ...(trustedDevices.length
            ? [
                {
                  title: `${pair('trusted')} · ${trustedDevices.length}`,
                  rows: trustedDevices.map(({ device, kind }) => ({
                    id: `device-${device.id}`,
                    leading: (
                      <DeviceAvatar
                        fingerprint={device.fingerprint}
                        kind={deviceCategory(device)}
                        testID={`device-${device.id}-avatar`}
                      />
                    ),
                    title: deviceDisplayName(device),
                    description: [syncCompatibilityLabel(device, pair), formatDeviceInfoLabel(device, pair)]
                      .filter(Boolean)
                      .join(' · '),
                    value: pair(kind),
                    onPress: () => {
                      setName(device.name || device.reported_name || '');
                      setSelectedDeviceID(device.id);
                    },
                  })),
                },
              ]
            : []),
          ...(candidates.length
            ? [
                {
                  title: `${pair('recommended')} · ${candidates.length}`,
                  rows: candidates.map((candidate) => ({
                    id: `candidate-${candidate.device_id}`,
                    leading: <DeviceAvatar />,
                    title: candidate.name || candidate.device_id.slice(0, 8),
                    value: pair(candidate.requested ? 'phase.connecting' : 'reviewNow'),
                    onPress: () => setSelectedCandidate(candidate),
                  })),
                },
              ]
            : []),
          ...(self
            ? [
                {
                  title: pair('thisDevice'),
                  rows: [
                    {
                      id: 'devices-local-identity',
                      leading: <DeviceAvatar deviceID={self.id} testID="devices-local-avatar" />,
                      title: self.name,
                      description: pair('deviceID', { id: self.id }),
                    },
                  ],
                },
              ]
            : []),
        ]}
      />

      <PairingFlowModal
        visible={flow.open}
        tab={flow.tab}
        stage={flow.stage}
        busy={flow.busy}
        errorMessage={flow.errorMessage}
        creatingCode={flow.creatingCode}
        codeError={flow.codeError}
        pairingCode={flow.pairingCode}
        countdown={flow.countdown}
        localTempLabel={flow.localTempLabel}
        nearbyPeers={flow.nearbyPeers}
        nearbyStatus={flow.nearbyStatus}
        nearbyProbing={flow.nearbyProbing}
        nearbyRefreshing={flow.nearbyRefreshing}
        cancelledPeerName={flow.cancelledPeerName}
        ticket={flow.ticket}
        exportingTicket={flow.exportingTicket}
        verifyDevice={flow.verifyDevice}
        approvedPeerName={flow.approvedPeer?.name ?? ''}
        handshakeStageIndex={flow.handshakeStageIndex}
        onSelectTab={flow.selectTab}
        onConnectNearby={flow.connectNearbyPeer}
        onRefreshNearby={flow.refreshNearby}
        onGrantNearbyPermission={flow.grantNearbyPermission}
        onBackToNearby={flow.backToNearby}
        onSubmitInput={flow.submitInput}
        onSwitchToScan={() => {
          flow.close();
          void handleScanJoin();
        }}
        onRegenerateCode={() => void flow.generateCode()}
        onCancelCode={() => void flow.cancelCode()}
        onCopyCode={() => void flow.copyPairingCode()}
        onExportTicket={() => void flow.exportOfflineTicket()}
        onCopyTicket={() => void flow.copyOfflineTicket()}
        onApprove={(scope) => void flow.approveVerifyDevice(scope)}
        onReject={() => void flow.rejectVerifyDevice()}
        onRetryEntry={flow.retryEntry}
        onClose={flow.close}
      />

      <AppBottomSheet
        visible={selectedCandidate !== null}
        onDismiss={() => setSelectedCandidate(null)}
      >
        {selectedCandidate ? (
          <View style={{ padding: 16, gap: 12 }}>
            <View style={{ flexDirection: 'row', alignItems: 'center', gap: 12 }}>
              <DeviceAvatar />
              <Text style={titleStyle}>
                {selectedCandidate.name || selectedCandidate.device_id.slice(0, 8)}
              </Text>
            </View>
            <AppHost matchContents={{ vertical: true }}>
              <AppButton
                title={pair('connect')}
                fullWidth
                disabled={flow.stage === 'connecting' || selectedCandidate.requested}
                onPress={() => {
                  const target = selectedCandidate;
                  setSelectedCandidate(null);
                  flow.pairCandidate(target);
                }}
              />
            </AppHost>
            <AppHost matchContents={{ vertical: true }}>
              <AppButton
                title={pair('ignore')}
                variant="outlined"
                fullWidth
                onPress={() => {
                  const target = selectedCandidate;
                  setSelectedCandidate(null);
                  void run(() => store.ignoreCandidate(target.device_id, true));
                }}
              />
            </AppHost>
          </View>
        ) : null}
      </AppBottomSheet>

      <AppBottomSheet visible={trusted !== undefined} onDismiss={() => setSelectedDeviceID(null)}>
        {trusted ? (
          <View style={{ padding: 16, gap: 12 }}>
            <View style={{ flexDirection: 'row', alignItems: 'center', gap: 12 }}>
              <DeviceAvatar
                fingerprint={trusted.fingerprint}
                kind={deviceCategory(trusted)}
                size={46}
                testID="device-detail-avatar"
              />
              <View style={{ flex: 1 }}>
                <Text style={titleStyle}>{deviceDisplayName(trusted)}</Text>
                <Text style={{ color: theme.colors.textSecondary }}>
                  {[formatDeviceInfoLabel(trusted, pair), syncCompatibilityLabel(trusted, pair, true)]
                    .filter(Boolean)
                    .join('\n')}
                </Text>
              </View>
            </View>
            <Text style={{ color: theme.colors.textSecondary }}>
              {formatFingerprintLines(trusted.fingerprint)}
            </Text>
            <TextInput
              testID="devices-rename-input"
              accessibilityLabel={pair('rename')}
              value={name}
              onChangeText={setName}
              style={inputStyle}
            />
            <AppHost matchContents={{ vertical: true }}>
              <AppButton
                title={t('common:action.save')}
                variant="filled"
                fullWidth
                disabled={!name.trim() || name.trim() === trusted.name}
                onPress={() => {
                  void run(async () => {
                    await store.renameDevice(trusted.id, trusted.revision, name.trim());
                    setSelectedDeviceID(null);
                  });
                }}
              />
            </AppHost>
            {lanRestoreAction(trusted) ? (
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  title={pair('rearmLAN')}
                  variant="tonal"
                  fullWidth
                  onPress={() => {
                    setSelectedDeviceID(null);
                    void run(() => store.restoreLAN(trusted));
                  }}
                />
              </AppHost>
            ) : null}
            {trusted.bindings?.filter(binding => binding.state === 'authorized').map((binding) => (
              <AppHost key={binding.id} matchContents={{ vertical: true }}>
                <AppButton
                  title={bindingName(binding, pair) + ' · ' + pair(binding.sync_enabled ? 'pauseSync' : 'resumeSync')}
                  variant="tonal"
                  fullWidth
                  onPress={() =>
                    void run(() =>
                      store.setBindingSync(binding.id, binding.revision, !binding.sync_enabled),
                    )
                  }
                />
              </AppHost>
            ))}
            <AppHost matchContents={{ vertical: true }}>
              <AppButton
                title={pair('unpair')}
                variant="outlined"
                fullWidth
                onPress={() => {
                  setSelectedDeviceID(null);
                  void run(() => store.unpairDevice(trusted.id, trusted.revision));
                }}
              />
            </AppHost>
            <AppHost matchContents={{ vertical: true }}>
              <AppButton
                title={t('common:action.close')}
                variant="text"
                fullWidth
                onPress={() => setSelectedDeviceID(null)}
              />
            </AppHost>
          </View>
        ) : null}
      </AppBottomSheet>
    </>
  );
}
