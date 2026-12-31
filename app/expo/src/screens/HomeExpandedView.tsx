import React, { useCallback, useMemo, useState } from 'react';
import { View, StyleSheet, StatusBar, type ColorValue } from 'react-native';
import { SelectModeBottomBar } from '@/components/HomeBottomBar';
import { AddActionsFab } from '@/components/AddActionsFab';
import { ClipboardDetailPane } from '@/components/ClipboardDetailPane';
import { ClipboardDetailModal } from '@/components/ClipboardDetailModal';
import { useHomeController } from './useHomeController';
import { HomeMasterGrid } from './HomeMasterGrid';
import { HomeTopBarArea } from './HomeChrome';
import { HomeOverlays } from './HomeOverlays';
import type { HomeSearchSlots } from './HomeSearchSlots.types';
import { computeExpandedWorkspaceLayout } from '@/utils/gridLayout';
import type { ClipboardItem } from '@/types/clipboard';

type Controller = ReturnType<typeof useHomeController>;

const GUTTER = 12;
const PANE_FAB_INSET = GUTTER + 16;

/** Android already has a navigation rail. Search owns the filter controls. */
export function HomeExpandedView({
  c,
  screenWidth,
  refreshTintColor,
  gutterColor,
  paneColor,
  search,
  topBar,
}: {
  c: Controller;
  screenWidth: number;
  refreshTintColor?: ColorValue;
  gutterColor: ColorValue;
  paneColor: ColorValue;
  /** 平台注入的搜索态内容(筛选行 / 快捷筛选 / 结果数 / 空结果操作) */
  search?: HomeSearchSlots;
  topBar?: React.ReactNode;
}) {
  const { theme } = c;
  const workspace = useMemo(() => computeExpandedWorkspaceLayout(screenWidth), [screenWidth]);
  const [detailActivated, setDetailActivated] = useState(false);

  const handleSelectItem = useCallback(
    (item: ClipboardItem) => {
      c.setShowAddMenu(false);
      c.selectDetailItem(item);
      setDetailActivated(true);
    },
    [c.selectDetailItem, c.setShowAddMenu]
  );

  const showSideDetail = workspace.detailPlacement === 'side';

  return (
    <View style={[styles.container, { backgroundColor: gutterColor }]}>
      <StatusBar
        barStyle={theme.isDark ? 'light-content' : 'dark-content'}
        backgroundColor="transparent"
        translucent
      />

      {topBar ?? <HomeTopBarArea c={c} accessory={search?.topBarAccessory} />}

      <View style={[styles.split, { padding: GUTTER, gap: GUTTER }]}>
        {/* ── 历史网格(面板)── 卡片在面板上以层级色区分,三栏统一为面板 */}
        <View
          style={[
            styles.pane,
            styles.gridWell,
            { width: workspace.gridWidth },
            { backgroundColor: paneColor },
          ]}
        >
          <HomeMasterGrid
            c={c}
            paneWidth={workspace.gridWidth}
            onSelectItem={handleSelectItem}
            showDetailSelection={detailActivated}
            refreshTintColor={refreshTintColor}
            header={search?.gridHeader}
            emptyAction={search?.emptyAction}
          />
          {search?.gridOverlay}
          {c.isSelectMode && (
            <View style={[styles.bottomBar, { paddingBottom: c.insets.bottom + 10 }]}>
              <SelectModeBottomBar
                disabled={c.selectedIds.size === 0}
                onCopy={c.handleBatchCopy}
                onShare={c.handleBatchShare}
                onDelete={c.handleBatchDelete}
                theme={theme}
              />
            </View>
          )}
        </View>

        {showSideDetail && (
          <View
            style={[
              styles.pane,
              styles.sideDetail,
              { width: workspace.detailWidth, backgroundColor: paneColor },
            ]}
          >
            <ClipboardDetailPane c={c} item={detailActivated ? c.detailItem : null} />
          </View>
        )}
      </View>

      <ClipboardDetailModal
        visible={!showSideDetail && detailActivated}
        onDismiss={() => setDetailActivated(false)}
        c={c}
        containerColor={paneColor}
      />

      {!c.isSelectMode && !c.isSearching && !(detailActivated && !showSideDetail) && (
        <AddActionsFab
          open={c.showAddMenu}
          onOpenChange={c.setShowAddMenu}
          onTakePhoto={c.handleTakePhoto}
          onPickImage={c.handleUploadImage}
          onPickFile={c.handleUploadFile}
          onUploadClipboard={c.handleUpload}
          theme={theme}
          horizontalInset={PANE_FAB_INSET + (showSideDetail ? workspace.detailWidth + GUTTER : 0)}
        />
      )}

      <HomeOverlays c={c} />
    </View>
  );
}

const styles = StyleSheet.create({
  container: {
    flex: 1,
  },
  split: {
    flex: 1,
    flexDirection: 'row',
    position: 'relative',
  },
  pane: {
    borderRadius: 22,
    overflow: 'hidden',
  },
  gridWell: {
    flexGrow: 0,
    flexShrink: 0,
    position: 'relative',
  },
  sideDetail: {
    position: 'absolute',
    top: GUTTER,
    right: GUTTER,
    bottom: GUTTER,
    zIndex: 2,
    elevation: 8,
  },
  bottomBar: {
    position: 'absolute',
    bottom: 0,
    left: 0,
    right: 0,
    paddingHorizontal: 16,
    paddingTop: 10,
  },
});
