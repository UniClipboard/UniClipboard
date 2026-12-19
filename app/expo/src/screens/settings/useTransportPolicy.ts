import { startTransition, useCallback, useMemo, useOptimistic } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { useEngineStore } from '@/engine/store';
import type { TransportPolicySettings } from '@/engine/types';
import { useMessageStore } from '@/stores/messageStore';

type TransportChannelKey = 'p2p' | 'cloud' | 'lan_direct';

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

function changePolicy(policy: TransportPolicySettings, change: Partial<TransportPolicySettings>) {
  const next = { ...policy, ...change };
  if (!next.enabled || next.p2p || next.cloud || next.lan_direct) return next;
  // A previously disabled, empty policy starts with all channels selected.
  return change.enabled ? { ...DEFAULT_TRANSPORT_POLICY, enabled: true } : policy;
}

export function useTransportPolicy() {
  const { t } = useTranslation();
  const showMessage = useMessageStore((s) => s.showMessage);
  const available = useEngineStore((s) => Boolean(s.snapshot?.settings.value));
  const relayEnabled = useEngineStore((s) => Boolean(s.snapshot?.settings.value.sync.relay?.enabled));
  const updateSettings = useEngineStore((s) => s.updateSettings);
  const saved = useEngineStore(
    useShallow((s) => normalizePolicy(s.snapshot?.settings.value.sync.transport_policy)),
  );

  // Only the controls preview pending edits. The active route describes confirmed settings.
  const [policy, preview] = useOptimistic(saved, changePolicy);
  const selectedCount = Number(policy.p2p) + Number(policy.cloud) + Number(policy.lan_direct);
  const channelDisabled = (key: TransportChannelKey) =>
    !available || !policy.enabled || (policy[key] && selectedCount <= 1);
  const cloudDisabledWarning = saved.enabled && saved.cloud && !relayEnabled;

  const { summaryText, allChannelsText } = useMemo(() => {
    const p2p = t('settings:developerTransport.p2pShort');
    const cloud = t('settings:developerTransport.cloudShort');
    const lan = t('settings:developerTransport.lanDirectShort');
    const allChannelsText = [p2p, cloud, lan].join(' + ');
    if (!saved.enabled) {
      return { summaryText: t('settings:developerTransport.summaryDefault'), allChannelsText };
    }
    if (cloudDisabledWarning && !saved.p2p && !saved.lan_direct) {
      return { summaryText: t('settings:developerTransport.summaryCloudDisabled'), allChannelsText };
    }
    const selected = [saved.p2p && p2p, saved.cloud && cloud, saved.lan_direct && lan];
    return { summaryText: selected.filter(Boolean).join(' + '), allChannelsText };
  }, [saved, cloudDisabledWarning, t]);

  const applyPolicy = useCallback(
    (change: Partial<TransportPolicySettings>) => {
      if (!available) return;
      startTransition(async () => {
        preview(change);
        try {
          // The settings queue supplies the latest revision, including preceding rapid taps.
          await updateSettings((old) => {
            const current = normalizePolicy(old.sync.transport_policy);
            const next = changePolicy(current, change);
            if (next === current) throw new Error(t('settings:developerTransport.atLeastOne'));
            return { ...old, sync: { ...old.sync, transport_policy: next } };
          });
        } catch (err) {
          const msg = err instanceof Error ? err.message : t('settings:developerTransport.saveFailed');
          showMessage(msg, 'error');
        }
      });
    },
    [available, preview, showMessage, t, updateSettings],
  );

  const actions = useMemo(() => ({
    setEnabled: (enabled: boolean) => applyPolicy({ enabled }),
    setP2P: (p2p: boolean) => applyPolicy({ p2p }),
    setCloud: (cloud: boolean) => applyPolicy({ cloud }),
    setLanDirect: (lan_direct: boolean) => applyPolicy({ lan_direct }),
    resetDefault: () => applyPolicy(DEFAULT_TRANSPORT_POLICY),
  }), [applyPolicy]);

  return {
    available,
    policy,
    channelDisabled,
    active: saved.enabled,
    cloudDisabledWarning,
    summaryText,
    allChannelsText,
    ...actions,
  };
}
