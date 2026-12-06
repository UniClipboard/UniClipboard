import type { EngineSettings, EngineStateSnapshot } from '@/engine/types';

export function managedDERPView(snapshot: EngineStateSnapshot | null) {
  const relay = snapshot?.settings.value.sync.relay;
  const derp = snapshot?.derp;
  const url = relay?.url?.trim() ?? '';
  const selfHosted = /^https:\/\//i.test(url) && !/^https:\/\/relay\.uniclipboard\.app\/?$/i.test(url);
  const restart = Boolean(snapshot?.derp_restart_required);
  const enabled = Boolean(relay?.managed_derp);
  const active = snapshot?.runtime === 'active' && snapshot.settings.value.sync.enabled;
  const migration = derp?.migration_state;

  let status = 'disabled';
  if (restart) status = 'restart';
  else if (derp?.effective_mode === 'manual') status = 'manual';
  else if (derp?.enrollment_state === 'failed') status = 'failed';
  else if (migration === 'required' || migration === 'prepared' || migration === 'rolled_back') status = migration;
  else if (derp?.effective_mode === 'managed' && derp.enrollment_state === 'registered') status = 'active';
  else if (derp?.enrollment_state === 'unsupported') status = 'unsupported';
  else if (derp?.enrollment_state === 'pending') status = 'pending';

  return {
    enabled,
    visible: selfHosted || enabled || derp?.effective_mode === 'managed',
    canEnable: selfHosted && Boolean(relay?.has_access_key),
    restart,
    canSwitch: active && selfHosted && enabled && !restart && (status === 'required' || status === 'rolled_back'),
    canRollback: active && !restart && migration === 'committed',
    canCancel: active && !restart && migration === 'prepared',
    status,
  };
}

export function setManagedDERP(old: EngineSettings, enabled: boolean): EngineSettings {
  return {
    ...old,
    sync: {
      ...old.sync,
      relay: { ...(old.sync.relay ?? { enabled: false }), managed_derp: enabled },
    },
  };
}
