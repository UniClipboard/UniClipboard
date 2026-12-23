import { useHistoryImagePreview } from '@/hooks/useHistoryImagePreview';
import React, { createContext, useCallback, useContext, useLayoutEffect, useMemo, useRef } from 'react';
import { Image, Pressable, StyleSheet, Text, View, type ViewStyle } from 'react-native';
import { Gesture, GestureDetector } from 'react-native-gesture-handler';
import Animated, {
  cancelAnimation,
  useAnimatedReaction,
  useAnimatedStyle,
  useSharedValue,
  withSpring,
  withTiming,
  type SharedValue,
} from 'react-native-reanimated';
import { scheduleOnRN } from 'react-native-worklets';
import * as Haptics from 'expo-haptics';
import {
  Check,
  Copy,
  Ellipsis,
  File,
  Image as ImageIcon,
  Layers,
  Link,
  Pin,
  Trash2,
  Type,
  type LucideIcon,
} from 'lucide-react-native';
import { useTranslation } from 'react-i18next';
import type { CardAnchorRect } from '@/components/CardContextOverlay.types';
import { useCopyFeedback } from '@/hooks/useCopyFeedback';
import { useDoubleTap } from '@/hooks/useDoubleTap';
import { useTheme } from '@/hooks/useTheme';
import { useURLMetadata } from '@/hooks/useURLMetadata';
import {
  hexToRgba,
  iosAccent,
  iosAccentColor,
  iosColors,
  iosKindTints,
  iosOnAccent,
  iosOnAccentColor,
} from '@/theme/iosDesignTokens';
import { useEngineStore } from '@/engine/store';
import type { ClipboardItem } from '@/types/clipboard';
import { formatFileSize } from '@/utils';
import {
  getHistoryPresentationKind,
  getDisplayKindLabel,
  getURLWithoutScheme,
  type DisplayKind,
} from '@/utils/displayKind';
import { getFileExtension } from '@/utils/fileTypeColor';
import { formatHistoryRowTime, type HistoryRowPosition } from '@/utils/historyDayGroups';
import {
  applySwipeResistance,
  isCopyArmed,
  isFullDeleteArmed,
  resolveRowSwipe,
  SWIPE_ACTIVATION,
  SWIPE_VERTICAL_SLOP,
  TRAILING_ACTIONS_WIDTH,
  TRAILING_BUTTON_WIDTH,
} from './historyRowSwipe';

export type HistoryListDensity = 'comfortable' | 'compact';

const KIND_ICON: Record<DisplayKind, LucideIcon> = {
  text: Type,
  url: Link,
  image: ImageIcon,
  file: File,
  group: Layers,
};

/** 分组外圆角（iOS 26 贴边圆角分组列表） */
const GROUP_RADIUS = 24;
const PREVIEW_RENDER_CHARS = 300;
/** 临界阻尼弹簧：继承松手初速度，无过冲（不会闪出对侧底槽） */
const SNAP_SPRING = {
  damping: 28,
  stiffness: 320,
  mass: 0.85,
  overshootClamping: true,
  restDisplacementThreshold: 0.5,
  restSpeedThreshold: 10,
} as const;
/** 全滑删除吞并「更多」按钮的弹性过渡 */
const TAKEOVER_SPRING = {
  damping: 22,
  stiffness: 360,
  mass: 0.72,
  overshootClamping: true,
} as const;

const MORE_FILL_LIGHT = '#8E8E93';
const MORE_FILL_DARK = '#636366';
const DELETE_FILL_LIGHT = '#FF3B30';
const DELETE_FILL_DARK = '#FF453A';

/**
 * 同一时刻只让一行保持展开：任一行开始滑动时写入自己的 key，其他已展开的行在 UI 线程上收起。
 */
const OpenRowContext = createContext<SharedValue<string> | null>(null);
export const HistoryOpenRowProvider = OpenRowContext.Provider;

export interface HistoryListRowProps {
  item: ClipboardItem;
  rowKey: string;
  density: HistoryListDensity;
  position: HistoryRowPosition;
  isSelected: boolean;
  isSelectMode: boolean;
  onPress: (item: ClipboardItem) => void;
  /** 复制到系统剪贴板（双击 / 右滑 / 读屏「复制」），返回是否成功 */
  onCopy?: (item: ClipboardItem) => Promise<boolean> | void;
  /** 长按或左滑「更多」：打开该行的上下文菜单 */
  onLongPress: (item: ClipboardItem, anchor: CardAnchorRect | null) => void;
  /** 左滑「删除」 / 全滑删除 / 读屏「删除」 */
  onDelete: (item: ClipboardItem) => void;
}

