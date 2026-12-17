import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Easing, useSharedValue, withTiming } from 'react-native-reanimated';
import type { ActionMenuItem } from '@/utils/actionMenuItems';
import type { DisplayKind } from '@/utils/displayKind';

export type DockSectionId = 'content' | 'organize' | 'plugins';

export interface DockSection {
  id: DockSectionId;
  items: ActionMenuItem[];
}

export const DELETE_CONFIRM_TIMEOUT_MS = 3000;

const CONTENT_KEYS = new Set(['openBrowser', 'selectText', 'copyPlain', 'saveImage', 'saveFile']);
const ORGANIZE_KEYS = new Set(['resend', 'share', 'togglePin', 'editTags', 'select']);

function isPluginAction(key: string): boolean {
  return key.startsWith('engine-action:');
}

function getRailPriority(key: string, displayKind: DisplayKind): number {
  const orderByKind: Record<DisplayKind, string[]> = {
    url: ['openBrowser', 'selectText', 'select', 'copyPlain', 'share', 'togglePin', 'editTags', 'resend'],
    text: ['selectText', 'select', 'copyPlain', 'share', 'togglePin', 'editTags', 'resend'],
    image: ['saveImage', 'select', 'share', 'togglePin', 'editTags', 'resend'],
    file: ['saveFile', 'select', 'share', 'togglePin', 'editTags', 'resend'],
    group: ['saveFile', 'select', 'share', 'togglePin', 'editTags', 'resend'],
  };
  const order = orderByKind[displayKind];
  const idx = order.indexOf(key);
  if (idx >= 0) return idx;
  if (isPluginAction(key)) return 100;
  return 50;
}

/**
 * 方案四（四周分布式动作底座）的跨端共享状态机与动作编排，iOS / Android 共用。
 *
 * 将扁平分组菜单重排为：
 * - 顶部轻信息栏快捷入口：pinAction / editTagsAction
 * - 底部主操作行：primaryAction（复制）+ secondaryAction（发送到，无则回退分享）+ dangerAction（原地二次确认删除）
 * - 底部次级区：按内容类型智能提权的横向芯片条（railActions）与按语义分组的双列展开网格（expandedSections）
 */
export function useCardContextDock(
  displayKind: DisplayKind,
  actionGroups: ActionMenuItem[][]
) {
  const [expanded, setExpanded] = useState(false);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const confirmTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const confirmProgress = useSharedValue(1);

  const clearConfirmTimer = useCallback(() => {
    if (confirmTimerRef.current != null) {
      clearTimeout(confirmTimerRef.current);
      confirmTimerRef.current = null;
    }
  }, []);

  useEffect(() => () => clearConfirmTimer(), [clearConfirmTimer]);

  const cancelDeleteConfirm = useCallback(() => {
    clearConfirmTimer();
    setConfirmingDelete(false);
    confirmProgress.value = 1;
  }, [clearConfirmTimer, confirmProgress]);

  const startDeleteConfirm = useCallback(() => {
    clearConfirmTimer();
    setConfirmingDelete(true);
    confirmProgress.value = 1;
    confirmProgress.value = withTiming(0, {
      duration: DELETE_CONFIRM_TIMEOUT_MS,
      easing: Easing.linear,
    });
    confirmTimerRef.current = setTimeout(() => {
      confirmTimerRef.current = null;
      setConfirmingDelete(false);
      confirmProgress.value = 1;
    }, DELETE_CONFIRM_TIMEOUT_MS);
  }, [clearConfirmTimer, confirmProgress]);

  const toggleExpanded = useCallback(() => {
    cancelDeleteConfirm();
    setExpanded((prev) => !prev);
  }, [cancelDeleteConfirm]);

  const handleBackRequest = useCallback(
    (closeOverlay: () => void) => {
      if (confirmingDelete) {
        cancelDeleteConfirm();
        return;
      }
      if (expanded) {
        setExpanded(false);
        return;
      }
      closeOverlay();
    },
    [confirmingDelete, expanded, cancelDeleteConfirm]
  );

  const partitioned = useMemo(() => {
    const flat = actionGroups.flat();
    const byKey = new Map<string, ActionMenuItem>();
    for (const action of flat) {
      if (!byKey.has(action.key)) byKey.set(action.key, action);
    }

    const dangerAction = flat.find((a) => a.destructive) ?? null;
    const pinAction = byKey.get('togglePin') ?? null;
    const editTagsAction = byKey.get('editTags') ?? null;

    const usedInPrimary = new Set<string>();
    const primaryAction =
      byKey.get('copy') ??
      byKey.get('sendTo') ??
      flat.find((a) => !a.destructive) ??
      null;
    if (primaryAction) usedInPrimary.add(primaryAction.key);

    const secondaryAction =
      (!usedInPrimary.has('sendTo') ? byKey.get('sendTo') : undefined) ??
      (!usedInPrimary.has('share') ? byKey.get('share') : undefined) ??
      null;
    if (secondaryAction) usedInPrimary.add(secondaryAction.key);

    const remaining = flat.filter((a) => !a.destructive && !usedInPrimary.has(a.key));

    const railActions = [...remaining].sort(
      (a, b) => getRailPriority(a.key, displayKind) - getRailPriority(b.key, displayKind)
    );

    const contentItems = remaining
      .filter((a) => CONTENT_KEYS.has(a.key))
      .sort((a, b) => getRailPriority(a.key, displayKind) - getRailPriority(b.key, displayKind));
    const organizeItems = remaining
      .filter((a) => ORGANIZE_KEYS.has(a.key) || (!CONTENT_KEYS.has(a.key) && !isPluginAction(a.key)))
      .sort((a, b) => getRailPriority(a.key, displayKind) - getRailPriority(b.key, displayKind));
    const pluginItems = remaining.filter((a) => isPluginAction(a.key));

    const expandedSections: DockSection[] = [];
    if (contentItems.length > 0) expandedSections.push({ id: 'content', items: contentItems });
    if (organizeItems.length > 0) expandedSections.push({ id: 'organize', items: organizeItems });
    if (pluginItems.length > 0) expandedSections.push({ id: 'plugins', items: pluginItems });

    return {
      primaryAction,
      secondaryAction,
      dangerAction,
      pinAction,
      editTagsAction,
      railActions,
      expandedSections,
    };
  }, [actionGroups, displayKind]);

  return {
    ...partitioned,
    expanded,
    confirmingDelete,
    confirmProgress,
    startDeleteConfirm,
    cancelDeleteConfirm,
    toggleExpanded,
    handleBackRequest,
    isPluginAction,
  };
}
