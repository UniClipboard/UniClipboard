import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { unicEngineNative } from '@/engine/nativeModule';
import { buildDeviceNameMap } from '@/engine/mapper';
import { useEngineStore } from '@/engine/store';
import type { ReceivedContent } from '@/engine/types';
import {
  acquireOperationsWatcher,
  formatBytesPair,
  formatTransferEta,
  formatTransferSpeed,
  shouldDisplayTransfer,
  useEngineOperationsStore,
  type EngineTransferItem,
} from '@/stores/engineOperationsStore';
import type { ClipboardItem } from '@/types/clipboard';
import { formatFileSize } from '@/utils';
import type { HomeTransferDockMode } from './HomeTransferDock';
import type { TransferFeedbackModel } from './HomeTransferFeedbackPill';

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
  feedbackPill: TransferFeedbackModel | null;
  receivingTransfers: EngineTransferItem[];
  hasInFlightTransfers: boolean;
  totalBadgeCount: number;
  notifyLocalRead: (autoSend: boolean, item?: ClipboardItem) => void;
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

interface EphemeralBanner {
  kind: 'auto_copied' | 'auto_sent' | 'saved_local' | 'copied_done';
  title: string;
  subtitle?: string;
  item?: ClipboardItem;
}

/**
 * 汇总 iOS 首页的就地接收占位卡、底部极简传输胶囊、收发反馈胶囊与灵动岛 Live Activity。
 *
 * 规则：
 * 1. 单条接收且用户停在首页顶部（!scrolledDown）时，占位卡已在 #1 位展示进度，
 *    底部不重复弹进度 Dock；滚离顶部、发送中、多任务并发或失败时才浮出底部 Dock。
 * 2. 打开「收到自动复制」时，仅弹纯提示胶囊（无复制按钮，2.6s 自动消失）；
 *    关闭「收到自动复制」时，才显示「复制」按钮。
 * 3. 打开「复制自动发送」时，读取后弹纯提示；关闭时弹「已存入本机历史」+ 可选「发送」按钮。
 */
