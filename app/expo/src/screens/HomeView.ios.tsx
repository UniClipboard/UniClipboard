import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { KeyboardAvoidingView, StyleSheet, View, useWindowDimensions } from 'react-native';
import Animated, {
  FadeIn,
  FadeOutDown,
  useAnimatedStyle,
  useReducedMotion,
  withSpring,
  withTiming,
} from 'react-native-reanimated';
import { Host } from '@expo/ui/swift-ui';
import { DefaultTopBar, SelectModeTopBar } from '@/components/HomeTopBar';
import type { AnimatedCardGridHandle } from '@/components/AnimatedCardGrid';
import { IosTabHeader } from '@/components/ui/IosTabHeader.ios';
import { useEngineStore } from '@/engine/store';
import {
  IOS_FLOATING_BAR_MINIMIZED_LIFT,
  iosFloatingBarClearance,
  iosFloatingDockBottom,
  useIosFloatingBar,
} from '@/navigation/ios/iosFloatingBarContext';
import { iosColors } from '@/theme/iosDesignTokens';
import { useHomeController, type HomeController } from './useHomeController';
import { getLayoutMode } from '@/hooks/useLayoutMode';
import { HomeCompactView } from './HomeCompactView';
import { HomeExpandedView } from './HomeExpandedView';
import { HomeOverlays } from './HomeOverlays';
import { HomeClipboardPrompt } from './ios/HomeClipboardPrompt';
import { HomeSearchDock } from './ios/HomeSearchDock';
import { HomeTransferDock } from './ios/HomeTransferDock';
import { HomeTransferFeedbackPill } from './ios/HomeTransferFeedbackPill';
import { getHomeHistoryCollection } from './ios/homeHistoryCollection';
import { dismissHomeSearch, getHomeSearchSlots } from './ios/homeSearchSlots';
import { HomeSearchFilterBar } from './ios/HomeSearchFilterBar';
import { useHomeBaseItems } from './ios/useHomeBaseItems';
import { useIosTransferSummary } from './ios/useIosTransferSummary';
import { useSearchPullToDismiss } from './ios/useSearchPullToDismiss';
import {
  extractReceivingTransferId,
  makeReceivingPlaceholderItem,
} from '@/components/ios/ReceivingPlaceholderCard';
import type { ClipboardItem } from '@/types/clipboard';
import type { HomeViewProps } from './HomeView.types';

/** 顶栏按钮行高度(玻璃胶囊 44pt) */
const TOP_BAR_ROW_HEIGHT = 44;

/** 底部统一悬浮槽（传输浮窗 / 剪贴板读取胶囊）高度(54pt) + 上方余量(12pt) */
const FLOATING_DOCK_CLEARANCE = 66;

/** 搜索层进场淡入;退场时带着最后一帧淡出下移,露出下面的首页 */
const SEARCH_LAYER_ENTERING = FadeIn.duration(160);
const SEARCH_LAYER_EXITING = FadeOutDown.duration(240);

/**
 * iOS 首页。两级布局:
 * - compact  : iPhone(含横屏)/ iPad 分屏 —— 单栏(HomeCompactView)。
 * - expanded : iPad 全屏 / 大屏 —— 方案 B 三栏工作台 · inset(HomeExpandedView)。
 *
 * 单栏:固定大标题与 Liquid Glass 按钮组同行（顶栏右上为 🔍 搜索 + ⋯ 更多）；
 * 底部悬浮导航栏由 MainScreen 统一托管（左侧纯图标胶囊 + 右侧「+」胶囊梯队），
 * 首页向下滚动时同步收起底栏，搜索 / 多选 / 详情页打开时隐藏底栏。
 * 搜索是盖在首页上的独立一层:首页在下面保持进入搜索前的样子,退出搜索时搜索层退场即露出首页,
 * 不需要等首页历史重新查询。
 *
 * iOS 的 gutter/pane 底色走系统分组背景:gutter=systemGroupedBackground、
 * 浮起面板=secondarySystemGroupedBackground(网格区同为该面板色,中间区域是一个整体白面板)。
 */