function cornerRadii(position: HistoryRowPosition): ViewStyle {
  const top = position === 'single' || position === 'first' ? GROUP_RADIUS : 0;
  const bottom = position === 'single' || position === 'last' ? GROUP_RADIUS : 0;
  return {
    borderTopLeftRadius: top,
    borderTopRightRadius: top,
    borderBottomLeftRadius: bottom,
    borderBottomRightRadius: bottom,
  };
}

/**
 * iOS 历史分组列表的一行（原生 UITableView 贴边圆角分组内嵌式）：
 * 整行可点（尾部空白同样）：单击看详情、双击复制、长按上下文菜单。
 * 右滑贴边等比拉出「复制」；左滑贴边按比例同步展开「更多 / 删除」，拖过阈值由「删除」弹簧吞并直删。
 * 多选模式下关闭滑动，前导图标换成选择圈。
 */
export const HistoryListRow = React.memo(function HistoryListRow({
  item,
  rowKey,
  density,
  position,
  isSelected,
  isSelectMode,
  onPress,
  onCopy,
  onLongPress,
  onDelete,
}: HistoryListRowProps) {
  const { theme } = useTheme();
  const { colors } = theme;
  const { t } = useTranslation('home');
  const { t: tHistory } = useTranslation('history');
  const rowRef = useRef<View>(null);
  const { justCopied, copy } = useCopyFeedback(item, onCopy, rowKey);
  const autoApplyReceived = useEngineStore((s) => s.autoApplyReceived);
  const pendingReceipt = useEngineStore((s) =>
    !s.autoApplyReceived
      ? s.received.find((r) => r.apply_state !== 'applied' && r.history_id === item.profileHash)
      : undefined
  );
  const isAutoCopiedRow = useEngineStore(
    (s) =>
      s.autoApplyReceived &&
      s.lastAutoAppliedReceipt?.receipt.history_id === item.profileHash &&
      Date.now() - s.lastAutoAppliedReceipt.appliedAtMs < 3500
  );
  const greenText = theme.isDark ? '#30D158' : '#1F8A3C';
  const greenBg = theme.isDark ? 'rgba(48, 209, 88, 0.18)' : 'rgba(52, 199, 89, 0.14)';
  const handleApplyPending = () => {
    if (!pendingReceipt) return;
    void useEngineStore.getState().applyReceivedToClipboard(pendingReceipt.receipt_id);
  };
  const displayKind = getHistoryPresentationKind(item);
  const kindLabel = getDisplayKindLabel(displayKind);
  const content = useRowContent(item, displayKind, kindLabel);
  const time = formatHistoryRowTime(item.timestamp);
  const device = item.deviceName || t('detail.unknownDevice');
  const compact = density === 'compact';
  const tint = iosKindTints[displayKind];
  const KindIcon = KIND_ICON[displayKind];

  const copyFill = theme.isDark ? iosAccent.dark : iosAccent.light;
  const copyFg = theme.isDark ? iosOnAccent.dark : iosOnAccent.light;
  const moreFill = theme.isDark ? MORE_FILL_DARK : MORE_FILL_LIGHT;
  const deleteFill = theme.isDark ? DELETE_FILL_DARK : DELETE_FILL_LIGHT;

  const openContextMenu = useCallback(() => {
    const node = rowRef.current;
    if (!node) {
      onLongPress(item, null);
      return;
    }
    node.measureInWindow((x, y, width, height) => {
      onLongPress(item, width > 0 && height > 0 ? { x, y, width, height } : null);
    });
  }, [item, onLongPress]);

  const swipe = useRowSwipe({
    rowKey,
    enabled: !isSelectMode,
    onCopy: copy,
    onDelete: () => onDelete(item),
  });
  const tap = useDoubleTap(
    () => onPress(item),
    onCopy && !isSelectMode ? copy : undefined,
    undefined,
    rowKey
  );
  const handlePress = () => {
    // 任意行处于展开态时点按只收起，不打开详情
    if (swipe.closeAnyOpen()) return;
    tap();
  };

  const leading = isSelectMode ? (
    <View style={compact ? styles.compactLeading : styles.leading} accessible={false}>
      {isSelected ? (
        <View style={[styles.checkOn, { backgroundColor: colors.accent }]}>
          <Check size={14} strokeWidth={3} color={colors.inverseAccent} />
        </View>
      ) : (
        <View style={[styles.checkOff, { borderColor: iosColors?.tertiaryLabel }]} />
      )}
    </View>
  ) : compact ? (
    <View style={styles.compactLeading}>
      <KindIcon size={20} color={tint} />
    </View>
  ) : (
    <View style={[styles.leading, styles.leadingTile, { backgroundColor: hexToRgba(tint, 0.13) }]}>
      <KindIcon size={20} color={tint} />
    </View>
  );

  const copiedLabel = (
    <View style={styles.copied} testID={`history-row-copied-${item.profileHash}`}>
      <Check size={13} strokeWidth={2.6} color={colors.textPrimary} />
      <Text style={[styles.copiedText, { color: colors.textPrimary }]}>{t('card.copied')}</Text>
    </View>
  );

  const showSeparator = position === 'middle' || position === 'last';
  const radii = cornerRadii(position);

  return (
    <View style={[styles.clip, radii]} onLayout={swipe.onLayout}>
      {/* 左侧贴边「复制」动作区（严格随右滑位移等比展开，贴合分组外圆角） */}
      <Animated.View
        pointerEvents="none"
        style={[
          styles.leadingAction,
          { backgroundColor: copyFill },
          swipe.leadingActionStyle,
        ]}
        accessible={false}
      >
        <Animated.View style={[styles.actionContent, swipe.leadingContentStyle]}>
          <Copy size={compact ? 18 : 20} color={copyFg} strokeWidth={2.1} />
          {!compact ? (
            <Text style={[styles.actionLabel, { color: copyFg }]} numberOfLines={1}>
              {t('action.copy', { ns: 'common' })}
            </Text>
          ) : null}
        </Animated.View>
      </Animated.View>

      {/* 右侧贴边「更多 / 删除」双动作区（同步 1:1 等比展开，全滑时删除弹簧吞并更多） */}
      <Animated.View style={[styles.trailingActions, swipe.trailingActionsStyle]}>
        <Animated.View
          style={[
            styles.actionSlot,
            { backgroundColor: moreFill },
            swipe.moreSlotStyle,
          ]}
        >
          <Pressable
            testID={`history-row-more-${item.profileHash}`}
            accessibilityRole="button"
            accessibilityLabel={t('a11y.more')}
            onPress={() => {
              swipe.close();
              openContextMenu();
            }}
            style={styles.actionPress}
          >
            <Animated.View style={[styles.actionContent, swipe.moreContentStyle]}>
              <Ellipsis size={compact ? 18 : 20} color="#FFFFFF" strokeWidth={2.2} />
              {!compact ? (
                <Text style={styles.actionLabel} numberOfLines={1}>
                  {t('a11y.more')}
                </Text>
              ) : null}
            </Animated.View>
          </Pressable>
        </Animated.View>

        <Animated.View
          style={[
            styles.actionSlot,
            { backgroundColor: deleteFill },
            swipe.deleteSlotStyle,
          ]}
        >
          <Pressable
            testID={`history-row-delete-${item.profileHash}`}
            accessibilityRole="button"
            accessibilityLabel={t('action.delete', { ns: 'common' })}
            onPress={swipe.deleteNow}
            style={styles.actionPress}
          >
            <Animated.View style={[styles.actionContent, swipe.deleteContentStyle]}>
              <Trash2 size={compact ? 18 : 20} color="#FFFFFF" strokeWidth={2.1} />
              {!compact ? (
                <Text style={styles.actionLabel} numberOfLines={1}>
                  {t('action.delete', { ns: 'common' })}
                </Text>
              ) : null}
            </Animated.View>
          </Pressable>
        </Animated.View>
      </Animated.View>

      {/* 静止层缩进分隔线：固定在分组容器上不随行横移，滑动时平滑淡出 */}
      {showSeparator ? (
        <Animated.View
          pointerEvents="none"
          style={[
            styles.separator,
            { left: compact ? 46 : 68, backgroundColor: iosColors?.separator },
            swipe.separatorStyle,
          ]}
        />
      ) : null}

      {/* 前景行：始终保持不透明卡底，按压态通过内部覆盖层叠加并在滑动启动瞬间清零 */}
      <GestureDetector gesture={swipe.gesture}>
        <Animated.View
          style={[
            styles.rowSurface,
            { backgroundColor: iosColors?.secondarySystemGroupedBackground },
            swipe.rowStyle,
          ]}
        >
          <Pressable
            ref={rowRef}
            testID={`history-row-${item.profileHash}`}
            onPress={handlePress}
            onLongPress={isSelectMode ? undefined : openContextMenu}
            delayLongPress={350}
            accessibilityRole={isSelectMode ? 'checkbox' : 'button'}
            accessibilityLabel={[kindLabel, content.primary, device, time].filter(Boolean).join(', ')}
            accessibilityHint={t(isSelectMode ? 'a11y.toggleSelection' : 'a11y.openItemDetail')}
            accessibilityActions={
              isSelectMode
                ? undefined
                : [
                    ...(onCopy ? [{ name: 'copy', label: t('action.copy', { ns: 'common' }) }] : []),
                    { name: 'delete', label: t('action.delete', { ns: 'common' }) },
                  ]
            }
            onAccessibilityAction={(event) => {
              if (event.nativeEvent.actionName === 'copy') void copy();
              if (event.nativeEvent.actionName === 'delete') onDelete(item);
            }}
            accessibilityState={{ checked: isSelectMode ? isSelected : undefined }}
            style={compact ? styles.compactRow : styles.row}
          >
            {({ pressed }) => (
              <>
                {pressed ? (
                  <Animated.View
                    pointerEvents="none"
                    style={[
                      StyleSheet.absoluteFill,
                      { backgroundColor: iosColors?.tertiarySystemFill },
                      swipe.pressedOverlayStyle,
                    ]}
                  />
                ) : null}
                {leading}
                {compact ? (
                  <>
                    <Text style={[styles.compactText, { color: colors.textPrimary }]} numberOfLines={1}>
                      {/* 单行呈现时把换行折叠成空格，多行文本不会只剩第一行 */}
                      {content.primary.replace(/\s+/g, ' ')}
                    </Text>
                    {justCopied ? (
                      copiedLabel
                    ) : (
                      <View style={styles.metaRow}>
                        {item.pinned ? <Pin size={12} strokeWidth={2.3} color="#FF9500" /> : null}
                        <Text style={[styles.compactTime, { color: colors.textSecondary }]}>{time}</Text>
                      </View>
                    )}
                  </>
                ) : (
                  <>
                    <View style={styles.body}>
                      <Text
                        style={[
                          styles.preview,
                          displayKind === 'text' && content.monospace && styles.mono,
                          { color: colors.textPrimary },
                        ]}
                        numberOfLines={content.secondary ? 1 : 2}
                      >
                        {content.primary}
                      </Text>
                      {content.secondary ? (
                        <Text style={[styles.secondary, { color: colors.textSecondary }]} numberOfLines={1}>
                          {content.secondary}
                        </Text>
                      ) : null}
                      {justCopied ? (
                        copiedLabel
                      ) : (
                        <View style={styles.metaRow}>
                          {item.pinned ? <Pin size={12} strokeWidth={2.3} color="#FF9500" /> : null}
                          <Text style={[styles.meta, { color: colors.textSecondary }]} numberOfLines={1}>
                            {`${device} · ${time}`}
                          </Text>
                        </View>
                      )}
                    </View>
                    {!isSelectMode && !autoApplyReceived && pendingReceipt ? (
                      <Pressable
                        testID="history-card-copy-cta"
                        accessibilityRole="button"
                        accessibilityLabel={tHistory('transfer.copyAction')}
                        onPress={handleApplyPending}
                        style={[styles.inlineCopyBtn, { backgroundColor: iosAccentColor }]}
                      >
                        <Text style={[styles.inlineCopyText, { color: iosOnAccentColor }]}>
                          {tHistory('transfer.copyAction')}
                        </Text>
                      </Pressable>
                    ) : !isSelectMode && isAutoCopiedRow ? (
                      <View
                        testID="history-card-auto-copied"
                        style={[styles.statusPill, { backgroundColor: greenBg }]}
                      >
                        <Text style={[styles.statusPillText, { color: greenText }]}>
                          ✓ {tHistory('transfer.autoCopiedBadge')}
                        </Text>
                      </View>
                    ) : displayKind === 'image' ? (
                      <RowThumbnail item={item} />
                    ) : null}
                  </>
                )}
              </>
            )}
          </Pressable>
        </Animated.View>
      </GestureDetector>
    </View>
  );
});

