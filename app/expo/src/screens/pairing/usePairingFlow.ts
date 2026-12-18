import { useCallback, useEffect, useRef, useState } from 'react';
import { AppState } from 'react-native';
import { useTranslation } from 'react-i18next';
import { isDemoRuntime, parseEngineError, unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import type {
  EngineCandidate,
  EngineDevice,
  EngineEvent,
  EngineOperation,
  SensitiveTicket,
} from '@/engine/types';
import { useMessageStore } from '@/stores/messageStore';
import { usePairingUIStore } from './pairingStore';
import {
  classifyPairingInput,
  deviceApprovalKey,
  deviceDisplayName,
  formatCountdown,
  generateTempNumericLabel,
  hasDuplicateNearbyLabels,
  isDeviceConnected,
  needsDeviceApproval,
  type NearbyPairingPeer,
  type NearbyPairingStatus,
} from './pairingUtils';

export type PairingFlowTab = 'nearby' | 'enter' | 'show';
export type PairingFlowStage =
  | 'idle'
  | 'connecting'
  | 'verify'
  | 'waiting-remote'
  | 'connected'
  | 'cancelled'
  | 'expired'
  | 'error';

const NEARBY_WINDOW_MS = 120_000;

const DEMO_NEARBY_PEERS: readonly NearbyPairingPeer[] = [
  { handle: 'demo-nearby-1', instance: '0123456789abcdef0123456789abcdef', label: '4821' },
  { handle: 'demo-nearby-2', instance: 'fedcba9876543210fedcba9876543210', label: '7352' },
];

const DEMO_VERIFY_DEVICE: EngineDevice = {
  id: 'demo-macbook-pro',
  name: 'Mark 的 MacBook Pro',
  reported_name: 'Mark 的 MacBook Pro',
  trust: 'pending',
  fingerprint: 'A72C 09BF 83D1 E564 72A8 F9C0 16BE 4D35',
  revision: 1,
  lan_request_id: 'demo-lan-req-1',
  updated_ms: 0,
  device_info: { kind: 'computer', os: 'macos' },
  bindings: [
    {
      id: 'demo-lan-binding-1',
      instance_id: 'engine:lan',
      state: 'pending',
      sync_enabled: true,
      revision: 1,
      connection: 'connecting',
    },
  ],
};

export function usePairingFlow(focused: boolean) {
  const { t } = useTranslation();
  const mode = useEngineStore((s) => s.mode);
  const devices = useEngineStore((s) => s.devices);
  const pairingCode = useEngineStore((s) => s.pairingCode);

  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<PairingFlowTab>('nearby');
  const [stage, setStage] = useState<PairingFlowStage>('idle');
  const [busy, setBusy] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  const [localTempLabel, setLocalTempLabel] = useState('9263');
  const [nearbyExpiresAt, setNearbyExpiresAt] = useState(0);
  const [nearbyCountdown, setNearbyCountdown] = useState('02:00');
  const [nearbyPeers, setNearbyPeers] = useState<NearbyPairingPeer[]>([]);
  const [nearbyStatus, setNearbyStatus] = useState<NearbyPairingStatus>('scanning');
  const [demoVerifyDevice, setDemoVerifyDevice] = useState<EngineDevice | null>(null);
  const [cancelledPeerName, setCancelledPeerName] = useState('');

  const [creatingCode, setCreatingCode] = useState(false);
  const [codeError, setCodeError] = useState<string | null>(null);
  const [countdown, setCountdown] = useState('');

  const [ticket, setTicket] = useState<SensitiveTicket | null>(null);
  const [exportingTicket, setExportingTicket] = useState(false);
  const [foreground, setForeground] = useState(AppState.currentState === 'active');

  const [operationID, setOperationID] = useState<string | null>(null);
  const [operation, setOperation] = useState<EngineOperation | null>(null);
  const [verifyDeviceId, setVerifyDeviceId] = useState<string | null>(null);
  const [approvedPeer, setApprovedPeer] = useState<{ id: string; name: string } | null>(null);

  const startingRef = useRef(false);
  const opGeneration = useRef(0);
  const ticketGeneration = useRef(0);
  const exportingRef = useRef(false);
  const creatingCodeRef = useRef(false);
  const baselinePendingKeys = useRef<Set<string>>(new Set());

  const errorText = useCallback(
    (err: unknown) => {
      const code = parseEngineError(err).code;
      return t(`errors:engine.${code}`, { defaultValue: t('errors:engine.internal') });
    },
    [t],
  );

  const captureBaselinePending = useCallback(() => {
    baselinePendingKeys.current = new Set(
      useEngineStore
        .getState()
        .devices.filter(needsDeviceApproval)
        .map(deviceApprovalKey),
    );
  }, []);

  const clearTicket = useCallback(() => {
    ticketGeneration.current++;
    setTicket(null);
  }, []);

  // Inform global PairingApprovalHost while this inline sheet owns the interaction.
  useEffect(() => {
    usePairingUIStore.getState().setInlinePairingActive(open);
    return () => {
      usePairingUIStore.getState().setInlinePairingActive(false);
    };
  }, [open]);

  // Clear sensitive offline QR ticket whenever app backgrounds or screen loses focus.
  useEffect(() => {
    const sub = AppState.addEventListener('change', (state) => {
      const active = state === 'active';
      setForeground(active);
      if (!active) clearTicket();
    });
    return () => sub.remove();
  }, [clearTicket]);

  useEffect(() => {
    if (!focused || mode !== 'live') {
      clearTicket();
    }
  }, [focused, mode, clearTicket]);

  useEffect(() => {
    if (!ticket) return;
    const remain = Math.max(0, ticket.expires_at_ms - Date.now());
    const timer = setTimeout(clearTicket, remain);
    return () => clearTimeout(timer);
  }, [ticket, clearTicket]);

  // Live countdown for active 6-digit pairing code.
  useEffect(() => {
    if (!pairingCode) {
      setCountdown('');
      return;
    }
    const update = () => {
      const now = Date.now();
      if (pairingCode.expires_at_ms <= now) {
        setCountdown('');
        void useEngineStore.getState().refreshDevicesAndCandidates();
        return;
      }
      setCountdown(formatCountdown(pairingCode.expires_at_ms, now));
    };
    update();
    const timer = setInterval(update, 1000);
    return () => clearInterval(timer);
  }, [pairingCode]);

  // Live countdown for bounded nearby pairing window (2 minutes).
  useEffect(() => {
    if (!open || stage !== 'idle' || tab !== 'nearby' || !nearbyExpiresAt || nearbyStatus === 'denied') {
      return;
    }
    const update = () => {
      const now = Date.now();
      if (nearbyExpiresAt <= now) {
        setNearbyCountdown('00:00');
        setNearbyStatus('expired');
        setStage('expired');
        return;
      }
      setNearbyCountdown(formatCountdown(nearbyExpiresAt, now));
    };
    update();
    const timer = setInterval(update, 1000);
    return () => clearInterval(timer);
  }, [open, stage, tab, nearbyExpiresAt, nearbyStatus]);

  const generateCode = useCallback(async () => {
    if (creatingCodeRef.current || mode !== 'live') return;
    creatingCodeRef.current = true;
    setCreatingCode(true);
    setCodeError(null);
    try {
      await useEngineStore.getState().createPairingCode();
    } catch (err) {
      setCodeError(errorText(err));
    } finally {
      creatingCodeRef.current = false;
      setCreatingCode(false);
    }
  }, [mode, errorText]);

  // Auto-generate pairing code when user opens the "This phone's code" tab.
  useEffect(() => {
    if (open && stage === 'idle' && tab === 'show' && !pairingCode && !codeError && mode === 'live') {
      void generateCode();
    }
  }, [open, stage, tab, pairingCode, codeError, mode, generateCode]);

  // Watch active join/pair operation.
  useEffect(() => {
    if (!operationID || mode !== 'live') return;
    let reqSeq = 0;
    let disposed = false;

    const refresh = async () => {
      const current = ++reqSeq;
      try {
        const result = await unicEngineNative.getOperation(operationID);
        if (disposed || current !== reqSeq) return;
        setOperation(result);
        if (result.error?.code) {
          setOperationID(null);
          setErrorMessage(
            t(`errors:engine.${result.error.code}`, {
              defaultValue: t('errors:engine.internal'),
            }),
          );
          setStage('error');
          return;
        }
        if (result.pairing?.peer_id) {
          await useEngineStore.getState().refreshDevicesAndCandidates();
        }
      } catch (err) {
        if (disposed || current !== reqSeq) return;
        setOperationID(null);
        setErrorMessage(errorText(err));
        setStage('error');
      }
    };

    const events = unicEngineNative.addEventListener((raw) => {
      let event: EngineEvent;
      try {
        event = JSON.parse(raw) as EngineEvent;
      } catch {
        return;
      }
      if (event.kind === 'operations' && event.objects?.some(({ id }) => id === operationID)) {
        void refresh();
      }
    });
    const resync = unicEngineNative.addResyncListener(() => void refresh());
    const active = AppState.addEventListener('change', (state) => {
      if (state === 'active') void refresh();
    });
    void refresh();

    return () => {
      disposed = true;
      events.remove();
      resync.remove();
      active.remove();
    };
  }, [operationID, mode, errorText, t]);

  // Auto-advance stages as Engine devices update.
  useEffect(() => {
    if (!open || mode !== 'live') return;

    // 1. Connecting -> inline verify (or connected) once peer appears.
    if (stage === 'connecting') {
      const peerId = operation?.pairing?.peer_id;
      if (peerId) {
        const peer = devices.find((d) => d.id === peerId);
        if (peer) {
          if (needsDeviceApproval(peer)) {
            clearTicket();
            setVerifyDeviceId(peer.id);
            setStage('verify');
            return;
          }
          if (peer.trust === 'trusted' && isDeviceConnected(peer)) {
            setApprovedPeer({ id: peer.id, name: deviceDisplayName(peer) });
            setOperationID(null);
            setStage('connected');
            return;
          }
        }
      }
    }

    // 2. Showing own code/QR -> immediately clear secret & jump to inline verify when peer joins.
    if (stage === 'idle' && tab === 'show') {
      const incoming = devices.find(
        (d) => needsDeviceApproval(d) && !baselinePendingKeys.current.has(deviceApprovalKey(d)),
      );
      if (incoming) {
        clearTicket();
        setVerifyDeviceId(incoming.id);
        setStage('verify');
        return;
      }
    }

    // 3. Waiting for remote approval -> transition to connected as soon as binding connects.
    if (stage === 'waiting-remote' && approvedPeer) {
      const peer = devices.find((d) => d.id === approvedPeer.id);
      if (peer && isDeviceConnected(peer)) {
        setApprovedPeer({ id: peer.id, name: deviceDisplayName(peer) });
        setStage('connected');
      }
    }
  }, [open, mode, stage, tab, devices, operation, approvedPeer, clearTicket]);

  const demoMode = isDemoRuntime();
  const initNearbyWindow = useCallback(
    (rotate: boolean) => {
      const nextLabel =
        demoMode && !rotate ? '9263' : generateTempNumericLabel();
      setLocalTempLabel(nextLabel);
      setNearbyExpiresAt(Date.now() + NEARBY_WINDOW_MS);
      setNearbyCountdown('02:00');
      if (demoMode) {
        setNearbyPeers([...DEMO_NEARBY_PEERS]);
        setNearbyStatus('ready');
      } else {
        setNearbyPeers([]);
        setNearbyStatus('scanning');
      }
    },
    [demoMode],
  );

  const resetTransient = useCallback(() => {
    opGeneration.current++;
    clearTicket();
    setOperationID(null);
    setOperation(null);
    setVerifyDeviceId(null);
    setDemoVerifyDevice(null);
    setApprovedPeer(null);
    setCancelledPeerName('');
    setErrorMessage(null);
    setCodeError(null);
    setBusy(false);
    setStage('idle');
  }, [clearTicket]);

  const openAddDevice = useCallback(() => {
    captureBaselinePending();
    resetTransient();
    initNearbyWindow(false);
    setTab('nearby');
    setOpen(true);
  }, [captureBaselinePending, resetTransient, initNearbyWindow]);

  const openCodeSheet = useCallback(
    (initialTab: PairingFlowTab = 'nearby') => {
      captureBaselinePending();
      resetTransient();
      if (initialTab === 'nearby') {
        initNearbyWindow(false);
      }
      setTab(initialTab);
      setOpen(true);
    },
    [captureBaselinePending, resetTransient, initNearbyWindow],
  );

  const refreshNearby = useCallback(() => {
    initNearbyWindow(true);
    setStage('idle');
    setTab('nearby');
  }, [initNearbyWindow]);

  const grantNearbyPermission = useCallback(() => {
    initNearbyWindow(false);
    setStage('idle');
  }, [initNearbyWindow]);

  const connectNearbyPeer = useCallback(
    (peer: NearbyPairingPeer) => {
      if (hasDuplicateNearbyLabels(nearbyPeers) || nearbyStatus === 'duplicate') return;
      if (demoMode) {
        setStage('connecting');
        const generation = ++opGeneration.current;
        setTimeout(() => {
          if (generation !== opGeneration.current) return;
          setDemoVerifyDevice({
            ...DEMO_VERIFY_DEVICE,
            name: peer.label === '7352' ? 'Mark 的 iPad' : 'Mark 的 MacBook Pro',
            reported_name: peer.label === '7352' ? 'Mark 的 iPad' : 'Mark 的 MacBook Pro',
          });
          setStage('verify');
        }, 320);
        return;
      }
      setStage('connecting');
    },
    [nearbyPeers, nearbyStatus, demoMode],
  );

  const backToNearby = useCallback(() => {
    resetTransient();
    initNearbyWindow(true);
    setTab('nearby');
  }, [resetTransient, initNearbyWindow]);

  const selectTab = useCallback(
    (nextTab: PairingFlowTab) => {
      if (nextTab !== 'show') {
        clearTicket();
      } else {
        setCodeError(null);
      }
      setErrorMessage(null);
      setTab(nextTab);
    },
    [clearTicket],
  );

  const close = useCallback(() => {
    if (stage === 'verify' && verifyDeviceId) {
      const device = useEngineStore.getState().devices.find((d) => d.id === verifyDeviceId);
      if (device && needsDeviceApproval(device)) {
        usePairingUIStore.getState().dismissApprovalKey(deviceApprovalKey(device));
      }
    }
    setOpen(false);
    resetTransient();
  }, [stage, verifyDeviceId, resetTransient]);

  const startOperation = useCallback(
    async (action: () => Promise<string>) => {
      if (startingRef.current) return;
      startingRef.current = true;
      captureBaselinePending();
      clearTicket();
      const generation = ++opGeneration.current;
      setErrorMessage(null);
      setOperation(null);
      setOperationID(null);
      setVerifyDeviceId(null);
      setApprovedPeer(null);
      setStage('connecting');
      setOpen(true);
      try {
        const id = await action();
        if (generation === opGeneration.current) {
          setOperationID(id);
        }
      } catch (err) {
        if (generation === opGeneration.current) {
          setErrorMessage(errorText(err));
          setStage('error');
        }
      } finally {
        startingRef.current = false;
      }
    },
    [captureBaselinePending, clearTicket, errorText],
  );

  const submitInput = useCallback(
    (rawInput: string) => {
      const classified = classifyPairingInput(rawInput);
      const store = useEngineStore.getState();
      if (classified.kind === 'code') {
        void startOperation(() => store.joinByCode(classified.normalized));
      } else if (classified.kind === 'ticket') {
        void startOperation(() => store.joinByTicket(classified.normalized));
      } else if (classified.kind === 'temp_label') {
        setErrorMessage(t('settingsSync:pairing.tempLabelNotCode'));
        if (stage !== 'idle') {
          setStage('error');
        }
      } else {
        setErrorMessage(t('settingsSync:pairing.invalidInput'));
        if (stage !== 'idle') {
          setStage('error');
        }
      }
    },
    [startOperation, stage, t],
  );

  const pairCandidate = useCallback(
    (candidate: EngineCandidate) => {
      const store = useEngineStore.getState();
      void startOperation(() => store.pairCandidate(candidate));
    },
    [startOperation],
  );

  const exportOfflineTicket = useCallback(async () => {
    if (exportingRef.current || mode !== 'live') return;
    exportingRef.current = true;
    setExportingTicket(true);
    setCodeError(null);
    const generation = ++ticketGeneration.current;
    try {
      const result = await useEngineStore.getState().exportPairingTicket();
      if (generation === ticketGeneration.current && result.expires_at_ms > Date.now()) {
        setTicket(result);
      }
    } catch (err) {
      if (generation === ticketGeneration.current) {
        setCodeError(errorText(err));
      }
    } finally {
      exportingRef.current = false;
      setExportingTicket(false);
    }
  }, [mode, errorText]);

  const copyPairingCode = useCallback(async () => {
    if (!pairingCode?.code) return;
    try {
      await unicEngineNative.copyPlainText(pairingCode.code);
      useMessageStore.getState().showMessage(t('errors:copy.copied'), 'success');
    } catch (err) {
      setCodeError(errorText(err));
    }
  }, [pairingCode, t, errorText]);

  const copyOfflineTicket = useCallback(async () => {
    if (!ticket) return;
    if (ticket.expires_at_ms <= Date.now()) {
      clearTicket();
      return;
    }
    try {
      await unicEngineNative.copyPairingTicket(ticket.ticket, ticket.expires_at_ms);
      useMessageStore.getState().showMessage(t('errors:copy.copied'), 'success');
    } catch (err) {
      setCodeError(errorText(err));
    }
  }, [ticket, clearTicket, t, errorText]);

  const cancelCode = useCallback(async () => {
    try {
      await useEngineStore.getState().cancelPairingCode();
    } catch (err) {
      setCodeError(errorText(err));
    }
  }, [errorText]);

  const verifyDevice: EngineDevice | null =
    demoVerifyDevice ??
    (verifyDeviceId ? (devices.find((d) => d.id === verifyDeviceId) ?? null) : null);

  // Use the scoped sheet even if a LAN request arrives during live code pairing.
  useEffect(() => {
    if (open && !demoVerifyDevice && verifyDevice?.lan_request_id) {
      setOpen(false);
      resetTransient();
    }
  }, [open, demoVerifyDevice, verifyDevice?.lan_request_id, resetTransient]);

  const approveVerifyDevice = useCallback(async () => {
    if (!verifyDevice || busy) return;
    if (demoVerifyDevice) {
      setApprovedPeer({ id: demoVerifyDevice.id, name: deviceDisplayName(demoVerifyDevice) });
      setDemoVerifyDevice(null);
      setStage('connected');
      return;
    }
    if (verifyDevice.lan_request_id) return;
    setBusy(true);
    setErrorMessage(null);
    const targetName = deviceDisplayName(verifyDevice);
    const targetId = verifyDevice.id;
    try {
      await useEngineStore.getState().approveDevice(verifyDevice, verifyDevice.fingerprint);
      const updated = useEngineStore.getState().devices.find((d) => d.id === targetId);
      setApprovedPeer({ id: targetId, name: deviceDisplayName(updated) || targetName });
      setOperationID(null);
      setVerifyDeviceId(null);
      if (isDeviceConnected(updated)) {
        setStage('connected');
      } else {
        setStage('waiting-remote');
      }
    } catch (err) {
      setErrorMessage(errorText(err));
    } finally {
      setBusy(false);
    }
  }, [verifyDevice, demoVerifyDevice, busy, errorText]);

  const rejectVerifyDevice = useCallback(async () => {
    if (!verifyDevice || busy) return;
    const peerLabel = deviceDisplayName(verifyDevice);
    if (demoVerifyDevice) {
      setDemoVerifyDevice(null);
      setCancelledPeerName(peerLabel);
      setStage('cancelled');
      return;
    }
    if (verifyDevice.lan_request_id || verifyDevice.trust !== 'pending') return;
    setBusy(true);
    setErrorMessage(null);
    try {
      await useEngineStore.getState().unpairDevice(verifyDevice.id, verifyDevice.revision);
      setVerifyDeviceId(null);
      setCancelledPeerName(peerLabel);
      setStage('cancelled');
    } catch (err) {
      setErrorMessage(errorText(err));
    } finally {
      setBusy(false);
    }
  }, [verifyDevice, demoVerifyDevice, busy, errorText]);

  const retryEntry = useCallback(() => {
    opGeneration.current++;
    setOperationID(null);
    setOperation(null);
    setErrorMessage(null);
    setTab('enter');
    setStage('idle');
  }, []);

  const handshakeStageIndex = (() => {
    const phase = operation?.phase ?? 'resolving';
    if (phase === 'connecting') return 1;
    if (phase === 'handshaking' || phase === 'completed' || phase === 'succeeded') return 2;
    return 0;
  })();

  return {
    open,
    tab,
    stage,
    busy,
    errorMessage,
    creatingCode,
    codeError,
    pairingCode,
    countdown,
    localTempLabel,
    nearbyCountdown,
    nearbyPeers,
    nearbyStatus,
    cancelledPeerName,
    ticket: focused && foreground ? ticket : null,
    exportingTicket,
    verifyDevice,
    approvedPeer,
    handshakeStageIndex,

    openAddDevice,
    openCodeSheet,
    selectTab,
    close,
    submitInput,
    pairCandidate,
    refreshNearby,
    connectNearbyPeer,
    grantNearbyPermission,
    backToNearby,
    generateCode,
    cancelCode,
    copyPairingCode,
    exportOfflineTicket,
    clearTicket,
    copyOfflineTicket,
    approveVerifyDevice,
    rejectVerifyDevice,
    retryEntry,
  };
}