export function HomeView({ onOpenSettings, onImmersiveModeChange }: HomeViewProps) {
  const floatingBar = useIosFloatingBar();
  const reduceMotion = useReducedMotion();
  const clipboardHint = useEngineStore((state) => state.pendingClipboardHint);
  const dismissClipboardHint = useEngineStore((state) => state.dismissClipboardHint);
  const autoSendEnabled = useEngineStore(
    (state) => state.snapshot?.settings.value.sync.automatic ?? true
  );
  const [readingClipboard, setReadingClipboard] = useState(false);
  const [scrolledDown, setScrolledDown] = useState(false);
  const mountedRef = useRef(true);
  useEffect(() => () => {
    mountedRef.current = false;
  }, []);
  const { width: screenWidth } = useWindowDimensions();
  const mode = getLayoutMode(screenWidth);
  // iPhone 的筛选只在搜索视图里;iPad 的筛选在常驻侧栏,退出搜索不清空
  const c = useHomeController(onOpenSettings, { clearFiltersOnCloseSearch: mode === 'compact' });
  // 搜索、多选、详情页打开时收起悬浮导航栏
  const immersive = c.isSearching || c.isSelectMode || c.detailPageItem != null;
  const { closeSearch } = c;
  const dismissSearch = useCallback(() => dismissHomeSearch(closeSearch), [closeSearch]);
  const pullToDismiss = useSearchPullToDismiss(c.isSearching, dismissSearch);
  const baseItems = useHomeBaseItems(c);
  const transferSummary = useIosTransferSummary(c.theme.isDark, {
    scrolledDown,
    hasInlinePlaceholder: c.historyLayout === 'grid',
    onQuickSendItem: c.openSendTo,
  });
  const handleScrollOffsetChange = useCallback(
    (y: number) => {
      floatingBar?.reportScrollOffset('Clipboard', y);
      const next = y > 110;
      setScrolledDown((prev) => (prev === next ? prev : next));
    },
    [floatingBar]
  );
  const displayItems = useMemo(() => {
    // 仅网格视图使用固定高度的就地占位卡；列表视图改由底部悬浮胶囊展示，避免行高变化引发列表跳动。
    if (c.historyLayout !== 'grid' || transferSummary.receivingTransfers.length === 0) {
      return baseItems;
    }
    const placeholders = transferSummary.receivingTransfers.map(makeReceivingPlaceholderItem);
    // 置顶项始终排在最前（见 store.ts refreshHistory），占位卡插入首个非置顶位，
    // 保证传输完成后真实卡片原地落位，不与置顶卡片交换位置。
    const firstUnpinnedIndex = baseItems.findIndex((item) => !item.pinned);
    if (firstUnpinnedIndex === -1) {
      return [...baseItems, ...placeholders];
    }
    if (firstUnpinnedIndex === 0) {
      return [...placeholders, ...baseItems];
    }
    return [
      ...baseItems.slice(0, firstUnpinnedIndex),
      ...placeholders,
      ...baseItems.slice(firstUnpinnedIndex),
    ];
  }, [c.historyLayout, transferSummary.receivingTransfers, baseItems]);
  const handleHomeItemPress = useCallback(
    (item: ClipboardItem) => {
      if (extractReceivingTransferId(item.profileHash)) {
        c.setReceiveResultsOpen(true);
        return;
      }
      c.handleItemPress(item);
    },
    [c.setReceiveResultsOpen, c.handleItemPress]
  );
  // 搜索层的列表用自己的句柄;c.listRef 始终留给首页(新内容到来时滚回顶部)
  const searchListRef = useRef<AnimatedCardGridHandle>(null);
  const frozenHome = useRef<React.ReactElement | null>(null);

  useEffect(() => {
    onImmersiveModeChange?.(immersive);
  }, [immersive, onImmersiveModeChange]);
  useEffect(() => () => onImmersiveModeChange?.(false), [onImmersiveModeChange]);

  const addActionsRef = useRef({
    onTakePhoto: c.handleTakePhoto,
    onPickImage: c.handleUploadImage,
    onPickFile: c.handleUploadFile,
    onUploadClipboard: c.handleUpload,
    onSync: c.handleSyncHistory,
  });
  addActionsRef.current = {
    onTakePhoto: c.handleTakePhoto,
    onPickImage: c.handleUploadImage,
    onPickFile: c.handleUploadFile,
    onUploadClipboard: c.handleUpload,
    onSync: c.handleSyncHistory,
  };

  // iPhone 手机端由底部悬浮导航栏右侧「+」圆钮托管快速添加；iPad 三栏由 HomeExpandedView 自行渲染 AddActionsFab
  useEffect(() => {
    if (!floatingBar || mode !== 'compact') return;
    floatingBar.registerAddActions({
      onTakePhoto: () => addActionsRef.current.onTakePhoto(),
      onPickImage: () => addActionsRef.current.onPickImage(),
      onPickFile: () => addActionsRef.current.onPickFile(),
      onUploadClipboard: () => addActionsRef.current.onUploadClipboard(),
      onSync: () => addActionsRef.current.onSync(),
    });
    return () => floatingBar.registerAddActions(null);
  }, [floatingBar, mode]);

  // 底部浮窗（传输进度 / 剪贴板提示）随悬浮栏收起顺滑下移 7pt，且在「+」胶囊梯队展开时退让隐藏
  const floatingDockAnimStyle = useAnimatedStyle(() => {
    if (!floatingBar || mode !== 'compact') {
      return { opacity: 1, transform: [{ translateY: 0 }, { scale: 1 }] };
    }
    const min = floatingBar.minimized.value;
    const fab = floatingBar.fabOpen.value;
    const shiftY = min && !fab ? IOS_FLOATING_BAR_MINIMIZED_LIFT : 0;
    const targetOpacity = fab ? 0 : 1;
    const targetScale = fab ? 0.95 : 1;
    if (reduceMotion) {
      return {
        opacity: targetOpacity,
        transform: [{ translateY: shiftY }, { scale: targetScale }],
      };
    }
    return {
      opacity: withTiming(targetOpacity, { duration: 160 }),
      transform: [
        {
          translateY: withSpring(fab ? shiftY + 10 : shiftY, {
            damping: 24,
            stiffness: 280,
            mass: 0.85,
          }),
        },
        { scale: withTiming(targetScale, { duration: 160 }) },
      ],
    };
  }, [floatingBar, mode, reduceMotion]);

  const handleReadDetectedClipboard = useCallback(() => {
    if (readingClipboard || !clipboardHint) return;
    setReadingClipboard(true);
    void c
      .handleReadDetectedClipboard(clipboardHint.changeCount)
      .then(() => {
        if (!mountedRef.current) return;
        const latest = useEngineStore.getState().records[0];
        transferSummary.notifyLocalRead(autoSendEnabled, latest);
      })
      .finally(() => {
        if (mountedRef.current) setReadingClipboard(false);
      });
  }, [
    c.handleReadDetectedClipboard,
    clipboardHint,
    readingClipboard,
    autoSendEnabled,
    transferSummary.notifyLocalRead,
  ]);

  const showTransferDock = transferSummary.dock != null && !immersive;
  const showClipboardPrompt = clipboardHint != null && !immersive;
  const showFeedbackPill =
    transferSummary.feedbackPill != null && !showTransferDock && !showClipboardPrompt && !immersive;
  const clipboardPromptLabel = readingClipboard
    ? c.t('history:media.clipboardReading')
    : clipboardHint?.hasStrings && !clipboardHint?.hasImages
      ? c.t('history:media.clipboardChangedText')
      : clipboardHint?.hasImages && !clipboardHint?.hasStrings
        ? c.t('history:media.clipboardChangedImage')
        : c.t('history:media.clipboardChanged');
  const clipboardPromptSubtitle = autoSendEnabled
    ? c.t('history:transfer.clipboardReadAndSendSub')
    : c.t('history:transfer.clipboardReadLocalSub');
  const clipboardReadActionLabel = autoSendEnabled
    ? c.t('history:transfer.readAndSendAction')
    : c.t('history:transfer.readAction');

  /**
   * 统一底部悬浮槽（位于 iOS 26 标签栏正上方 12pt）：
   * 优先级：1. 活跃多任务/滚离顶部/失败传输胶囊 → 2. 剪贴板读取胶囊 → 3. 收发反馈轻胶囊（纯提示或手动复制/快捷发送）。
   */
  const renderFloatingDockStack = (bottomOffset: number) => {
    if (!showTransferDock && !showClipboardPrompt && !showFeedbackPill) return null;
    return (
      <Animated.View
        pointerEvents="box-none"
        style={[styles.floatingDockRow, { bottom: bottomOffset }, floatingDockAnimStyle]}
      >
        {showTransferDock && transferSummary.dock ? (
          <HomeTransferDock
            inline
            mode={transferSummary.dock.mode}
            progress={transferSummary.dock.progress}
            title={transferSummary.dock.title}
            subtitle={transferSummary.dock.subtitle}
            theme={c.theme}
            actionLabel={transferSummary.dock.actionLabel}
            actionBusy={transferSummary.dock.actionBusy}
            onPress={() => c.setReceiveResultsOpen(true)}
            onActionPress={
              transferSummary.dock.onActionPress ??
              (transferSummary.dock.mode === 'failed'
                ? () => c.setReceiveResultsOpen(true)
                : undefined)
            }
          />
        ) : null}
        {showClipboardPrompt ? (
          <HomeClipboardPrompt
            inline
            variant={showTransferDock ? 'circle' : 'full'}
            hint={clipboardHint}
            reading={readingClipboard}
            label={clipboardPromptLabel}
            subtitle={clipboardPromptSubtitle}
            readActionLabel={clipboardReadActionLabel}
            dismissLabel={c.t('history:receiveQueue.dismiss')}
            theme={c.theme}
            onRead={handleReadDetectedClipboard}
            onDismiss={dismissClipboardHint}
          />
        ) : null}
        {showFeedbackPill && transferSummary.feedbackPill ? (
          <HomeTransferFeedbackPill
            feedback={transferSummary.feedbackPill}
            theme={c.theme}
          />
        ) : null}
      </Animated.View>
    );
  };

  const titleBar = (
    <View style={[styles.titleBar, { paddingTop: c.insets.top }]}>
      <Host matchContents={{ vertical: true }} style={styles.heading}>
        <IosTabHeader title={c.t('nav.clipboard')} />
      </Host>
      <DefaultTopBar
        onSearch={c.openSearch}
        onSettings={c.onOpenSettings}
        onSelectMode={() => {
          c.setIsSelectMode(true);
          c.clearSelection();
        }}
        historyLayout={mode === 'compact' ? c.historyLayout : undefined}
        onHistoryLayoutChange={mode === 'compact' ? c.setHistoryLayout : undefined}
        receiveResults={
          transferSummary.hasInFlightTransfers
            ? {
                count: transferSummary.totalBadgeCount,
                onOpen: () => c.setReceiveResultsOpen(true),
                dotColor: transferSummary.dock?.dotColor ?? (c.theme.isDark ? '#30D158' : '#34C759'),
              }
            : undefined
        }
        theme={c.theme}
      />
    </View>
  );

  if (mode === 'compact') {
    const searchTopBarHeight = c.insets.top + TOP_BAR_ROW_HEIGHT;
    const selectModeTopBar = (
      <SelectModeTopBar
        count={c.selectedIds.size}
        allSelected={c.allSelected}
        onSelectAll={c.handleSelectAll}
        onDone={c.exitSelectMode}
        theme={c.theme}
      />
    );

    // 搜索结果数与主标题使用相同的屏幕左边距。
    const headerInset = c.historyLayout === 'grid' ? 20 : 4;

    const floatingClearance =
      showTransferDock || showClipboardPrompt || showFeedbackPill ? FLOATING_DOCK_CLEARANCE : 0;

    // 搜索期间首页沿用进入搜索前的那一帧,输入关键词、切换筛选都不再重渲染它
    if (!c.isSearching || !frozenHome.current) {
      const home: HomeController = {
        ...c,
        items: displayItems,
        isSearching: false,
        handleItemPress: handleHomeItemPress,
      };
      frozenHome.current = (
        <HomeCompactView
          c={home}
          screenWidth={screenWidth}
          refreshTintColor={undefined}
          overlayTopBarHeight={home.isSelectMode ? searchTopBarHeight : 0}
          gridBottomPadding={iosFloatingBarClearance(c.insets.bottom) + floatingClearance}
          showAddActionsFab={false}
          renderOverlays={false}
          onScrollOffsetChange={handleScrollOffsetChange}
          renderCollection={getHomeHistoryCollection(home)}
          topBar={home.isSelectMode ? (
            <View pointerEvents="box-none" style={[styles.topBar, { paddingTop: c.insets.top }]}>
              {selectModeTopBar}
            </View>
          ) : titleBar}
        />
      );
    }

    const searchC: HomeController = { ...c, listRef: searchListRef };
    const search = getHomeSearchSlots(searchC, headerInset, pullToDismiss.handlers);

    return (
      <View style={styles.fill}>
        {/* 被搜索层盖住时,首页不接收触摸,也不出现在读屏里 */}
        <View
          style={styles.fill}
          pointerEvents={c.isSearching ? 'none' : 'auto'}
          accessibilityElementsHidden={c.isSearching}
          importantForAccessibility={c.isSearching ? 'no-hide-descendants' : 'auto'}
        >
          {frozenHome.current}
        </View>
        {renderFloatingDockStack(iosFloatingDockBottom(c.insets.bottom))}
        {c.isSearching ? (
          <Animated.View
            style={StyleSheet.absoluteFill}
            entering={SEARCH_LAYER_ENTERING}
            exiting={SEARCH_LAYER_EXITING}
          >
            <KeyboardAvoidingView style={styles.fill} behavior="padding">
              <HomeCompactView
                c={searchC}
                screenWidth={screenWidth}
                refreshTintColor={undefined}
                overlayTopBarHeight={searchTopBarHeight}
                gridBottomPadding={iosFloatingBarClearance(c.insets.bottom)}
                showAddActionsFab={false}
                renderOverlays={false}
                search={search}
                renderCollection={getHomeHistoryCollection(searchC)}
                topBar={
                  <View
                    pointerEvents="box-none"
                    style={[
                      c.isSelectMode ? styles.topBar : styles.searchFilterTopBar,
                      { paddingTop: c.insets.top, height: searchTopBarHeight },
                    ]}
                  >
                    {c.isSelectMode ? (
                      selectModeTopBar
                    ) : // 筛选行只在结果视图里出现,空查询时是「建议」
                    search?.gridOverlay ? null : (
                      <HomeSearchFilterBar c={c} />
                    )}
                  </View>
                }
                bottomSearch={<HomeSearchDock c={c} style={pullToDismiss.dockStyle} />}
              />
            </KeyboardAvoidingView>
          </Animated.View>
        ) : null}
        <HomeOverlays c={c} />
      </View>
    );
  }

  return (
    <KeyboardAvoidingView style={styles.fill} behavior="padding">
      <HomeExpandedView
        c={c}
        screenWidth={screenWidth}
        refreshTintColor={undefined}
        gutterColor={iosColors?.systemGroupedBackground ?? (c.theme.colors.background as string)}
        paneColor={iosColors?.secondarySystemGroupedBackground ?? c.theme.colors.surfaceLow}
        topBar={c.isSearching || c.isSelectMode ? undefined : titleBar}
      />
      {renderFloatingDockStack(Math.max(16, c.insets.bottom + 12))}
    </KeyboardAvoidingView>
  );
}

const styles = StyleSheet.create({
  fill: { flex: 1 },
  titleBar: { flexDirection: 'row', alignItems: 'center', paddingEnd: 20 },
  heading: { flex: 1, minWidth: 0 },
  topBar: { paddingHorizontal: 16 },
  searchFilterTopBar: { justifyContent: 'center' },
  floatingDockRow: {
    position: 'absolute',
    left: 16,
    right: 16,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
  },
});
