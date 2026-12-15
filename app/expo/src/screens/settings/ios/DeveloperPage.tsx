import { useCallback, useEffect, useState } from 'react';
import { Section, Text as SwiftUIText } from '@expo/ui/swift-ui';
import { useTranslation } from 'react-i18next';

import { IosSheetForm, IosSheetPage } from '@/components/ui';
import {
  isDemoRuntime,
  resetDemoRuntime,
  type SmoothnessSnapshot,
  unicEngineNative,
} from '@/engine/nativeModule';
import { IconToggleRow, SettingsNavRow, settingsTileColors } from './common';
import { useTransportPolicy } from '../useTransportPolicy';

export function DeveloperPage() {
  const { t } = useTranslation();
  const transport = useTransportPolicy();
  const [snapshot, setSnapshot] = useState<SmoothnessSnapshot | null>(null);
  const [loading, setLoading] = useState(true);

  const loadSnapshot = useCallback(async () => {
    setLoading(true);
    try {
      setSnapshot(await unicEngineNative.getSmoothnessSnapshot());
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadSnapshot();
  }, [loadSnapshot]);

  const handleReset = useCallback(() => {
    unicEngineNative.resetSmoothnessMetrics();
    void loadSnapshot();
  }, [loadSnapshot]);

  const screenEntries = snapshot
    ? Object.entries(snapshot.screens).sort((a, b) => b[1].total_frames - a[1].total_frames)
    : [];

  return (
    <IosSheetPage title={t('settings:category.developer')}>
      <IosSheetForm>
        <Section
          header={<SwiftUIText>{t('settings:developerTransport.sectionTitle')}</SwiftUIText>}
          footer={
            <SwiftUIText>
              {transport.cloudDisabledWarning
                ? `${t('settings:developerTransport.cloudDisabledHint')} ${t('settings:developerTransport.footer')}`
                : t('settings:developerTransport.footer')}
            </SwiftUIText>
          }
        >
          <SettingsNavRow
            testID="developer-transport-status"
            icon="point.3.connected.trianglepath.dotted"
            iconColor={
              transport.cloudDisabledWarning
                ? settingsTileColors.orange
                : transport.policy.enabled
                  ? settingsTileColors.green
                  : settingsTileColors.gray
            }
            title={t('settings:developerTransport.activeRoute')}
            value={transport.summaryText}
            valueColor={
              transport.cloudDisabledWarning
                ? settingsTileColors.orange
                : transport.policy.enabled
                  ? settingsTileColors.green
                  : undefined
            }
            readOnly
          />
          <IconToggleRow
            testID="developer-transport-enabled"
            icon="slider.horizontal.3"
            iconColor={settingsTileColors.indigo}
            label={t('settings:developerTransport.enableTitle')}
            description={t('settings:developerTransport.enableDescription')}
            isOn={transport.policy.enabled}
            disabled={!transport.available || transport.saving}
            onIsOnChange={transport.setEnabled}
          />
          <IconToggleRow
            testID="developer-transport-p2p"
            icon="arrow.left.arrow.right"
            iconColor={settingsTileColors.blue}
            label={t('settings:developerTransport.p2pTitle')}
            description={t('settings:developerTransport.p2pDescription')}
            isOn={transport.policy.p2p}
            disabled={
              !transport.available ||
              transport.saving ||
              !transport.policy.enabled ||
              (transport.policy.p2p && transport.selectedCount <= 1)
            }
            onIsOnChange={(next) => transport.setChannel('p2p', next)}
          />
          <IconToggleRow
            testID="developer-transport-cloud"
            icon="cloud"
            iconColor={settingsTileColors.teal}
            label={t('settings:developerTransport.cloudTitle')}
            description={t('settings:developerTransport.cloudDescription')}
            isOn={transport.policy.cloud}
            disabled={
              !transport.available ||
              transport.saving ||
              !transport.policy.enabled ||
              (transport.policy.cloud && transport.selectedCount <= 1)
            }
            onIsOnChange={(next) => transport.setChannel('cloud', next)}
          />
          <IconToggleRow
            testID="developer-transport-lan"
            icon="wifi"
            iconColor={settingsTileColors.green}
            label={t('settings:developerTransport.lanDirectTitle')}
            description={t('settings:developerTransport.lanDirectDescription')}
            isOn={transport.policy.lan_direct}
            disabled={
              !transport.available ||
              transport.saving ||
              !transport.policy.enabled ||
              (transport.policy.lan_direct && transport.selectedCount <= 1)
            }
            onIsOnChange={(next) => transport.setChannel('lan_direct', next)}
          />
          <SettingsNavRow
            testID="developer-transport-reset"
            icon="arrow.counterclockwise"
            iconColor={settingsTileColors.orange}
            title={t('settings:developerTransport.resetDefault')}
            showsChevron={false}
            disabled={!transport.available || transport.saving || !transport.policy.enabled}
            onPress={transport.resetDefault}
          />
        </Section>

        <Section
          header={<SwiftUIText>{t('settings:developerSmoothness.sectionTitle')}</SwiftUIText>}
          footer={<SwiftUIText>{t('settings:developerSmoothness.footer')}</SwiftUIText>}
        >
          {!snapshot && !loading ? (
            <SettingsNavRow
              testID="developer-smoothness-unavailable"
              icon="gauge.with.dots.needle.33percent"
              iconColor={settingsTileColors.gray}
              title={t('settings:developerSmoothness.unavailable')}
              readOnly
            />
          ) : snapshot ? (
            <>
              <SettingsNavRow
                testID="developer-smoothness-refresh-rate"
                icon="display"
                iconColor={settingsTileColors.blue}
                title={t('settings:developerSmoothness.refreshRate')}
                value={`${snapshot.refresh_rate_hz} Hz · ${snapshot.frame_budget_ms} ms`}
                readOnly
              />
              <SettingsNavRow
                testID="developer-smoothness-hitch"
                icon="waveform.path.ecg"
                iconColor={
                  snapshot.overall.hitch_time_ratio_ms_per_sec <= 5
                    ? settingsTileColors.green
                    : settingsTileColors.orange
                }
                title={t('settings:developerSmoothness.hitchRatio')}
                value={`${snapshot.overall.hitch_time_ratio_ms_per_sec} ms/s`}
                readOnly
              />
              <SettingsNavRow
                testID="developer-smoothness-janky"
                icon="gauge.with.dots.needle.67percent"
                iconColor={
                  snapshot.overall.janky_pct <= 5
                    ? settingsTileColors.green
                    : settingsTileColors.orange
                }
                title={t('settings:developerSmoothness.jankyFrames')}
                value={`${snapshot.overall.janky_pct}% (${snapshot.overall.janky_frames}/${snapshot.overall.total_frames})`}
                readOnly
              />
              <SettingsNavRow
                testID="developer-smoothness-percentiles"
                icon="timer"
                iconColor={settingsTileColors.indigo}
                title={t('settings:developerSmoothness.framePercentiles')}
                value={`${snapshot.overall.p95_ms} / ${snapshot.overall.p99_ms} ms`}
                readOnly
              />
              <SettingsNavRow
                testID="developer-smoothness-frozen"
                icon="snowflake"
                iconColor={
                  snapshot.overall.frozen_frames === 0
                    ? settingsTileColors.teal
                    : settingsTileColors.red
                }
                title={t('settings:developerSmoothness.frozenFrames')}
                value={`${snapshot.overall.frozen_frames}`}
                readOnly
              />
            </>
          ) : null}

          <SettingsNavRow
            testID="developer-smoothness-refresh"
            icon="arrow.clockwise"
            iconColor={settingsTileColors.blue}
            title={t('settings:developerSmoothness.refresh')}
            showsChevron={false}
            onPress={() => void loadSnapshot()}
          />
          <SettingsNavRow
            testID="developer-smoothness-reset"
            icon="trash"
            iconColor={settingsTileColors.red}
            title={t('settings:developerSmoothness.reset')}
            showsChevron={false}
            onPress={handleReset}
          />
        </Section>

        <Section header={<SwiftUIText>{t('settings:developerSmoothness.perScreen')}</SwiftUIText>}>
          {screenEntries.length === 0 ? (
            <SettingsNavRow
              testID="developer-smoothness-empty-screens"
              icon="rectangle.stack"
              iconColor={settingsTileColors.gray}
              title={t('settings:developerSmoothness.noScreens')}
              readOnly
            />
          ) : (
            screenEntries.map(([name, m]) => (
              <SettingsNavRow
                key={name}
                testID={`developer-smoothness-screen-${name}`}
                icon="rectangle.on.rectangle"
                iconColor={
                  m.hitch_time_ratio_ms_per_sec <= 5 && m.janky_pct <= 5
                    ? settingsTileColors.green
                    : settingsTileColors.orange
                }
                title={name}
                subtitle={`P95 ${m.p95_ms} ms · P99 ${m.p99_ms} ms · ${m.total_frames} f`}
                value={`${m.hitch_time_ratio_ms_per_sec} ms/s · ${m.janky_pct}%`}
                readOnly
              />
            ))
          )}
        </Section>

        {isDemoRuntime() ? (
          <Section header={<SwiftUIText>{t('shell:title')}</SwiftUIText>}>
            <SettingsNavRow
              testID="developer-demo-reset"
              icon="arrow.counterclockwise"
              iconColor={settingsTileColors.orange}
              title={t('shell:reset')}
              showsChevron={false}
              onPress={() => resetDemoRuntime()}
            />
          </Section>
        ) : null}
      </IosSheetForm>
    </IosSheetPage>
  );
}
