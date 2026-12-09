import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { unicEngineNative } from '@/engine/nativeModule';
import { buildDeviceNameMap } from '@/engine/mapper';
import { useEngineStore } from '@/engine/store';
import type { ReceivedContent } from '@/engine/types';
import {
  acquireOperationsWatcher,
  formatBytesPair,
  formatTransferSpeed,
  shouldDisplayTransfer,
  useEngineOperationsStore,
} from '@/stores/engineOperationsStore';
import { formatFileSize } from '@/utils';
import type { HomeTransferDockMode } from './HomeTransferDock';

export interface IosTransferDockModel {
  mode: HomeTransferDockMode;
  progress: number;
  title: string;
  subtitle: string;
  dotColor: string;
  actionLabel?: string;
  actionBusy?: boolean;
  onActionPress?: () => void;
}

export interface IosTransferSummaryResult {
  dock: IosTransferDockModel | null;
  hasAnyTransferOrReceive: boolean;
  totalBadgeCount: number;
}

function routeShortLabel(route: string, lanDirectLabel: string): string {
  if (route === 'lan_direct') return lanDirectLabel;
  if (route === 'relay') return 'Relay';
  if (route === 'hybrid') return 'Hybrid';
  if (route === 'p2p') return 'P2P';
  return '';
}

function describeReceived(
  entry: ReceivedContent,
  t: (key: string, opts?: Record<string, unknown>) => string,
): string {
  const parts = entry.content?.parts ?? [];
  const fileParts = parts.filter((p) => p.kind === 'file');
  if (fileParts.length > 1) return t('history:receiveQueue.filesCount', { count: fileParts.length });
  if (fileParts.length === 1) return fileParts[0].name || t('history:kind.file');
  if (parts.some((p) => p.mime?.startsWith('image/'))) return t('history:receiveQueue.imageContent');
  if (parts.some((p) => p.mime === 'text/plain' || p.mime === 'text/html')) {
    return t('history:receiveQueue.textContent');
  }
  return t('history:receiveQueue.clipboardContent');
}

/**
 * 汇总 iOS 首页底部传输浮窗、网格接收占位卡与灵动岛 / 锁屏 Live Activity 状态。
 */
