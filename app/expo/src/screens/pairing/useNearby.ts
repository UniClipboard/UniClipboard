import { useEffect, useRef, useState } from 'react';
import { isDemoRuntime, unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import type { ApprovalScope, EngineDevice, NearbyPairingPeer, NearbyState } from '@/engine/types';
import { allowNearby, requestNearbyPermission } from './nearbyPermission';
import { approvalDefaultScope, deviceDisplayName, hasDuplicateNearbyLabels } from './pairingUtils';
import type { PairingFlowStage } from './usePairingFlow';

// Minimum visible duration for user-triggered refresh feedback so instant
// failures (e.g. cellular / unavailable LAN) or fast probes never flicker.
const NEARBY_MIN_REFRESH_FEEDBACK_MS = 600;

type View = {
  stage: PairingFlowStage;
  state?: NearbyState;
  device?: EngineDevice;
  selectedLabel?: string;
  busy?: boolean;
  unavailable?: 'denied' | 'expired' | 'failed';
};

export function useNearby(active: boolean) {
  const [generation, setGeneration] = useState(0);
  const [view, setView] = useState<View>({ stage: 'idle' });
  const [refreshing, setRefreshing] = useState(false);
  const wasActiveRef = useRef(false);
  const actions = useRef<{
    select(peer: NearbyPairingPeer): void;
    decide(device: EngineDevice, allow: boolean, scope?: ApprovalScope): void;
  } | null>(null);
  const queue = useRef(Promise.resolve());

  useEffect(() => {
    if (!active) {
      wasActiveRef.current = false;
      setView({ stage: 'idle' });
      setRefreshing(false);
      return;
    }
    const isRefresh = wasActiveRef.current;
    wasActiveRef.current = true;
    if (!isRefresh) {
      setView({ stage: 'idle' });
      setRefreshing(false);
    } else {
      setView((prev) => (prev.stage === 'idle' ? prev : { stage: 'idle' }));
      setRefreshing(true);
    }
    let disposed = false;
    let window = '';
    let timer: ReturnType<typeof setTimeout> | undefined;
    let refreshTimer: ReturnType<typeof setTimeout> | undefined;
    let pendingRefreshView: View | undefined;
    const refreshStartedAt = isRefresh ? Date.now() : 0;
    let current: View = { stage: 'idle' };
    let holdingRefresh = isRefresh;
    let voted = '';
    let pending = false;

    function clearRefreshHold() {
      if (refreshTimer !== undefined) {
        clearTimeout(refreshTimer);
        refreshTimer = undefined;
      }
      pendingRefreshView = undefined;
    }

    function show(next: View) {
      if (disposed) return;
      current = next;
      const waitForLabel =
        holdingRefresh &&
        next.stage === 'idle' &&
        !next.unavailable &&
        next.state?.status === 'scanning' &&
        !next.state.label;
      if (waitForLabel) return;
      if (holdingRefresh && next.stage === 'idle') {
        const remaining = NEARBY_MIN_REFRESH_FEEDBACK_MS - (Date.now() - refreshStartedAt);
        if (remaining > 0) {
          pendingRefreshView = next;
          if (refreshTimer === undefined) {
            refreshTimer = setTimeout(() => {
              refreshTimer = undefined;
              if (disposed) return;
              holdingRefresh = false;
              const committed = pendingRefreshView ?? current;
              pendingRefreshView = undefined;
              setRefreshing(false);
              setView(committed);
            }, remaining);
          }
          return;
        }
      }
      clearRefreshHold();
      holdingRefresh = false;
      setRefreshing(false);
      setView(next);
    }

    async function close() {
      if (!window) return;
      const id = window;
      window = '';
      await unicEngineNative.nearby({ action: 'close', window: id }).catch(() => {});
    }

    // Serialize open/close across refresh and late permission or bridge results.
    function enqueue(work: () => Promise<void>) {
      queue.current = queue.current.then(async () => {
        if (disposed) return;
        try {
          await work();
        } catch {
          show(current.stage === 'idle'
            ? { stage: 'idle', unavailable: 'failed' }
            : { stage: 'error' });
          await close();
        }
      });
    }

    async function update(state: NearbyState) {
      if (disposed) return;
      if (!window || state.window !== window) throw new Error('Window changed');
      const device = () => useEngineStore.getState().devices.find(d => d.id === state.peer_id);
      switch (state.status) {
        case 'ready':
        case 'duplicate':
        case 'scanning':
          show({ stage: 'idle', state });
          break;
        case 'connecting':
          show({ stage: 'connecting', state, selectedLabel: current.selectedLabel });
          break;
        case 'review': {
          // Identity proof can finish before the LAN request is published.
          let peer = device();
          if ((!peer?.lan_request_id && !voted) || current.state?.status !== 'review') {
            await useEngineStore.getState().refreshDevicesAndCandidates();
            if (disposed) return;
            peer = device();
          }
          if (voted && !peer?.lan_request_id) {
            show({ stage: 'waiting-remote', device: current.device, state });
          } else if (peer?.lan_request_id && peer.fingerprint) {
            const waiting = peer.lan_request_sent || voted === peer.lan_request_id;
            show({ stage: waiting ? 'waiting-remote' : 'verify', device: peer, state });
          } else {
            show({ stage: 'connecting', state });
          }
          break;
        }
        case 'connected':
          await useEngineStore.getState().refreshDevicesAndCandidates();
          show({ stage: 'connected', state, device: device() ?? current.device });
          return close();
        case 'denied':
          show({ stage: 'idle', unavailable: 'denied' });
          return close();
        case 'expired':
        case 'closed':
          // Keep timeout recovery inline inside the Nearby card when idle so users
          // are not interrupted from choosing another method or closing the sheet.
          if (current.stage === 'idle') {
            show({ stage: 'idle', unavailable: 'expired' });
          } else {
            show({ stage: 'expired' });
          }
          return close();
        default:
          show({ stage: 'error' });
          return close();
      }
      if (!disposed && !pending) timer = setTimeout(() => enqueue(poll), 1000);
    }

    async function poll() {
      if (!window || pending) return;
      holdingRefresh = false;
      const state = await unicEngineNative.nearby({ action: 'status', window });
      if (!pending) await update(state);
    }

    actions.current = {
      select(peer) {
        const state = current.state;
        if (pending || !state || state.status !== 'ready' || hasDuplicateNearbyLabels(state.peers) ||
            !state.peers.includes(peer) || state.expires_at_ms <= Date.now()) return;
        clearTimeout(timer);
        pending = true;
        show({ stage: 'connecting', selectedLabel: peer.label });
        enqueue(async () => {
          pending = false;
          if (!window) return;
          try {
            await update(await unicEngineNative.nearby({ action: 'select', window, handle: peer.handle }));
          } catch {
            // A simultaneous incoming proof or a lost observation supersedes selection.
            await poll();
          }
        });
      },
      decide(device, allow, scope) {
        const request = device.lan_request_id;
        if (!request || current.stage !== 'verify' || current.device !== device || pending) return;
        pending = true;
        clearTimeout(timer);
        show({ ...current, busy: true });
        enqueue(async () => {
          if (!window) return;
          await useEngineStore.getState().approveDevice(device, device.fingerprint, allow ? (scope ?? approvalDefaultScope(device)) : 'reject');
          if (disposed) return;
          if (!allow) {
            show({ stage: 'cancelled', device });
            return close();
          }
          voted = request;
          pending = false;
          await poll();
        });
      },
    };

    enqueue(async () => {
      const permitted = isDemoRuntime() || await allowNearby();
      if (!permitted) {
        return show({ stage: 'idle', unavailable: permitted === null ? 'failed' : 'denied' });
      }
      if (disposed) return;
      const state = await unicEngineNative.nearby({ action: 'open' });
      window = state.window;
      await update(state);
    });
    return () => {
      disposed = true;
      actions.current = null;
      clearTimeout(timer);
      clearRefreshHold();
      queue.current = queue.current.then(close);
    };
  }, [active, generation]);

  const refresh = () => setGeneration(value => value + 1);
  const nearbyProbing =
    view.stage === 'idle' &&
    !view.unavailable &&
    (!view.state || (view.state.status === 'scanning' && !view.state.label));
  return {
    stage: view.stage,
    busy: !!view.busy,
    localTempLabel: view.state?.label ?? '',
    nearbyStatus: view.unavailable ?? view.state?.status ?? 'scanning',
    nearbyProbing,
    nearbyRefreshing: refreshing,
    nearbyPeers: view.state?.peers ?? [],
    selectedPeerLabel: view.selectedLabel ?? '',
    verifyDevice: view.stage === 'verify' ? view.device ?? null : null,
    approvedDevice: view.stage === 'connected' ? view.device ?? null : null,
    approvedPeer: view.device ? { id: view.device.id, name: deviceDisplayName(view.device) } : null,
    cancelledPeerName: deviceDisplayName(view.device),
    connectNearbyPeer: (peer: NearbyPairingPeer) => actions.current?.select(peer),
    approveVerifyDevice: (scope?: ApprovalScope) => view.device && actions.current?.decide(view.device, true, scope),
    rejectVerifyDevice: () => view.device && actions.current?.decide(view.device, false),
    refreshNearby: refresh,
    backToNearby: refresh,
    retryEntry: refresh,
    grantNearbyPermission: () => {
      void requestNearbyPermission()
        .then((granted) => {
          if (granted) refresh();
        })
        .catch(refresh);
    },
  };
}