/**
 * 原生 UITableView 贴边圆角分组内嵌式横滑动效：
 * - 起手扣除激活死区位移，零跳变跟手；
 * - 前景行始终不透明并在滑动激活瞬间清零按压覆盖层，零透视穿帮；
 * - 两侧贴边动作区严格随露出宽度同步等比展开，左滑越过全滑阈值后「删除」弹簧吞并「更多」；
 * - 松手使用继承速度的临界阻尼弹簧，右滑复制在回弹完成后执行以避免主线程冻结瞬移。
 */
function useRowSwipe({
  rowKey,
  enabled,
  onCopy,
  onDelete,
}: {
  rowKey: string;
  enabled: boolean;
  onCopy: () => void;
  onDelete: () => void;
}) {
  const openRow = useContext(OpenRowContext);
  const offset = useSharedValue(0);
  const start = useSharedValue(0);
  const dragOriginX = useSharedValue(0);
  const startedOpenTrailing = useSharedValue(false);
  const isSwiping = useSharedValue(0);
  const width = useSharedValue(0);
  const fullSwipe = useSharedValue(0);
  const copyArmedSV = useSharedValue(0);
  const copyPop = useSharedValue(0);

  // FlashList 复用单元格切换到新条目时，在绘制前立刻复位滑动位移与触发态
  useLayoutEffect(() => {
    cancelAnimation(offset);
    cancelAnimation(fullSwipe);
    cancelAnimation(copyPop);
    offset.value = 0;
    start.value = 0;
    dragOriginX.value = 0;
    startedOpenTrailing.value = false;
    isSwiping.value = 0;
    fullSwipe.value = 0;
    copyArmedSV.value = 0;
    copyPop.value = 0;
  }, [rowKey, offset, start, dragOriginX, startedOpenTrailing, isSwiping, fullSwipe, copyArmedSV, copyPop]);

  const haptic = useCallback(() => {
    Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium).catch(() => {});
  }, []);

  // 其他行开始滑动或外部清空 openRow 时，本行弹簧收起
  useAnimatedReaction(
    () => openRow?.value ?? '',
    (current) => {
      if (current !== rowKey && offset.value !== 0) {
        fullSwipe.value = withSpring(0, TAKEOVER_SPRING);
        offset.value = withSpring(0, SNAP_SPRING);
      }
    },
    [rowKey]
  );

  const deleteNow = useCallback(() => {
    fullSwipe.value = withSpring(1, TAKEOVER_SPRING);
    offset.value = withTiming(-Math.max(width.value, 420), { duration: 200 }, () => {
      scheduleOnRN(onDelete);
    });
  }, [offset, fullSwipe, width, onDelete]);

  const gesture = useMemo(
    () =>
      Gesture.Pan()
        .enabled(enabled)
        .activeOffsetX([-SWIPE_ACTIVATION, SWIPE_ACTIVATION])
        .failOffsetY([-SWIPE_VERTICAL_SLOP, SWIPE_VERTICAL_SLOP])
        .onStart((event) => {
          cancelAnimation(offset);
          isSwiping.value = 1;
          start.value = offset.value;
          dragOriginX.value = event.translationX;
          startedOpenTrailing.value = offset.value < -1;
          if (openRow) openRow.value = rowKey;
        })
        .onUpdate((event) => {
          let raw = start.value + (event.translationX - dragOriginX.value);
          // 已展开右侧按钮时向右拉回关闭：在 0 处锁停，避免滑过头误触发左侧复制
          if (startedOpenTrailing.value && raw > 0) {
            raw = 0;
          }
          const next = applySwipeResistance(raw, width.value);
          offset.value = next;

          const nowCopy = isCopyArmed(next);
          if (nowCopy && copyArmedSV.value === 0) {
            copyArmedSV.value = 1;
            copyPop.value = withSpring(1, { damping: 14, stiffness: 380, mass: 0.6 }, () => {
              copyPop.value = withSpring(0, { damping: 18, stiffness: 320, mass: 0.7 });
            });
            scheduleOnRN(haptic);
          } else if (!nowCopy && copyArmedSV.value === 1) {
            copyArmedSV.value = 0;
          }

          const nowFullDelete = isFullDeleteArmed(next, width.value);
          if (nowFullDelete && fullSwipe.value < 0.5) {
            fullSwipe.value = withSpring(1, TAKEOVER_SPRING);
            scheduleOnRN(haptic);
          } else if (!nowFullDelete && fullSwipe.value >= 0.5) {
            fullSwipe.value = withSpring(0, TAKEOVER_SPRING);
          }
        })
        .onEnd((event, success) => {
          isSwiping.value = 0;
          copyArmedSV.value = 0;
          if (!success) {
            fullSwipe.value = withSpring(0, TAKEOVER_SPRING);
            const fallback = startedOpenTrailing.value ? -TRAILING_ACTIONS_WIDTH : 0;
            offset.value = withSpring(fallback, { ...SNAP_SPRING, velocity: event.velocityX });
            return;
          }
          const outcome = resolveRowSwipe(offset.value, event.velocityX, width.value);
          if (outcome.kind === 'delete') {
            fullSwipe.value = withSpring(1, TAKEOVER_SPRING);
            offset.value = withTiming(-Math.max(width.value, 420), { duration: 200 }, () => {
              scheduleOnRN(onDelete);
            });
            return;
          }
          fullSwipe.value = withSpring(0, TAKEOVER_SPRING);
          if (outcome.kind === 'copy') {
            if (openRow && openRow.value === rowKey) openRow.value = '';
            // 等弹性回弹落位再写入剪贴板，避免主线程 Pasteboard IPC 冻结中段帧导致瞬移
            offset.value = withSpring(
              0,
              { ...SNAP_SPRING, velocity: event.velocityX },
              () => {
                scheduleOnRN(onCopy);
              }
            );
            return;
          }
          const target = outcome.kind === 'openTrailing' ? -TRAILING_ACTIONS_WIDTH : 0;
          if (target === 0 && openRow && openRow.value === rowKey) openRow.value = '';
          offset.value = withSpring(target, { ...SNAP_SPRING, velocity: event.velocityX });
        })
        .onFinalize(() => {
          isSwiping.value = 0;
          copyArmedSV.value = 0;
        }),
    [
      enabled,
      offset,
      start,
      dragOriginX,
      startedOpenTrailing,
      isSwiping,
      width,
      fullSwipe,
      copyArmedSV,
      copyPop,
      openRow,
      rowKey,
      haptic,
      onCopy,
      onDelete,
    ]
  );

  const close = useCallback(() => {
    fullSwipe.value = withSpring(0, TAKEOVER_SPRING);
    offset.value = withSpring(0, SNAP_SPRING);
    if (openRow && openRow.value === rowKey) openRow.value = '';
  }, [offset, fullSwipe, openRow, rowKey]);

  const closeAnyOpen = useCallback(() => {
    const hasGlobalOpen = openRow ? openRow.value !== '' : false;
    const isSelfOpen = Math.abs(offset.value) > 0.5;
    if (!hasGlobalOpen && !isSelfOpen) return false;
    if (openRow) openRow.value = '';
    if (isSelfOpen) {
      fullSwipe.value = withSpring(0, TAKEOVER_SPRING);
      offset.value = withSpring(0, SNAP_SPRING);
    }
    return true;
  }, [offset, fullSwipe, openRow]);

  const onLayout = useCallback(
    (event: { nativeEvent: { layout: { width: number } } }) => {
      width.value = event.nativeEvent.layout.width;
    },
    [width]
  );

  // 前景行：纯平移，外圆角由静止分组容器 clip 裁切
  const rowStyle = useAnimatedStyle(() => ({
    transform: [{ translateX: offset.value }],
  }));

  // UI 线程门控按压态：横滑一旦激活或行有位移，按压灰层在首帧立即清零
  const pressedOverlayStyle = useAnimatedStyle(() => ({
    opacity: isSwiping.value === 0 && Math.abs(offset.value) < 0.5 ? 1 : 0,
  }));

  // 静止缩进分隔线：横滑时平滑淡出，不随前景漂移
  const separatorStyle = useAnimatedStyle(() => ({
    opacity: Math.max(0, 1 - Math.abs(offset.value) / 14),
  }));

  // ---- 左侧贴边「复制」动作区（严格随 offset 从 0 展开） ----
  const leadingActionStyle = useAnimatedStyle(() => {
    const revealed = Math.max(0, offset.value);
    return {
      opacity: revealed > 0.5 ? 1 : 0,
      width: revealed,
    };
  });

  const leadingContentStyle = useAnimatedStyle(() => {
    const revealed = Math.max(0, offset.value);
    const progress = Math.max(0, Math.min(1, (revealed - 28) / 36));
    const scale = 0.8 + 0.2 * progress + copyPop.value * 0.1;
    return {
      opacity: progress,
      transform: [{ scale }],
    };
  });

  // ---- 右侧贴边「更多 / 删除」双动作区（同步等比展开 + 全滑吞并） ----
  const trailingActionsStyle = useAnimatedStyle(() => {
    const revealed = Math.max(0, -offset.value);
    return {
      opacity: revealed > 0.5 ? 1 : 0,
      width: revealed,
    };
  });

  const moreSlotStyle = useAnimatedStyle(() => {
    const revealed = Math.max(0, -offset.value);
    const takeover = fullSwipe.value;
    const baseMore =
      revealed <= TRAILING_ACTIONS_WIDTH
        ? revealed * 0.5
        : Math.min(TRAILING_BUTTON_WIDTH, revealed * 0.5);
    return {
      width: Math.max(0, baseMore * (1 - takeover)),
      opacity: 1 - takeover,
    };
  });

  const moreContentStyle = useAnimatedStyle(() => {
    const revealed = Math.max(0, -offset.value);
    const takeover = fullSwipe.value;
    const progress = Math.max(0, Math.min(1, (revealed - 52) / 48)) * (1 - takeover);
    return {
      opacity: progress,
      transform: [{ scale: 0.8 + 0.2 * progress }],
    };
  });

  const deleteSlotStyle = useAnimatedStyle(() => {
    const revealed = Math.max(0, -offset.value);
    const takeover = fullSwipe.value;
    const baseMore =
      revealed <= TRAILING_ACTIONS_WIDTH
        ? revealed * 0.5
        : Math.min(TRAILING_BUTTON_WIDTH, revealed * 0.5);
    const baseDelete = Math.max(0, revealed - baseMore);
    return {
      width: Math.max(0, baseDelete + baseMore * takeover),
    };
  });

  const deleteContentStyle = useAnimatedStyle(() => {
    const revealed = Math.max(0, -offset.value);
    const progress = Math.max(0, Math.min(1, (revealed - 52) / 48));
    const scale = 0.8 + 0.2 * progress + fullSwipe.value * 0.06;
    return {
      opacity: progress,
      transform: [{ scale }],
    };
  });

  return {
    gesture,
    rowStyle,
    pressedOverlayStyle,
    separatorStyle,
    leadingActionStyle,
    leadingContentStyle,
    trailingActionsStyle,
    moreSlotStyle,
    moreContentStyle,
    deleteSlotStyle,
    deleteContentStyle,
    close,
    closeAnyOpen,
    deleteNow,
    onLayout,
  };
}