export function useIosTransferSummary(isDark: boolean): IosTransferSummaryResult {
  const { t } = useTranslation();
  const mode = useEngineStore((s) => s.mode);
  const devices = useEngineStore((s) => s.devices);
  const received = useEngineStore((s) => s.received);
  const transfers = useEngineOperationsStore((s) => s.transfers);
  const [copyingId, setCopyingId] = useState<string | null>(null);
  const lastLiveSig = useRef<string | null>(null);

  useEffect(() => {
    if (mode !== 'live') return;
    return acquireOperationsWatcher();
  }, [mode]);

  const deviceNames = useMemo(() => buildDeviceNameMap(devices), [devices]);

  const deviceNameOf = useCallback(
    (peerId?: string) => {
      if (!peerId) return t('history:receiveQueue.remoteDevice');
      return deviceNames.get(peerId) ?? peerId.slice(0, 8);
    },
    [deviceNames, t],
  );

  const visibleActive = useMemo(() => {
    const now = Date.now();
    return transfers.filter((item) => item.phase === 'active' && shouldDisplayTransfer(item, now));
  }, [transfers]);

  const activeSends = useMemo(
    () => visibleActive.filter((item) => item.direction === 'send'),
    [visibleActive],
  );
  const activeReceives = useMemo(
    () => visibleActive.filter((item) => item.direction === 'receive'),
    [visibleActive],
  );
  const failedTransfers = useMemo(
    () => transfers.filter((item) => item.phase === 'failed'),
    [transfers],
  );
  const pendingReceived = useMemo(
    () => received.filter((r) => r.apply_state !== 'applied'),
    [received],
  );

  const handleCopyReceived = useCallback(async (entry: ReceivedContent) => {
    setCopyingId(entry.receipt_id);
    try {
      await useEngineStore.getState().applyReceivedToClipboard(entry.receipt_id);
    } finally {
      setCopyingId(null);
    }
  }, []);

  const blue = isDark ? '#0A84FF' : '#007AFF';
  const green = isDark ? '#30D158' : '#34C759';
  const red = isDark ? '#FF453A' : '#FF3B30';

  const dock = useMemo<IosTransferDockModel | null>(() => {
    if (mode !== 'live') return null;

    // 1. Concurrent send + receive
    if (activeSends.length > 0 && activeReceives.length > 0) {
      const sendPct = Math.round(
        (activeSends.reduce((s, i) => s + i.progress, 0) / activeSends.length) * 100,
      );
      const recvPct = Math.round(
        (activeReceives.reduce((s, i) => s + i.progress, 0) / activeReceives.length) * 100,
      );
      const avg = (sendPct + recvPct) / 200;
      const totalCount = activeSends.length + activeReceives.length;
      return {
        mode: 'both',
        progress: avg,
        title: `${t('history:transfer.bothActive', { count: totalCount })} · ${Math.round(avg * 100)}%`,
        subtitle: t('history:transfer.bothSub', { sendPct, recvPct }),
        dotColor: blue,
      };
    }

    // 2. Active receive(s)
    if (activeReceives.length > 0) {
      const primary = activeReceives[0];
      const pct = Math.round(primary.progress * 100);
      const sender = deviceNameOf(primary.peerId);
      const route = routeShortLabel(primary.route, t('history:transfer.routeLanDirect'));
      const parts =
        primary.partCount > 1
          ? t('history:transfer.filesProgress', {
              current: Math.min(primary.partIndex + 1, primary.partCount),
              total: primary.partCount,
            })
          : '';
      const bytes = formatBytesPair(primary.bytesTransferred, primary.totalBytes);
      const speed = formatTransferSpeed(primary.speedBps);
      const sub = [route, parts, bytes, speed].filter(Boolean).join(' · ') || `${pct}%`;
      return {
        mode: 'receiving',
        progress: primary.progress,
        title: t('history:transfer.receivingFrom', { device: sender }),
        subtitle: sub,
        dotColor: green,
      };
    }

    // 3. Active send(s)
    if (activeSends.length > 0) {
      const primary = activeSends[0];
      const pct = Math.round(primary.progress * 100);
      const targetCount = primary.targets.length;
      const targetName = deviceNameOf(primary.peerId);
      const title =
        targetCount > 1
          ? `${t('history:transfer.sendingToCount', { count: targetCount })} · ${pct}%`
          : `${t('history:transfer.sendingTo', { device: targetName })} · ${pct}%`;
      const route = routeShortLabel(primary.route, t('history:transfer.routeLanDirect'));
      const bytes = formatBytesPair(primary.bytesTransferred, primary.totalBytes);
      const speed = formatTransferSpeed(primary.speedBps);
      const sub = [route, bytes, speed].filter(Boolean).join(' · ') || `${pct}%`;
      return {
        mode: 'sending',
        progress: primary.progress,
        title,
        subtitle: sub,
        dotColor: blue,
      };
    }

    // 4. Failed transfer
    if (failedTransfers.length > 0) {
      const primary = failedTransfers[0];
      const peer = deviceNameOf(primary.peerId);
      const bytes = formatBytesPair(primary.bytesTransferred, primary.totalBytes);
      return {
        mode: 'failed',
        progress: primary.progress,
        title:
          primary.direction === 'receive'
            ? t('history:transfer.receiveFailed', { device: peer })
            : t('history:transfer.sendFailed', { device: peer }),
        subtitle: [primary.errorMessage, bytes].filter(Boolean).join(' · ') || t('history:transfer.failed'),
        dotColor: red,
        actionLabel: t('history:transfer.retryAction'),
      };
    }

    // 5. Completed receive awaiting manual copy
    if (pendingReceived.length > 0) {
      const latest = pendingReceived[0];
      const sender = latest.peer_id
        ? deviceNameOf(latest.peer_id)
        : latest.channel_id || t('history:receiveQueue.remoteDevice');
      const desc = describeReceived(latest, t);
      const sizeStr = latest.content?.total_size ? formatFileSize(latest.content.total_size) : '';
      return {
        mode: 'received_ready',
        progress: 1,
        title: t('history:transfer.receivedReady', { device: sender }),
        subtitle: [desc, sizeStr].filter(Boolean).join(' · '),
        dotColor: green,
        actionLabel: t('history:transfer.copyAction'),
        actionBusy: copyingId === latest.receipt_id,
        onActionPress: () => void handleCopyReceived(latest),
      };
    }

    return null;
  }, [
    mode,
    activeSends,
    activeReceives,
    failedTransfers,
    pendingReceived,
    deviceNameOf,
    t,
    blue,
    green,
    red,
    copyingId,
    handleCopyReceived,
  ]);

  // Sync Dynamic Island & Lock Screen Live Activity for Send, Receive, and Both directions.
  useEffect(() => {
    if (mode !== 'live') return;
    if (activeSends.length === 0 && activeReceives.length === 0) {
      if (lastLiveSig.current && !lastLiveSig.current.startsWith('terminal:')) {
        const latestDone = transfers[0];
        if (latestDone && (latestDone.phase === 'done' || latestDone.phase === 'relay_stored' || latestDone.phase === 'failed')) {
          const dir = latestDone.direction;
          const peer = deviceNameOf(latestDone.peerId);
          const phase =
            latestDone.phase === 'done'
              ? 'success'
              : latestDone.phase === 'relay_stored'
                ? 'relay_stored'
                : 'failed';
          const sig = `terminal:${latestDone.id}:${phase}`;
          if (lastLiveSig.current !== sig) {
            lastLiveSig.current = sig;
            void unicEngineNative.updateSendLiveActivity({
              contentTitle: latestDone.contentKind || t('history:receiveQueue.clipboardContent'),
              contentKind: latestDone.contentKind || 'file',
              direction: dir,
              phase,
              progress: 1,
              targetSummary:
                dir === 'receive'
                  ? t('history:transfer.fromDevice', { device: peer })
                  : t('history:transfer.sendingTo', { device: peer }),
              targetCount: Math.max(1, latestDone.targets.length),
              succeededCount: phase === 'failed' ? 0 : Math.max(1, latestDone.targets.length),
              failedCount: phase === 'failed' ? 1 : 0,
              route: latestDone.route,
              detailText:
                phase === 'failed'
                  ? t('history:transfer.liveRetryHint')
                  : t('history:transfer.justFinished'),
              etaText:
                phase === 'failed'
                  ? t('history:transfer.liveRetryHint')
                  : t('history:transfer.completed'),
            });
          }
        }
      }
      return;
    }

    const direction: 'send' | 'receive' | 'both' =
      activeSends.length > 0 && activeReceives.length > 0
        ? 'both'
        : activeReceives.length > 0
          ? 'receive'
          : 'send';
    const primary = activeReceives[0] ?? activeSends[0];
    const allActive = [...activeSends, ...activeReceives];
    const avgProgress = allActive.reduce((sum, item) => sum + item.progress, 0) / allActive.length;
    const roundedPct = Math.round(avgProgress * 100);
    const peer = deviceNameOf(primary.peerId);
    const targetSummary =
      direction === 'both'
        ? t('history:transfer.bothActive', { count: allActive.length })
        : direction === 'receive'
          ? t('history:transfer.fromDevice', { device: peer })
          : primary.targets.length > 1
            ? t('history:transfer.sendingToCount', { count: primary.targets.length })
            : t('history:transfer.sendingTo', { device: peer });

    const bytes = formatBytesPair(primary.bytesTransferred, primary.totalBytes);
    const speed = formatTransferSpeed(primary.speedBps);
    const detailText =
      [bytes, speed].filter(Boolean).join(' · ') ||
      (direction === 'receive'
        ? t('history:transfer.liveRecvDetail')
        : direction === 'both'
          ? t('history:transfer.liveBothDetail')
          : t('history:transfer.liveSendDetail'));

    const etaText =
      primary.etaSeconds != null
        ? t('history:transfer.etaSeconds', { seconds: primary.etaSeconds })
        : t('history:transfer.etaFinishing');

    const sig = `${direction}|${roundedPct}|${targetSummary}|${primary.route}|${etaText}`;
    if (lastLiveSig.current === sig) return;
    lastLiveSig.current = sig;

    void unicEngineNative.updateSendLiveActivity({
      contentTitle: detailText,
      contentKind: primary.contentKind || 'file',
      direction,
      phase: 'sending',
      progress: avgProgress,
      targetSummary,
      targetCount: Math.max(1, allActive.length),
      succeededCount: 0,
      failedCount: 0,
      route: primary.route,
      detailText,
      etaText,
    });
  }, [mode, activeSends, activeReceives, transfers, deviceNameOf, t]);

  const totalBadgeCount = visibleActive.length + pendingReceived.length;
  const hasAnyTransferOrReceive = transfers.length > 0 || received.length > 0;

  return {
    dock,
    hasAnyTransferOrReceive,
    totalBadgeCount,
  };
}
