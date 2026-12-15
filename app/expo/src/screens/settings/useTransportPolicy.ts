import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { useEngineStore } from '@/engine/store';
import type { TransportPolicySettings } from '@/engine/types';
import { useMessageStore } from '@/stores/messageStore';

export type TransportChannelKey = 'p2p' | 'cloud' | 'lan_direct';

const DEFAULT_TRANSPORT_POLICY: TransportPolicySettings = {
  enabled: false,
  p2p: true,
  cloud: true,
  lan_direct: true,
};

function normalizePolicy(raw?: TransportPolicySettings): TransportPolicySettings {
  if (!raw) return DEFAULT_TRANSPORT_POLICY;
  return {
    enabled: Boolean(raw.enabled),
    p2p: Boolean(raw.p2p),
    cloud: Boolean(raw.cloud),
    lan_direct: Boolean(raw.lan_direct),
  };
}

export function useTransportPolicy() {
  const { t } = useTranslation();
  const showMessage = useMessageStore((s) => s.showMessage);
  const { snapshot, updateSettings } = useEngineStore(
    useShallow((s) => ({
      snapshot: s.snapshot,
      updateSettings: s.updateSettings,
    })),
  );
  const settings = snapshot?.settings.value;
  const [saving, setSaving] = useState(false);

  const policy = useMemo(
    () => normalizePolicy(settings?.sync.transport_policy),
    [settings?.sync.transport_policy],
  );
  const relayEnabled = Boolean(settings?.sync.relay?.enabled);
  const selectedCount = (policy.p2p ? 1 : 0) + (policy.cloud ? 1 : 0) + (policy.lan_direct ? 1 : 0);

  const cloudDisabledWarning = policy.enabled && policy.cloud && !relayEnabled;

  const summaryText = useMemo(() => {
    if (!policy.enabled) {
      return t('settings:developerTransport.summaryDefault');
    }
    if (policy.cloud && !relayEnabled && !policy.p2p && !policy.lan_direct) {
      return t('settings:developerTransport.summaryCloudDisabled');
    }
    const parts: string[] = [];
    if (policy.p2p) parts.push(t('settings:developerTransport.p2pShort'));
    if (policy.cloud) parts.push(t('settings:developerTransport.cloudShort'));
    if (policy.lan_direct) parts.push(t('settings:developerTransport.lanDirectShort'));
    return parts.join(' + ');
  }, [policy, relayEnabled, t]);

  const applyPolicy = useCallback(
    async (next: TransportPolicySettings) => {
      if (saving || !settings) return;
      setSaving(true);
      try {
        await updateSettings((old) => ({
          ...old,
          sync: {
            ...old.sync,
            transport_policy: next,
          },
        }));
      } catch (err) {
        const msg = err instanceof Error ? err.message : t('settings:developerTransport.saveFailed');
        showMessage(msg, 'error');
      } finally {
        setSaving(false);
      }
    },
    [saving, settings, showMessage, t, updateSettings],
  );

  const setEnabled = useCallback(
    (enabled: boolean) => {
      const hasAny = policy.p2p || policy.cloud || policy.lan_direct;
      const next: TransportPolicySettings =
        enabled && !hasAny
          ? { enabled: true, p2p: true, cloud: true, lan_direct: true }
          : { ...policy, enabled };
      void applyPolicy(next);
    },
    [applyPolicy, policy],
  );

  const setChannel = useCallback(
    (key: TransportChannelKey, value: boolean) => {
      if (!policy.enabled) return;
      if (!value && policy[key] && selectedCount <= 1) {
        showMessage(t('settings:developerTransport.atLeastOne'), 'info');
        return;
      }
      void applyPolicy({ ...policy, [key]: value });
    },
    [applyPolicy, policy, selectedCount, showMessage, t],
  );

  const resetDefault = useCallback(() => {
    if (!policy.enabled) return;
    void applyPolicy({ ...DEFAULT_TRANSPORT_POLICY });
  }, [applyPolicy, policy.enabled]);

  return {
    available: Boolean(settings),
    saving,
    policy,
    selectedCount,
    relayEnabled,
    cloudDisabledWarning,
    summaryText,
    setEnabled,
    setChannel,
    resetDefault,
  };
}