/** 行的主文本与可选第二行：有第二行（链接地址、文件大小、组信息）时主文本收为一行 */
function useRowContent(
  item: ClipboardItem,
  kind: DisplayKind,
  kindLabel: string
): { primary: string; secondary?: string; monospace?: boolean } {
  const metadata = useURLMetadata(kind === 'url' ? item.text.trim() : null);
  const size = item.size ? formatFileSize(item.size) : undefined;
  switch (kind) {
    case 'url': {
      const url = getURLWithoutScheme(item.text);
      return metadata?.title ? { primary: metadata.title, secondary: url } : { primary: url };
    }
    case 'image':
      return { primary: item.dataName || kindLabel, secondary: size };
    case 'file': {
      const name = item.dataName || item.text;
      const ext = getFileExtension(name).toUpperCase();
      return { primary: name, secondary: [size, ext].filter(Boolean).join(' · ') || undefined };
    }
    case 'group':
      return {
        primary: item.dataName || item.text || kindLabel,
        secondary: [kindLabel, size].filter(Boolean).join(' · '),
      };
    case 'text':
    default: {
      // 超出两行的文本对排版无贡献，截断以免超长剪贴内容拖慢布局
      const text = item.text.trim().slice(0, PREVIEW_RENDER_CHARS);
      return { primary: text, monospace: looksLikeCode(text) };
    }
  }
}