export function useIosTransferSummary(
  isDark: boolean,
  options?: {
    scrolledDown?: boolean;
    hasInlinePlaceholder?: boolean;
    onQuickSendItem?: (item: ClipboardItem) => void;
  },
): IosTransferSummaryResult {
  const scrolledDown = options?.scrolledDown ?? false;
  const hasInlinePlaceholder = options?.hasInlinePlaceholder ?? true;
  const onQuickSendItem = options?.onQuickSendItem;

  const { t } = useTranslation();
  const mode = useEngineStore((s) => s.mode);
  const devices = useEngineStore((s) => s.devices);
  const received = useEngineStore((s) => s.received);
  const autoApplyReceived = useEngineStore((s) => s.autoApplyReceived);
  const lastAutoAppliedReceipt = useEngineStore((s) => s.lastAutoAppliedReceipt);
  const transfers = useEngineOperationsStore((s) => s.transfers);

  const [copyingId, setCopyingId] = useState<string | null>(null);
  const [dismissedReceiptIds, setDismissedReceiptIds] = useState<ReadonlySet<string>>(
    () => new Set(),
  );
  const [ephemeralBanner, setEphemeralBanner] = useState<EphemeralBanner | null>(null);
  const bannerTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const lastHandledAutoApplyRef = useRef<string | null>(null);
  const lastLiveSig = useRef<string | null>(null);

  useEffect(() => {
    if (mode !== 'live') return;
    return acquireOperationsWatcher();
  }, [mode]);

  useEffect(
    () => () => {
      if (bannerTimerRef.current) clearTimeout(bannerTimerRef.current);
    },
    [],
  );

  const showEphemeralBanner = useCallback((banner: EphemeralBanner, durationMs: number) => {
    if (bannerTimerRef.current) clearTimeout(bannerTimerRef.current);
    setEphemeralBanner(banner);
    if (durationMs > 0) {
      bannerTimerRef.current = setTimeout(() => {
        setEphemeralBanner(null);
        bannerTimerRef.current = null;
      }, durationMs);
    }
  }, []);

  const dismissEphemeralBanner = useCallback(() => {
    if (bannerTimerRef.current) clearTimeout(bannerTimerRef.current);
    bannerTimerRef.current = null;
    setEphemeralBanner(null);
  }, []);

  const deviceNames = useMemo(() => buildDeviceNameMap(devices), [devices]);

  const deviceNameOf = useCallback(
    (peerId?: string) => {
      if (!peerId) return t('history:receiveQueue.remoteDevice');
      return deviceNames.get(peerId) ?? peerId.slice(0, 8);
    },
    [deviceNames, t],
  );

  // Trigger pure-info banner when Auto-copy automatically applies an incoming receipt.
  useEffect(() => {
    if (!autoApplyReceived || !lastAutoAppliedReceipt) return;
    const { receipt, appliedAtMs } = lastAutoAppliedReceipt;
    const sig = `${receipt.receipt_id}:${appliedAtMs}`;
    if (lastHandledAutoApplyRef.current === sig) return;
    lastHandledAutoApplyRef.current = sig;

    const sender = receipt.peer_id
      ? deviceNameOf(receipt.peer_id)
      : receipt.channel_id || t('history:receiveQueue.remoteDevice');
    showEphemeralBanner(
      {
        kind: 'auto_copied',
        title: t('history:transfer.autoCopiedPill', { device: sender }),
        subtitle: describeReceived(receipt, t),
      },
      3500,
    );
  }, [autoApplyReceived, lastAutoAppliedReceipt, deviceNameOf, showEphemeralBanner, t]);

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

  const receivingTransfers = useMemo(
    () => [
      ...activeReceives,
      ...failedTransfers.filter((item) => item.direction === 'receive'),
    ],
    [activeReceives, failedTransfers],
  );

  const pendingManualReceived = useMemo(
    () =>
      autoApplyReceived
        ? []
        : received.filter(
            (r) => r.apply_state !== 'applied' && !dismissedReceiptIds.has(r.receipt_id),
          ),
    [autoApplyReceived, received, dismissedReceiptIds],
  );

  const handleCopyReceived = useCallback(
    async (entry: ReceivedContent) => {
      setCopyingId(entry.receipt_id);
      try {
        await useEngineStore.getState().applyReceivedToClipboard(entry.receipt_id);
        showEphemeralBanner(
          {
            kind: 'copied_done',
            title: t('history:transfer.copiedToClipboard'),
          },
          1800,
        );
      } finally {
        setCopyingId(null);
      }
    },
    [showEphemeralBanner, t],
  );

  const handleDismissManualReceipt = useCallback((receiptId: string) => {
    setDismissedReceiptIds((prev) => {
      const next = new Set(prev);
      next.add(receiptId);
      return next;
    });
  }, []);

  const notifyLocalRead = useCallback(
    (autoSend: boolean, item?: ClipboardItem) => {
      if (autoSend) {
        showEphemeralBanner(
          {
            kind: 'auto_sent',
            title: t('history:transfer.autoSentPill'),
          },
          2400,
        );
      } else {
        showEphemeralBanner(
          {
            kind: 'saved_local',
            title: t('history:transfer.savedLocalTitle'),
            subtitle: t('history:transfer.savedLocalSub'),
            item,
          },
          4500,
        );
      }
    },
    [showEphemeralBanner, t],
  );

  const blue = isDark ? '#0A84FF' : '#007AFF';
  const green = isDark ? '#30D158' : '#34C759';
  const red = isDark ? '#FF453A' : '#FF3B30';

  const dock = useMemo<IosTransferDockModel | null>(() => {
    if (mode !== 'live') return null;

    // Suppress duplicate bottom dock only when Grid view already displays a single #1 placeholder card at top.
    const onlySingleVisibleReceive =
      hasInlinePlaceholder &&
      activeReceives.length === 1 &&
      activeSends.length === 0 &&
      failedTransfers.length === 0 &&
      !scrolledDown;
    if (onlySingleVisibleReceive) return null;

    // 1. Concurrent send + receive (or multiple active transfers)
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

    // 2. Active receive(s) when scrolled down or >1 simultaneous receives
    if (activeReceives.length > 0) {
      const primary = activeReceives[0];
      const pct = Math.round(primary.progress * 100);
      const sender = deviceNameOf(primary.peerId);
      const route = routeShortLabel(primary.route, t('history:transfer.routeLanDirect'));
      const bytes = formatBytesPair(primary.bytesTransferred, primary.totalBytes);
      const speed = formatTransferSpeed(primary.speedBps);
      const sub = [route, bytes, speed].filter(Boolean).join(' · ') || `${pct}%`;
      return {
        mode: 'receiving',
        progress: primary.progress,
        title:
          activeReceives.length > 1
            ? `${t('history:transfer.bothActive', { count: activeReceives.length })} · ${pct}%`
            : t('history:transfer.receivingFrom', { device: sender }),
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
        subtitle:
          [primary.errorMessage, bytes].filter(Boolean).join(' · ') ||
          t('history:transfer.failed'),
        dotColor: red,
        actionLabel: t('history:transfer.retryAction'),
      };
    }

    return null;
  }, [
    mode,
    scrolledDown,
    hasInlinePlaceholder,
    activeSends,
    activeReceives,
    failedTransfers,
    deviceNameOf,
    t,
    blue,
    green,
    red,
  ]);

  const feedbackPill = useMemo<TransferFeedbackModel | null>(() => {
    if (mode !== 'live' || dock != null) return null;

    // Auto-copy OFF: actionable Copy pill for latest unapplied receipt
    if (!autoApplyReceived && pendingManualReceived.length > 0) {
      const latest = pendingManualReceived[0];
      const sender = latest.peer_id
        ? deviceNameOf(latest.peer_id)
        : latest.channel_id || t('history:receiveQueue.remoteDevice');
      const desc = describeReceived(latest, t);
      const sizeStr = latest.content?.total_size ? formatFileSize(latest.content.total_size) : '';
      return {
        kind: 'manual_copy',
        title: t('history:transfer.receivedReady', { device: sender }),
        subtitle: [desc, sizeStr].filter(Boolean).join(' · '),
        actionLabel: t('history:transfer.copyAction'),
        actionBusy: copyingId === latest.receipt_id,
        onActionPress: () => void handleCopyReceived(latest),
        onDismiss: () => handleDismissManualReceipt(latest.receipt_id),
      };
    }

    if (!ephemeralBanner) return null;

    if (ephemeralBanner.kind === 'saved_local') {
      const targetItem = ephemeralBanner.item;
      return {
        kind: 'saved_local',
        title: ephemeralBanner.title,
        subtitle: ephemeralBanner.subtitle,
        actionLabel: targetItem && onQuickSendItem ? t('history:transfer.quickSendAction') : undefined,
        onActionPress:
          targetItem && onQuickSendItem
            ? () => {
                dismissEphemeralBanner();
                onQuickSendItem(targetItem);
              }
            : undefined,
        onDismiss: dismissEphemeralBanner,
      };
    }

    return {
      kind: ephemeralBanner.kind,
      title: ephemeralBanner.title,
      subtitle: ephemeralBanner.subtitle,
    };
  }, [
    mode,
    dock,
    autoApplyReceived,
    pendingManualReceived,
    ephemeralBanner,
    copyingId,
    deviceNameOf,
    handleCopyReceived,
    handleDismissManualReceipt,
    onQuickSendItem,
    dismissEphemeralBanner,
    t,
  ]);

  // Sync Dynamic Island & Lock Screen Live Activity for Send, Receive, and Both directions.
  useEffect(() => {
    if (mode !== 'live') return;
    if (activeSends.length === 0 && activeReceives.length === 0) {
      if (lastLiveSig.current && !lastLiveSig.current.startsWith('terminal:')) {
        const latestDone = transfers[0];
        if (
          latestDone &&
          (latestDone.phase === 'done' ||
            latestDone.phase === 'relay_stored' ||
            latestDone.phase === 'failed')
        ) {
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
      formatTransferEta(primary.etaSeconds, t) || t('history:transfer.etaFinishing');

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

  const totalBadgeCount = visibleActive.length + failedTransfers.length;
  const hasInFlightTransfers = totalBadgeCount > 0;

  return {
    dock,
    feedbackPill,
    receivingTransfers,
    hasInFlightTransfers,
    totalBadgeCount,
    notifyLocalRead,
  };
}
