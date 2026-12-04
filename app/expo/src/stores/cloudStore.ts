import { AppState } from 'react-native';
import { create } from 'zustand';

import { isNativeEngineAvailable, unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import type { CloudRelayUsageSnapshot, CloudStatusSnapshot, EngineEvent } from '@/engine/types';
import { authorizeCloudLogin, clearLegacyCloudSession } from '@/lib/cloudAuth';

const SIGNED_OUT_STATUS: CloudStatusSnapshot = {
  signed_in: false,
  state: 'signed_out',
};

const USAGE_TTL_MS = 30_000;
const USAGE_COOLDOWN_MS = 3_000;

interface CloudStoreState {
  loaded: boolean;
  busy: boolean;
  deleting: boolean;
  status: CloudStatusSnapshot | null;
  usage: CloudRelayUsageSnapshot | null;
  usageLoading: boolean;
  usageError: string | null;
  usageStale: boolean;
  usageLastTryAt: number;
  hydrate: () => Promise<void>;
  refreshStatus: () => Promise<CloudStatusSnapshot>;
  refreshUsage: (force?: boolean) => Promise<CloudRelayUsageSnapshot | null>;
  markUsageStale: () => void;
  signIn: (options?: { autoEnableRelay?: boolean }) => Promise<CloudStatusSnapshot>;
  ensureRelay: () => Promise<CloudStatusSnapshot>;
  signOut: () => Promise<void>;
  deleteAccount: () => Promise<CloudStatusSnapshot>;
}

let listenersAttached = false;
let sessionGeneration = 0;

function setCloudStatus(status: CloudStatusSnapshot, newSignIn = false) {
  const current = useCloudStore.getState().status;
  const sessionChanged =
    newSignIn ||
    current?.cloud_url !== status.cloud_url ||
    current?.email !== status.email ||
    current?.signed_in_at_ms !== status.signed_in_at_ms;
  const resetUsage = sessionChanged || status.state === 'signed_out';
  const stopped = current?.signed_in && !status.signed_in;
  if (resetUsage || stopped) {
    sessionGeneration += 1;
    useCloudStore.setState({
      status,
      loaded: true,
      usage: resetUsage ? null : useCloudStore.getState().usage,
      usageLoading: false,
      usageError: null,
      usageStale: !resetUsage,
      usageLastTryAt: 0,
    });
    return;
  }
  useCloudStore.setState({ status, loaded: true });
}

export const useCloudStore = create<CloudStoreState>((set, get) => ({
  loaded: false,
  busy: false,
  deleting: false,
  status: null,
  usage: null,
  usageLoading: false,
  usageError: null,
  usageStale: false,
  usageLastTryAt: 0,

  hydrate: async () => {
    await clearLegacyCloudSession();
    if (!listenersAttached && isNativeEngineAvailable()) {
      listenersAttached = true;
      unicEngineNative.addEventListener((eventJSON) => {
        try {
          const ev = JSON.parse(eventJSON) as EngineEvent;
          if (ev.kind === 'settings') {
            void get().refreshStatus();
          } else if (ev.kind === 'operations') {
            get().markUsageStale();
          }
        } catch {
          // ignore malformed event payload
        }
      });
      unicEngineNative.addResyncListener(() => {
        void get().refreshStatus();
      });
      AppState.addEventListener('change', (nextState) => {
        if (nextState === 'active') {
          void get().refreshStatus();
        }
      });
    }
    await get().refreshStatus();
  },

  refreshStatus: async () => {
    if (!isNativeEngineAvailable()) {
      setCloudStatus(SIGNED_OUT_STATUS);
      return SIGNED_OUT_STATUS;
    }
    try {
      const generation = sessionGeneration;
      const status = await unicEngineNative.getCloudStatus();
      if (generation === sessionGeneration) setCloudStatus(status);
      return get().status ?? SIGNED_OUT_STATUS;
    } catch {
      const current = get().status ?? SIGNED_OUT_STATUS;
      set({ status: current, loaded: true });
      return current;
    }
  },

  markUsageStale: () => {
    if (get().usage || get().usageLoading) {
      set({ usageStale: true });
    }
  },

  refreshUsage: async (force = false) => {
    const state = get();
    if (!isNativeEngineAvailable() || !state.status?.signed_in) {
      return state.usage;
    }
    const relayUrl = useEngineStore.getState().snapshot?.settings.value.sync.relay?.url?.trim() ?? '';
    if (relayUrl) {
      return null;
    }
    if (state.usageLoading) {
      return state.usage;
    }
    const now = Date.now();
    if (!force) {
      if (state.usageError && now - state.usageLastTryAt < USAGE_COOLDOWN_MS) {
        return state.usage;
      }
      if (
        state.usage &&
        !state.usageStale &&
        state.usage.fetched_at_ms > 0 &&
        now - state.usage.fetched_at_ms < USAGE_TTL_MS
      ) {
        return state.usage;
      }
    }
    const generation = sessionGeneration;
    set({ usageLoading: true, usageStale: false, usageLastTryAt: now });
    try {
      const usage = await unicEngineNative.getCloudRelayUsage();
      if (generation !== sessionGeneration) return null;
      set({
        usage,
        usageLoading: false,
        usageError: null,
      });
      return usage;
    } catch (err) {
      if (generation !== sessionGeneration) return null;
      await get().refreshStatus();
      if (generation !== sessionGeneration) return null;
      set({
        usageLoading: false,
        usageStale: true,
        usageError: err instanceof Error ? err.message : 'failed to fetch usage',
      });
      return get().usage;
    }
  },

  signIn: async (options) => {
    if (!isNativeEngineAvailable()) {
      throw new Error('UniClipboard Engine is unavailable.');
    }
    if (get().busy) {
      throw new Error('Cloud sign-in is already in progress.');
    }
    set({ busy: true });
    try {
      const engineState = useEngineStore.getState();
      const deviceName = engineState.snapshot?.settings.value.device_name || undefined;
      const grant = await authorizeCloudLogin({ deviceName });
      const relayUrl = engineState.snapshot?.settings.value.sync.relay?.url?.trim() ?? '';
      const autoEnableRelay = options?.autoEnableRelay !== false && !relayUrl;

      const status = await unicEngineNative.finishCloudLogin({
        cloud_url: grant.cloudUrl,
        code: grant.code,
        code_verifier: grant.codeVerifier,
        redirect_uri: grant.redirectUri,
        device_name: grant.deviceName,
        auto_enable_relay: autoEnableRelay,
      });
      setCloudStatus(status, true);
      await useEngineStore.getState().refreshSnapshot();
      void get().refreshUsage();
      return status;
    } finally {
      set({ busy: false });
    }
  },

  ensureRelay: async () => {
    if (!isNativeEngineAvailable()) {
      throw new Error('UniClipboard Engine is unavailable.');
    }
    if (get().busy) {
      return get().status ?? SIGNED_OUT_STATUS;
    }
    set({ busy: true });
    try {
      const status = await unicEngineNative.ensureCloudRelay();
      setCloudStatus(status);
      await useEngineStore.getState().refreshSnapshot();
      return status;
    } catch (err) {
      await get().refreshStatus();
      await useEngineStore.getState().refreshSnapshot();
      throw err;
    } finally {
      set({ busy: false });
    }
  },

  signOut: async () => {
    if (get().busy) return;
    set({ busy: true });
    try {
      await clearLegacyCloudSession();
      if (!isNativeEngineAvailable()) {
        setCloudStatus(SIGNED_OUT_STATUS);
        return;
      }
      const status = await unicEngineNative.logoutCloud();
      setCloudStatus(status);
      await useEngineStore.getState().refreshSnapshot();
    } finally {
      set({ busy: false });
    }
  },

  deleteAccount: async () => {
    if (!isNativeEngineAvailable()) {
      throw new Error('UniClipboard Engine is unavailable.');
    }
    if (get().busy) {
      throw new Error('Cloud operation is already in progress.');
    }
    set({ busy: true, deleting: true });
    try {
      const status = await unicEngineNative.deleteCloudAccount();
      await clearLegacyCloudSession();
      setCloudStatus(status);
      await useEngineStore.getState().refreshSnapshot();
      return status;
    } catch (err) {
      await get().refreshStatus();
      await useEngineStore.getState().refreshSnapshot();
      throw err;
    } finally {
      set({ busy: false, deleting: false });
    }
  },
}));