/** 命令行 / 代码片段用等宽字体预览 */
function looksLikeCode(text: string): boolean {
  return /^(\$ |export |npm |pnpm |yarn |git |cd |curl |const |let |import )/.test(text);
}

function RowThumbnail({ item }: { item: ClipboardItem }) {
  const { theme } = useTheme();
  const preview = useHistoryImagePreview(item);
  return (
    <View style={[styles.thumbnail, { backgroundColor: iosColors?.tertiarySystemFill }]}>
      {preview.uri ? (
        <Image
          key={preview.retry}
          source={{ uri: preview.uri }}
          style={StyleSheet.absoluteFill}
          resizeMode="cover"
          onError={preview.onError}
        />
      ) : (
        <ImageIcon size={20} color={theme.colors.textSecondary} />
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  clip: {
    overflow: 'hidden',
    borderCurve: 'continuous',
  },
  rowSurface: {
    overflow: 'hidden',
  },
  row: {
    minHeight: 74,
    paddingHorizontal: 16,
    paddingVertical: 11,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 14,
  },
  compactRow: {
    minHeight: 46,
    paddingHorizontal: 16,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 14,
  },
  separator: {
    position: 'absolute',
    right: 0,
    top: 0,
    height: StyleSheet.hairlineWidth,
    zIndex: 2,
  },
  leading: { width: 36, height: 36, alignItems: 'center', justifyContent: 'center' },
  leadingTile: { borderRadius: 9, borderCurve: 'continuous' },
  compactLeading: { alignItems: 'center', justifyContent: 'center' },
  checkOn: { width: 22, height: 22, borderRadius: 11, alignItems: 'center', justifyContent: 'center' },
  checkOff: { width: 22, height: 22, borderRadius: 11, borderWidth: 1.5 },
  body: { flex: 1, minWidth: 0, gap: 2 },
  preview: { fontSize: 16, lineHeight: 21 },
  mono: { fontFamily: 'Menlo', fontSize: 14 },
  secondary: { fontSize: 13, lineHeight: 18 },
  meta: { fontSize: 12, lineHeight: 16 },
  compactText: { flex: 1, minWidth: 0, fontSize: 16 },
  compactTime: { fontSize: 13 },
  thumbnail: {
    width: 48,
    height: 48,
    borderRadius: 9,
    overflow: 'hidden',
    alignItems: 'center',
    justifyContent: 'center',
  },
  copied: { flexDirection: 'row', alignItems: 'center', gap: 4 },
  copiedText: { fontSize: 12, fontWeight: '600' },
  leadingAction: {
    position: 'absolute',
    top: 0,
    bottom: 0,
    left: 0,
    overflow: 'hidden',
    alignItems: 'center',
    justifyContent: 'center',
  },
  trailingActions: {
    position: 'absolute',
    top: 0,
    bottom: 0,
    right: 0,
    flexDirection: 'row',
    overflow: 'hidden',
  },
  actionSlot: {
    overflow: 'hidden',
    alignItems: 'center',
    justifyContent: 'center',
  },
  actionPress: {
    flex: 1,
    width: '100%',
    alignItems: 'center',
    justifyContent: 'center',
  },
  actionContent: {
    minWidth: TRAILING_BUTTON_WIDTH - 4,
    alignItems: 'center',
    justifyContent: 'center',
    gap: 3,
    paddingHorizontal: 4,
  },
  metaRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
  },
  actionLabel: { fontSize: 13, fontWeight: '600', color: '#FFFFFF' },
  statusPill: {
    paddingHorizontal: 8,
    paddingVertical: 3,
    borderRadius: 99,
    flexShrink: 0,
  },
  statusPillText: {
    fontSize: 12,
    fontWeight: '600',
    fontVariant: ['tabular-nums'],
  },
  inlineCopyBtn: {
    paddingHorizontal: 11,
    paddingVertical: 4,
    borderRadius: 99,
    alignItems: 'center',
    justifyContent: 'center',
    flexShrink: 0,
  },
  inlineCopyText: {
    fontSize: 12,
    fontWeight: '600',
  },
});
