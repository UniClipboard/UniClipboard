import { memo, useCallback, useEffect, useState } from 'react';
import { useMaterialColors } from '@expo/ui/jetpack-compose';
import { useTranslation } from 'react-i18next';

import {
  isDemoRuntime,
  resetDemoRuntime,
  type SmoothnessSnapshot,
  unicEngineNative,
} from '@/engine/nativeModule';
import { useMessageStore } from '@/stores/messageStore';
import { SettingsSectionItem } from '../SettingsSectionItem';
import { SettingsListRow } from './SettingsListRow';

const ICONS = {
  metrics: require('../../../assets/icons/analytics.xml'),
  refresh: require('../../../assets/icons/restart_alt.xml'),
  reset: require('../../../assets/icons/delete.xml'),
  screen: require('../../../assets/icons/layers.xml'),
  clock: require('../../../assets/icons/clock.xml'),
  terminal: require('../../../assets/icons/terminal.xml'),
};

export const DeveloperSection = memo(function DeveloperSection() {
  const { t } = useTranslation();
  const colors = useMaterialColors();
  const showMessage = useMessageStore((s) => s.showMessage);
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
    showMessage(t('settings:developerSmoothness.resetDone'), 'info');
    void loadSnapshot();
  }, [loadSnapshot, showMessage, t]);

  const screenEntries = snapshot
    ? Object.entries(snapshot.screens).sort((a, b) => b[1].total_frames - a[1].total_frames)
    : [];

  return (
    <>
      <SettingsSectionItem
        variant="grouped"
        title={t('settings:developerSmoothness.sectionTitle')}
        footer={t('settings:developerSmoothness.footer')}
      >
        {!snapshot && !loading ? (
          <SettingsListRow
            key="unavailable"
            testID="developer-smoothness-unavailable"
            icon={ICONS.terminal}
            iconTone="muted"
            title={t('settings:developerSmoothness.unavailable')}
          />
        ) : snapshot ? (
          <>
            <SettingsListRow
              key="refresh-rate"
              testID="developer-smoothness-refresh-rate"
              icon={ICONS.metrics}
              title={t('settings:developerSmoothness.refreshRate')}
              trailing={{
                text: `${snapshot.refresh_rate_hz} Hz · ${snapshot.frame_budget_ms} ms`,
              }}
            />
            <SettingsListRow
              key="hitch"
              testID="developer-smoothness-hitch"
              icon={ICONS.metrics}
              title={t('settings:developerSmoothness.hitchRatio')}
              trailing={{
                text: `${snapshot.overall.hitch_time_ratio_ms_per_sec} ms/s`,
                color: snapshot.overall.hitch_time_ratio_ms_per_sec <= 5 ? colors.primary : colors.error,
              }}
            />
            <SettingsListRow
              key="janky"
              testID="developer-smoothness-janky"
              icon={ICONS.metrics}
              title={t('settings:developerSmoothness.jankyFrames')}
              trailing={{
                text: `${snapshot.overall.janky_pct}% (${snapshot.overall.janky_frames}/${snapshot.overall.total_frames})`,
                color: snapshot.overall.janky_pct <= 5 ? colors.primary : colors.error,
              }}
            />
            <SettingsListRow
              key="percentiles"
              testID="developer-smoothness-percentiles"
              icon={ICONS.clock}
              title={t('settings:developerSmoothness.framePercentiles')}
              trailing={{
                text: `${snapshot.overall.p95_ms} / ${snapshot.overall.p99_ms} ms`,
              }}
            />
            <SettingsListRow
              key="frozen"
              testID="developer-smoothness-frozen"
              icon={ICONS.clock}
              title={t('settings:developerSmoothness.frozenFrames')}
              trailing={{
                text: `${snapshot.overall.frozen_frames}`,
                color: snapshot.overall.frozen_frames === 0 ? colors.primary : colors.error,
              }}
            />
          </>
        ) : null}

        <SettingsListRow
          key="refresh"
          testID="developer-smoothness-refresh"
          icon={ICONS.refresh}
          title={t('settings:developerSmoothness.refresh')}
          onPress={() => void loadSnapshot()}
        />
        <SettingsListRow
          key="reset"
          testID="developer-smoothness-reset"
          icon={ICONS.reset}
          iconTone="muted"
          title={t('settings:developerSmoothness.reset')}
          onPress={handleReset}
        />
      </SettingsSectionItem>

      <SettingsSectionItem
        variant="grouped"
        title={t('settings:developerSmoothness.perScreen')}
      >
        {screenEntries.length === 0 ? (
          <SettingsListRow
            key="empty-screens"
            testID="developer-smoothness-empty-screens"
            icon={ICONS.screen}
            iconTone="muted"
            title={t('settings:developerSmoothness.noScreens')}
          />
        ) : (
          screenEntries.map(([name, m]) => (
            <SettingsListRow
              key={name}
              testID={`developer-smoothness-screen-${name}`}
              icon={ICONS.screen}
              title={name}
              description={`P95 ${m.p95_ms} ms · P99 ${m.p99_ms} ms · ${m.total_frames} f`}
              trailing={{
                text: `${m.hitch_time_ratio_ms_per_sec} ms/s · ${m.janky_pct}%`,
                color:
                  m.hitch_time_ratio_ms_per_sec <= 5 && m.janky_pct <= 5
                    ? colors.primary
                    : colors.error,
              }}
            />
          ))
        )}
      </SettingsSectionItem>

      {isDemoRuntime() ? (
        <SettingsSectionItem variant="grouped" title={t('shell:title')}>
          <SettingsListRow
            key="demo-reset"
            testID="developer-demo-reset"
            icon={ICONS.refresh}
            title={t('shell:reset')}
            onPress={() => {
              resetDemoRuntime();
              showMessage(t('shell:reset'), 'info');
            }}
          />
        </SettingsSectionItem>
      ) : null}
    </>
  );
});
