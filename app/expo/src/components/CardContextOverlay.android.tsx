import React, { useCallback, useEffect, useState } from 'react';
import {
  FlatList,
  Image,
  Modal,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
  type NativeScrollEvent,
  type NativeSyntheticEvent,
} from 'react-native';
import Animated, { useAnimatedStyle, type SharedValue } from 'react-native-reanimated';
import Ionicons from '@expo/vector-icons/Ionicons';
import * as Haptics from 'expo-haptics';
import Svg, { Defs, LinearGradient as SvgLinearGradient, Rect as SvgRect, Stop } from 'react-native-svg';
import { useTranslation } from 'react-i18next';
import { useTheme } from '@/hooks/useTheme';
import { useURLMetadata } from '@/hooks/useURLMetadata';
import { useHistoryImagePreview } from '@/hooks/useHistoryImagePreview';
import { useCardContextTransition } from '@/hooks/useCardContextTransition';
import {
  useCardContextDock,
  type DockSection,
  type DockSectionId,
} from '@/hooks/useCardContextDock';
import {
  formatRelativeTime,
  getDisplayKindColor,
  getHistoryPresentationKind,
  getURLDomain,
  getURLWithoutScheme,
  type DisplayKind,
} from '@/utils/displayKind';
import { getDomainGradient } from '@/utils/domainColor';
import { getExtensionColor, getFileExtension } from '@/utils/fileTypeColor';
import { formatFileSize } from '@/utils';
import type { ActionMenuItem } from '@/utils/actionMenuItems';
import type { ClipboardItem } from '@/types/clipboard';
import type { CardContextOverlayProps } from './CardContextOverlay.types';

const QUOTE_MAX_CHARS = 26;

type Theme = ReturnType<typeof useTheme>['theme'];

export function CardContextOverlay({
  item,
  displayKind,
  anchor,
  actionGroups,
  onDismiss,
  onOpenDetail,
}: CardContextOverlayProps) {
  if (!item || !displayKind) return null;
  return (
    <OverlayBody
      key={item.profileHash}
      item={item}
      displayKind={displayKind}
      anchor={anchor}
      actionGroups={actionGroups}
      onDismiss={onDismiss}
      onOpenDetail={onOpenDetail}
    />
  );
}

interface OverlayBodyProps extends Omit<CardContextOverlayProps, 'item' | 'displayKind'> {
  item: ClipboardItem;
  displayKind: DisplayKind;
}

function OverlayBody({
  item,
  displayKind,
  anchor,
  actionGroups,
  onDismiss,
  onOpenDetail,
}: OverlayBodyProps) {
  const { t: tr } = useTranslation('history');
  const { theme } = useTheme();

  const t = useCardContextTransition(anchor, onDismiss);
  const dock = useCardContextDock(displayKind, actionGroups);

  useEffect(() => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
  }, []);

  const runAction = useCallback(
    (action: ActionMenuItem) => {
      if (action.key === 'togglePin') {
        void Haptics.selectionAsync().catch(() => {});
        action.onPress();
        return;
      }
      t.close(action.onPress);
    },
    [t]
  );

  const handleConfirmDelete = useCallback(() => {
    if (!dock.dangerAction) return;
    const act = dock.dangerAction;
    dock.cancelDeleteConfirm();
    t.close(act.onPress);
  }, [dock, t]);

  const handleOpenDetail = useCallback(() => {
    if (!onOpenDetail) return;
    t.close(() => onOpenDetail(item));
  }, [item, onOpenDetail, t]);

  return (
    <Modal
      visible
      transparent
      animationType="none"
      statusBarTranslucent
      navigationBarTranslucent
      onRequestClose={() => dock.handleBackRequest(() => t.close())}
    >
      <View style={StyleSheet.absoluteFill}>
        <Animated.View
          style={[
            StyleSheet.absoluteFill,
            { backgroundColor: theme.isDark ? 'rgba(0,0,0,0.62)' : 'rgba(0,0,0,0.48)' },
            t.scrimStyle,
          ]}
          pointerEvents="none"
        />

        <Pressable
          style={StyleSheet.absoluteFill}
          onPress={() => t.close()}
          accessibilityRole="button"
          accessibilityLabel={tr('menu.closeMenu')}
        />

        <View
          pointerEvents="box-none"
          style={[
            s.spatialRoot,
            {
              paddingTop: t.paddingTop,
              paddingBottom: t.paddingBottom,
              paddingHorizontal: t.horizontalPadding,
            },
          ]}
        >
          <Animated.View
            style={[s.topRail, { maxWidth: t.maxContentWidth }, t.topRailStyle]}
            pointerEvents="box-none"
          >
            <M3TopContextRail
              item={item}
              theme={theme}
              pinAction={dock.pinAction}
              editTagsAction={dock.editTagsAction}
              onAction={runAction}
              onClose={() => t.close()}
            />
          </Animated.View>

          <View style={[s.heroStage, { maxWidth: t.maxContentWidth }]} pointerEvents="box-none">
            <Animated.View style={[s.heroCardWrap, t.heroStyle]}>
              <HeroPreviewCard
                item={item}
                displayKind={displayKind}
                theme={theme}
                maxWidth={t.maxContentWidth}
                maxImageHeight={t.maxImageHeight}
                dragPanHandlers={t.dragPanHandlers}
                onOpenDetail={onOpenDetail ? handleOpenDetail : undefined}
              />
            </Animated.View>
          </View>

          <Animated.View style={[s.dockOuter, { maxWidth: t.maxContentWidth }, t.dockStyle]}>
            <M3ActionDock
              item={item}
              theme={theme}
              dock={dock}
              expandedPanelMaxHeight={t.expandedPanelMaxHeight}
              onAction={runAction}
              onConfirmDelete={handleConfirmDelete}
            />
          </Animated.View>
        </View>
      </View>
    </Modal>
  );
}

// ─── 1. Top M3 Tonal Context Rail ─────────────────────────────────

function M3TopContextRail({
  item,
  theme,
  pinAction,
  editTagsAction,
  onAction,
  onClose,
}: {
  item: ClipboardItem;
  theme: Theme;
  pinAction: ActionMenuItem | null;
  editTagsAction: ActionMenuItem | null;
  onAction: (action: ActionMenuItem) => void;
  onClose: () => void;
}) {
  const { t: tr } = useTranslation('history');
  const { t: tHome } = useTranslation('home');
  const { colors } = theme;
  const rippleColor = colors.fillSecondary as string;
  const sourceDevice = item.deviceName || item.from || tHome('detail.unknownDevice');
  const relativeTime = formatRelativeTime(item.timestamp);
  const firstTag = item.tags?.[0];

  return (
    <>
      <View
        style={[
          s.sourcePill,
          { backgroundColor: colors.surfaceHigh, borderColor: colors.separator },
        ]}
      >
        <Ionicons name="laptop-outline" size={14} color={colors.textPrimary} />
        <Text style={[s.sourceName, { color: colors.textPrimary }]} numberOfLines={1}>
          {sourceDevice}
        </Text>
        <Text style={[s.sourceTime, { color: colors.textSecondary }]} numberOfLines={1}>
          · {relativeTime}
        </Text>
        {firstTag && editTagsAction ? (
          <Pressable
            testID="history-top-tag"
            onPress={() => onAction(editTagsAction)}
            android_ripple={{ color: rippleColor, foreground: true }}
            style={[s.topTagChip, { backgroundColor: colors.fillQuaternary }]}
          >
            <Text style={[s.topTagText, { color: colors.textPrimary }]} numberOfLines={1}>
              #{firstTag}
            </Text>
          </Pressable>
        ) : null}
      </View>

      <View style={s.topRightGroup}>
        {pinAction ? (
          <View
            style={[
              s.topCircleWrap,
              {
                backgroundColor: item.pinned ? colors.warningContainer : colors.surfaceHigh,
                borderColor: item.pinned ? 'transparent' : colors.separator,
              },
            ]}
          >
            <Pressable
              testID="history-top-pin"
              onPress={() => onAction(pinAction)}
              accessibilityRole="button"
              accessibilityLabel={pinAction.label}
              android_ripple={{ color: rippleColor, foreground: true }}
              style={s.topCircleBtn}
            >
              <Ionicons
                name={item.pinned ? 'pin' : 'pin-outline'}
                size={17}
                color={item.pinned ? colors.onWarningContainer : colors.textPrimary}
              />
            </Pressable>
          </View>
        ) : null}
        <View
          style={[
            s.topCircleWrap,
            { backgroundColor: colors.surfaceHigh, borderColor: colors.separator },
          ]}
        >
          <Pressable
            testID="history-context-close"
            onPress={onClose}
            accessibilityRole="button"
            accessibilityLabel={tr('menu.closeMenu')}
            android_ripple={{ color: rippleColor, foreground: true }}
            style={s.topCircleBtn}
          >
            <Ionicons name="close" size={19} color={colors.textPrimary} />
          </Pressable>
        </View>
      </View>
    </>
  );
}

// ─── 3. Bottom Material 3 Expressive Action Dock ──────────────────

function M3ActionDock({
  item,
  theme,
  dock,
  expandedPanelMaxHeight,
  onAction,
  onConfirmDelete,
}: {
  item: ClipboardItem;
  theme: Theme;
  dock: ReturnType<typeof useCardContextDock>;
  expandedPanelMaxHeight: number;
  onAction: (action: ActionMenuItem) => void;
  onConfirmDelete: () => void;
}) {
  const { colors } = theme;
  const dockBg = colors.surfaceHigh as string;

  return (
    <View style={[s.dockCard, { backgroundColor: colors.surfaceHigh, borderColor: colors.separator }]}>
      {dock.confirmingDelete && dock.dangerAction ? (
        <M3DeleteConfirmRow
          theme={theme}
          confirmProgress={dock.confirmProgress}
          onCancel={dock.cancelDeleteConfirm}
          onConfirm={onConfirmDelete}
        />
      ) : (
        <M3DockPrimaryRow
          theme={theme}
          primaryAction={dock.primaryAction}
          secondaryAction={dock.secondaryAction}
          dangerAction={dock.dangerAction}
          moreCount={dock.railActions.length}
          expanded={dock.expanded}
          onAction={onAction}
          onToggleExpand={dock.toggleExpanded}
          onStartDelete={dock.startDeleteConfirm}
        />
      )}

      {dock.railActions.length > 0 ? (
        dock.expanded ? (
          <M3ExpandedActionGrid
            sections={dock.expandedSections}
            pinned={item.pinned}
            isPluginAction={dock.isPluginAction}
            theme={theme}
            maxHeight={expandedPanelMaxHeight}
            onAction={onAction}
          />
        ) : (
          <M3EdgeFadedChipRail
            actions={dock.railActions}
            pinned={item.pinned}
            isPluginAction={dock.isPluginAction}
            theme={theme}
            fadeColor={dockBg}
            onPressAction={onAction}
          />
        )
      ) : null}
    </View>
  );
}

function M3DeleteConfirmRow({
  theme,
  confirmProgress,
  onCancel,
  onConfirm,
}: {
  theme: Theme;
  confirmProgress: SharedValue<number>;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const { t: tr } = useTranslation('history');
  const { t: tCommon } = useTranslation('common');
  const { colors } = theme;
  const rippleColor = colors.fillSecondary as string;
  const confirmBarStyle = useAnimatedStyle(() => ({
    width: `${Math.max(0, Math.min(1, confirmProgress.value)) * 100}%`,
  }));

  return (
    <View style={s.confirmRow}>
      <View
        style={[
          s.confirmCancelWrap,
          { backgroundColor: colors.surfaceLow, borderColor: colors.separator },
        ]}
      >
        <Pressable
          testID="history-action-delete-cancel"
          onPress={onCancel}
          accessibilityRole="button"
          android_ripple={{ color: rippleColor, foreground: true }}
          style={s.confirmCancelBtn}
        >
          <Text style={[s.confirmCancelText, { color: colors.textPrimary }]}>
            {tCommon('action.cancel')}
          </Text>
        </Pressable>
      </View>
      <View style={[s.confirmDeleteWrap, { backgroundColor: colors.error }]}>
        <Pressable
          testID="history-action-delete-confirm"
          onPress={onConfirm}
          accessibilityRole="button"
          android_ripple={{ color: colors.fillPrimary as string, foreground: true }}
          style={s.confirmDeleteBtn}
        >
          <Ionicons name="trash-outline" size={18} color={colors.onError} />
          <Text style={[s.confirmDeleteText, { color: colors.onError }]} numberOfLines={1}>
            {tr('menu.confirmDelete')}
          </Text>
          <Animated.View
            style={[s.confirmTimerBar, { backgroundColor: colors.onError }, confirmBarStyle]}
            pointerEvents="none"
          />
        </Pressable>
      </View>
    </View>
  );
}

function M3DockPrimaryRow({
  theme,
  primaryAction,
  secondaryAction,
  dangerAction,
  moreCount,
  expanded,
  onAction,
  onToggleExpand,
  onStartDelete,
}: {
  theme: Theme;
  primaryAction: ActionMenuItem | null;
  secondaryAction: ActionMenuItem | null;
  dangerAction: ActionMenuItem | null;
  moreCount: number;
  expanded: boolean;
  onAction: (action: ActionMenuItem) => void;
  onToggleExpand: () => void;
  onStartDelete: () => void;
}) {
  const { t: tr } = useTranslation('history');
  const { colors } = theme;
  const rippleColor = colors.fillSecondary as string;

  return (
    <View style={s.dockPrimaryRow}>
      {primaryAction ? (
        <View style={[s.stadiumWrap, { backgroundColor: colors.accent }]}>
          <Pressable
            testID={`history-action-${primaryAction.key}`}
            onPress={() => onAction(primaryAction)}
            accessibilityRole="button"
            android_ripple={{ color: colors.fillPrimary as string, foreground: true }}
            style={s.dockMainBtn}
          >
            <Ionicons name={primaryAction.icon as any} size={18} color={colors.onAccent} />
            <Text style={[s.dockMainBtnText, { color: colors.onAccent }]} numberOfLines={1}>
              {primaryAction.label}
            </Text>
          </Pressable>
        </View>
      ) : null}

      {secondaryAction ? (
        <View style={[s.stadiumWrap, { backgroundColor: colors.accentContainer }]}>
          <Pressable
            testID={`history-action-${secondaryAction.key}`}
            onPress={() => onAction(secondaryAction)}
            accessibilityRole="button"
            android_ripple={{ color: rippleColor, foreground: true }}
            style={s.dockMainBtn}
          >
            <Ionicons
              name={secondaryAction.icon as any}
              size={18}
              color={colors.onAccentContainer}
            />
            <Text
              style={[s.dockMainBtnText, { color: colors.onAccentContainer }]}
              numberOfLines={1}
            >
              {secondaryAction.label}
            </Text>
          </Pressable>
        </View>
      ) : null}

      {moreCount > 0 ? (
        <View
          style={[
            s.dockIconWrap,
            expanded
              ? { backgroundColor: colors.accent, borderColor: 'transparent' }
              : { backgroundColor: colors.surfaceLow, borderColor: colors.separator },
          ]}
        >
          <Pressable
            testID="history-action-more"
            onPress={onToggleExpand}
            accessibilityRole="button"
            accessibilityLabel={expanded ? tr('menu.collapseActions') : tr('menu.moreActions')}
            android_ripple={{ color: rippleColor, foreground: true }}
            style={s.dockIconBtn}
          >
            <Ionicons
              name={expanded ? 'chevron-down' : 'ellipsis-horizontal'}
              size={20}
              color={expanded ? colors.onAccent : colors.textPrimary}
            />
            {!expanded ? (
              <View style={[s.moreBadge, { backgroundColor: colors.accent }]}>
                <Text style={[s.moreBadgeText, { color: colors.onAccent }]}>{moreCount}</Text>
              </View>
            ) : null}
          </Pressable>
        </View>
      ) : null}

      {dangerAction ? (
        <View
          style={[
            s.dockIconWrap,
            { backgroundColor: colors.errorContainer, borderColor: 'transparent' },
          ]}
        >
          <Pressable
            testID={`history-action-${dangerAction.key}`}
            onPress={onStartDelete}
            accessibilityRole="button"
            accessibilityLabel={dangerAction.label}
            android_ripple={{ color: rippleColor, foreground: true }}
            style={s.dockIconBtn}
          >
            <Ionicons name="trash-outline" size={19} color={colors.onErrorContainer} />
          </Pressable>
        </View>
      ) : null}
    </View>
  );
}

const M3GridTile = React.memo(function M3GridTile({
  action,
  pinned,
  isPlugin,
  theme,
  pluginBadge,
  onAction,
}: {
  action: ActionMenuItem;
  pinned: boolean;
  isPlugin: boolean;
  theme: Theme;
  pluginBadge: string;
  onAction: (action: ActionMenuItem) => void;
}) {
  const { colors } = theme;
  const isPinnedTile = action.key === 'togglePin' && pinned;
  const handlePress = useCallback(() => onAction(action), [onAction, action]);
  const rippleColor = colors.fillSecondary as string;
  const iconColor = isPinnedTile
    ? colors.onWarningContainer
    : isPlugin
      ? colors.accent
      : colors.textPrimary;
  const labelColor = isPinnedTile ? colors.onWarningContainer : colors.textPrimary;

  return (
    <View
      style={[
        s.gridTileWrap,
        {
          backgroundColor: isPinnedTile ? colors.warningContainer : colors.surfaceLow,
          borderColor: isPinnedTile
            ? 'transparent'
            : isPlugin
              ? colors.accent
              : colors.separator,
        },
      ]}
    >
      <Pressable
        testID={`history-action-${action.key}`}
        onPress={handlePress}
        accessibilityRole="button"
        android_ripple={{ color: rippleColor, foreground: true }}
        style={s.gridTileBtn}
      >
        <Ionicons name={action.icon as any} size={18} color={iconColor} />
        <View style={s.gridTileTextWrap}>
          <Text style={[s.gridTileLabel, { color: labelColor }]} numberOfLines={1}>
            {action.label}
          </Text>
          {isPlugin ? (
            <Text style={[s.gridTileSub, { color: colors.textSecondary }]} numberOfLines={1}>
              {pluginBadge}
            </Text>
          ) : null}
        </View>
      </Pressable>
    </View>
  );
});

const M3ExpandedSectionRow = React.memo(function M3ExpandedSectionRow({
  section,
  title,
  pinned,
  isPluginAction,
  theme,
  pluginBadge,
  onAction,
}: {
  section: DockSection;
  title: string;
  pinned: boolean;
  isPluginAction: (key: string) => boolean;
  theme: Theme;
  pluginBadge: string;
  onAction: (action: ActionMenuItem) => void;
}) {
  const { colors } = theme;
  return (
    <View style={s.expandedSection}>
      <Text style={[s.sectionTitle, { color: colors.textSecondary }]}>{title}</Text>
      <View style={s.gridTwoCol}>
        {section.items.map((action) => (
          <M3GridTile
            key={action.key}
            action={action}
            pinned={pinned}
            isPlugin={isPluginAction(action.key)}
            theme={theme}
            pluginBadge={pluginBadge}
            onAction={onAction}
          />
        ))}
      </View>
    </View>
  );
});

const M3ChipItem = React.memo(function M3ChipItem({
  action,
  pinned,
  isPlugin,
  theme,
  onAction,
}: {
  action: ActionMenuItem;
  pinned: boolean;
  isPlugin: boolean;
  theme: Theme;
  onAction: (action: ActionMenuItem) => void;
}) {
  const { colors } = theme;
  const isPinnedChip = action.key === 'togglePin' && pinned;
  const handlePress = useCallback(() => onAction(action), [onAction, action]);
  const rippleColor = colors.fillSecondary as string;
  const iconColor = isPinnedChip
    ? colors.onWarningContainer
    : isPlugin
      ? colors.accent
      : colors.textPrimary;
  const labelColor = isPinnedChip ? colors.onWarningContainer : colors.textPrimary;

  return (
    <View
      style={[
        s.chipWrap,
        {
          backgroundColor: isPinnedChip ? colors.warningContainer : colors.surfaceLow,
          borderColor: isPinnedChip
            ? 'transparent'
            : isPlugin
              ? colors.accent
              : colors.separator,
        },
      ]}
    >
      <Pressable
        testID={`history-action-${action.key}`}
        onPress={handlePress}
        accessibilityRole="button"
        android_ripple={{ color: rippleColor, foreground: true }}
        style={s.chipBtn}
      >
        <Ionicons name={action.icon as any} size={16} color={iconColor} />
        <Text style={[s.chipLabel, { color: labelColor }]} numberOfLines={1}>
          {action.label}
        </Text>
      </Pressable>
    </View>
  );
});

function M3ExpandedActionGrid({
  sections,
  pinned,
  isPluginAction,
  theme,
  maxHeight,
  onAction,
}: {
  sections: DockSection[];
  pinned: boolean;
  isPluginAction: (key: string) => boolean;
  theme: Theme;
  maxHeight: number;
  onAction: (action: ActionMenuItem) => void;
}) {
  const { t: tr } = useTranslation('history');
  const pluginBadge = tr('menu.pluginBadge');
  const sectionTitle = useCallback(
    (id: DockSectionId) => {
      if (id === 'content') return tr('menu.sectionContent');
      if (id === 'organize') return tr('menu.sectionOrganize');
      return tr('menu.sectionPlugins');
    },
    [tr]
  );

  const renderSection = useCallback(
    ({ item: section }: { item: DockSection }) => (
      <M3ExpandedSectionRow
        section={section}
        title={sectionTitle(section.id)}
        pinned={pinned}
        isPluginAction={isPluginAction}
        theme={theme}
        pluginBadge={pluginBadge}
        onAction={onAction}
      />
    ),
    [sectionTitle, pinned, isPluginAction, theme, pluginBadge, onAction]
  );

  return (
    <FlatList
      data={sections}
      keyExtractor={extractSectionKey}
      style={{ maxHeight }}
      contentContainerStyle={s.expandedContent}
      showsVerticalScrollIndicator={false}
      renderItem={renderSection}
    />
  );
}

// ─── M3 Assist Chip Horizontal Rail with Edge Fades ───────────────

function M3EdgeFadedChipRail({
  actions,
  pinned,
  isPluginAction,
  theme,
  fadeColor,
  onPressAction,
}: {
  actions: ActionMenuItem[];
  pinned: boolean;
  isPluginAction: (key: string) => boolean;
  theme: Theme;
  fadeColor: string;
  onPressAction: (action: ActionMenuItem) => void;
}) {
  const [scrollState, setScrollState] = useState({ x: 0, contentW: 0, layoutW: 0 });

  const onScroll = useCallback((e: NativeSyntheticEvent<NativeScrollEvent>) => {
    const { contentOffset, contentSize, layoutMeasurement } = e.nativeEvent;
    setScrollState({
      x: contentOffset.x,
      contentW: contentSize.width,
      layoutW: layoutMeasurement.width,
    });
  }, []);

  const renderChip = useCallback(
    ({ item: action }: { item: ActionMenuItem }) => (
      <M3ChipItem
        action={action}
        pinned={pinned}
        isPlugin={isPluginAction(action.key)}
        theme={theme}
        onAction={onPressAction}
      />
    ),
    [pinned, isPluginAction, theme, onPressAction]
  );

  const showLeftFade = scrollState.x > 4;
  const showRightFade =
    scrollState.contentW > scrollState.layoutW + 6 &&
    scrollState.x + scrollState.layoutW < scrollState.contentW - 4;

  return (
    <View style={s.railWrap}>
      <FlatList
        horizontal
        data={actions}
        keyExtractor={extractActionKey}
        showsHorizontalScrollIndicator={false}
        contentContainerStyle={s.railContent}
        scrollEventThrottle={16}
        onScroll={onScroll}
        onContentSizeChange={(contentW) => setScrollState((prev) => ({ ...prev, contentW }))}
        onLayout={(e) => {
          const layoutW = e.nativeEvent.layout.width;
          setScrollState((prev) => ({ ...prev, layoutW }));
        }}
        renderItem={renderChip}
      />
      {showLeftFade ? <RailEdgeFade side="left" color={fadeColor} /> : null}
      {showRightFade ? <RailEdgeFade side="right" color={fadeColor} /> : null}
    </View>
  );
}

function extractSectionKey(section: DockSection): string {
  return section.id;
}

function extractActionKey(action: ActionMenuItem): string {
  return action.key;
}

function RailEdgeFade({ side, color }: { side: 'left' | 'right'; color: string }) {
  const id = side === 'left' ? 'm3RailFadeL' : 'm3RailFadeR';
  return (
    <View
      pointerEvents="none"
      style={[s.railFade, side === 'left' ? s.railFadeLeft : s.railFadeRight]}
    >
      <Svg style={StyleSheet.absoluteFill}>
        <Defs>
          <SvgLinearGradient id={id} x1="0" y1="0" x2="1" y2="0">
            <Stop offset="0" stopColor={color} stopOpacity={side === 'left' ? 0.96 : 0} />
            <Stop offset="1" stopColor={color} stopOpacity={side === 'left' ? 0 : 0.96} />
          </SvgLinearGradient>
        </Defs>
        <SvgRect width="100%" height="100%" fill={`url(#${id})`} />
      </Svg>
    </View>
  );
}

// ─── 2. M3 Hero Preview Card ──────────────────────────────────────

interface HeroPreviewProps {
  item: ClipboardItem;
  displayKind: DisplayKind;
  theme: Theme;
  maxWidth: number;
  maxImageHeight: number;
  dragPanHandlers: ReturnType<typeof useCardContextTransition>['dragPanHandlers'];
  onOpenDetail?: () => void;
}

function HeroPreviewCard(props: HeroPreviewProps) {
  switch (getHistoryPresentationKind(props.item)) {
    case 'image':
      return <ImageHeroPreview {...props} />;
    case 'url':
      return <URLHeroPreview {...props} />;
    case 'file':
    case 'group':
      return <FileHeroPreview {...props} />;
    default:
      return <TextHeroPreview {...props} />;
  }
}

function DragHandle({
  dragPanHandlers,
  color,
}: {
  dragPanHandlers: HeroPreviewProps['dragPanHandlers'];
  color: string;
}) {
  return (
    <View {...dragPanHandlers} style={s.dragHandleBar}>
      <View style={[s.dragHandlePill, { backgroundColor: color }]} />
    </View>
  );
}

function HeroFooter({
  leftText,
  theme,
  onOpenDetail,
}: {
  leftText: string;
  theme: Theme;
  onOpenDetail?: () => void;
}) {
  const { t: tHome } = useTranslation('home');
  const { colors } = theme;
  return (
    <View style={[s.heroFooter, { borderTopColor: colors.separator }]}>
      <Text style={[s.heroFooterMeta, { color: colors.textSecondary }]} numberOfLines={1}>
        {leftText}
      </Text>
      {onOpenDetail ? (
        <Pressable
          testID="history-action-detail"
          onPress={onOpenDetail}
          accessibilityRole="button"
          android_ripple={{ color: colors.fillSecondary as string }}
          style={s.detailBtn}
        >
          <Text style={[s.detailBtnText, { color: colors.accent }]}>{tHome('detail.view')}</Text>
          <Ionicons name="chevron-forward" size={14} color={colors.accent} />
        </Pressable>
      ) : null}
    </View>
  );
}

function TextHeroPreview({ item, theme, dragPanHandlers, onOpenDetail }: HeroPreviewProps) {
  const { t: tHome } = useTranslation('home');
  const { t: tr } = useTranslation('history');
  const { colors } = theme;
  const trimmed = item.text.trim();
  const isQuote = trimmed.length <= QUOTE_MAX_CHARS && !trimmed.includes('\n');
  const lineCount = Math.max(1, item.text.split('\n').length);
  const statsText = isQuote
    ? `${tHome('detail.stats.chars', { count: trimmed.length })} · ${tr('menu.shortText')}`
    : `${tHome('detail.stats.chars', { count: item.text.length })} · ${tHome('detail.stats.lines', { count: lineCount })}`;

  return (
    <View
      style={[
        s.heroCard,
        isQuote && s.heroCardCompact,
        { backgroundColor: colors.surfaceLow, borderColor: colors.separator },
      ]}
    >
      <DragHandle dragPanHandlers={dragPanHandlers} color={colors.textTertiary as string} />
      {isQuote ? (
        <View style={s.quoteWrap}>
          <Text testID="history-preview-text" style={[s.quoteText, { color: colors.textPrimary }]}>
            {trimmed}
          </Text>
        </View>
      ) : (
        <ScrollView
          style={s.textScroll}
          contentContainerStyle={s.textScrollContent}
          showsVerticalScrollIndicator
        >
          <Text testID="history-preview-text" style={[s.previewText, { color: colors.textPrimary }]}>
            {item.text}
          </Text>
        </ScrollView>
      )}
      <HeroFooter leftText={statsText} theme={theme} onOpenDetail={onOpenDetail} />
    </View>
  );
}

function URLHeroPreview({ item, theme, dragPanHandlers, onOpenDetail }: HeroPreviewProps) {
  const { t: tr } = useTranslation('history');
  const { colors } = theme;
  const url = item.text.trim();
  const metadata = useURLMetadata(url);
  const domain = getURLDomain(url);
  const isSecure = url.toLowerCase().startsWith('https://');
  const gradient = getDomainGradient(domain);

  return (
    <View
      style={[
        s.heroCard,
        { backgroundColor: colors.surfaceLow, borderColor: colors.separator },
      ]}
    >
      <DragHandle dragPanHandlers={dragPanHandlers} color={colors.textTertiary as string} />
      <View style={s.urlBannerWrap}>
        {metadata?.ogImageUrl ? (
          <Image source={{ uri: metadata.ogImageUrl }} style={s.ogImage} resizeMode="cover" />
        ) : (
          <View style={s.ogFallback}>
            <Svg style={StyleSheet.absoluteFill}>
              <Defs>
                <SvgLinearGradient id="m3UrlHeroGrad" x1="0" y1="0" x2="1" y2="1">
                  <Stop offset="0" stopColor={gradient.start} stopOpacity={1} />
                  <Stop offset="1" stopColor={gradient.end} stopOpacity={1} />
                </SvgLinearGradient>
              </Defs>
              <SvgRect width="100%" height="100%" fill="url(#m3UrlHeroGrad)" />
            </Svg>
            <Ionicons name="globe-outline" size={34} color="rgba(255,255,255,0.88)" />
            <Text style={s.ogFallbackDomain} numberOfLines={1}>
              {domain}
            </Text>
          </View>
        )}
      </View>
      <View style={s.urlInfo}>
        {metadata?.title ? (
          <Text style={[s.urlTitle, { color: colors.textPrimary }]} numberOfLines={2}>
            {metadata.title}
          </Text>
        ) : null}
        <View style={s.urlRow}>
          {isSecure ? <Ionicons name="lock-closed" size={12} color={colors.info} /> : null}
          <Text
            testID="history-preview-text"
            style={[s.urlText, { color: colors.info }]}
            numberOfLines={3}
          >
            {getURLWithoutScheme(url)}
          </Text>
        </View>
      </View>
      <HeroFooter
        leftText={isSecure ? `${tr('menu.secureLink')} · HTTPS` : tr('menu.webLink')}
        theme={theme}
        onOpenDetail={onOpenDetail}
      />
    </View>
  );
}

function ImageHeroPreview({
  item,
  theme,
  maxWidth,
  maxImageHeight,
  dragPanHandlers,
  onOpenDetail,
}: HeroPreviewProps) {
  const { t: tHome } = useTranslation('home');
  const { colors } = theme;
  const preview = useHistoryImagePreview(item, true);
  const uri = preview.uri ?? (item.isLocalFileReady && item.fileUri ? item.fileUri : null);
  const [ratio, setRatio] = useState<number | null>(null);

  useEffect(() => {
    if (!uri) return;
    let alive = true;
    Image.getSize(
      uri,
      (w, h) => {
        if (alive && w > 0 && h > 0) setRatio(w / h);
      },
      () => {
        if (alive) setRatio(1);
      }
    );
    return () => {
      alive = false;
    };
  }, [uri]);

  const footerText = item.size
    ? `${item.isLocalFileReady ? tHome('detail.info.localReady') : tHome('detail.info.localMissing')} · ${formatFileSize(item.size)}`
    : item.isLocalFileReady
      ? tHome('detail.info.localReady')
      : tHome('detail.info.localMissing');

  if (!uri) {
    const kindColor = getDisplayKindColor('image');
    return (
      <View
        style={[
          s.heroCard,
          {
            width: Math.min(maxWidth, 280),
            backgroundColor: colors.surfaceLow,
            borderColor: colors.separator,
          },
        ]}
      >
        <DragHandle dragPanHandlers={dragPanHandlers} color={colors.textTertiary as string} />
        <View style={[s.imagePlaceholder, { backgroundColor: kindColor + '1F' }]}>
          <Ionicons name="image" size={40} color={kindColor + '88'} />
        </View>
        <HeroFooter leftText={footerText} theme={theme} onOpenDetail={onOpenDetail} />
      </View>
    );
  }

  let width = maxWidth;
  let height = ratio ? width / ratio : Math.min(maxWidth, maxImageHeight);
  if (height > maxImageHeight) {
    height = maxImageHeight;
    width = Math.max(ratio ? height * ratio : height, 180);
  }

  return (
    <View
      style={[
        s.heroCard,
        {
          width: Math.min(maxWidth, width),
          backgroundColor: colors.surfaceLow,
          borderColor: colors.separator,
        },
      ]}
    >
      <View style={{ width: '100%', height }}>
        <Image
          key={preview.retry}
          source={{ uri }}
          style={StyleSheet.absoluteFill}
          resizeMode="cover"
          onError={preview.onError}
        />
        <View style={s.floatingHandleOverlay}>
          <DragHandle dragPanHandlers={dragPanHandlers} color="rgba(255,255,255,0.75)" />
        </View>
      </View>
      <HeroFooter leftText={footerText} theme={theme} onOpenDetail={onOpenDetail} />
    </View>
  );
}

function FileHeroPreview({
  item,
  displayKind,
  theme,
  maxWidth,
  dragPanHandlers,
  onOpenDetail,
}: HeroPreviewProps) {
  const { t: tr } = useTranslation('history');
  const { t: tHome } = useTranslation('home');
  const { colors } = theme;
  const fileName = item.dataName || item.fileName || item.text;
  const ext = getFileExtension(fileName);
  const isGroup = displayKind === 'group' || item.isFolder;
  const badgeColor = isGroup ? getDisplayKindColor('group') : getExtensionColor(ext);
  const badgeLabel = isGroup ? tr('kind.group') : ext || tr('kind.file');
  const readyText = item.isLocalFileReady
    ? tHome('detail.info.localReady')
    : tHome('detail.info.localMissing');

  return (
    <View
      style={[
        s.heroCard,
        {
          width: Math.min(maxWidth, 320),
          backgroundColor: colors.surfaceLow,
          borderColor: colors.separator,
        },
      ]}
    >
      <DragHandle dragPanHandlers={dragPanHandlers} color={colors.textTertiary as string} />
      <View style={s.fileBody}>
        <View style={[s.fileBadgeBox, { backgroundColor: badgeColor }]}>
          {isGroup ? (
            <Ionicons name="folder" size={28} color="#FFFFFF" />
          ) : ext ? (
            <Text style={s.fileBadgeExt} numberOfLines={1}>
              {badgeLabel}
            </Text>
          ) : (
            <Ionicons name="document" size={28} color="#FFFFFF" />
          )}
        </View>
        <Text
          testID="history-preview-text"
          style={[s.fileName, { color: colors.textPrimary }]}
          numberOfLines={3}
        >
          {fileName}
        </Text>
        <View
          style={[
            s.readyPill,
            {
              backgroundColor: item.isLocalFileReady
                ? colors.successContainer
                : colors.surfaceHighest,
            },
          ]}
        >
          <Text
            style={[
              s.readyPillText,
              {
                color: item.isLocalFileReady
                  ? colors.onSuccessContainer
                  : colors.textSecondary,
              },
            ]}
            numberOfLines={1}
          >
            {item.size ? `${readyText} · ${formatFileSize(item.size)}` : readyText}
          </Text>
        </View>
      </View>
      <HeroFooter leftText={badgeLabel} theme={theme} onOpenDetail={onOpenDetail} />
    </View>
  );
}

const s = StyleSheet.create({
  spatialRoot: {
    flex: 1,
    justifyContent: 'space-between',
    alignItems: 'center',
  },

  // 1. Top M3 Context Rail
  topRail: {
    width: '100%',
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 8,
  },
  sourcePill: {
    flexShrink: 1,
    height: 38,
    borderRadius: 999,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 12,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    boxShadow: '0 4px 12px rgba(0, 0, 0, 0.16)',
  },
  sourceName: {
    fontSize: 12.5,
    fontWeight: '600',
    flexShrink: 1,
  },
  sourceTime: {
    fontSize: 12,
    fontWeight: '500',
  },
  topTagChip: {
    paddingHorizontal: 7,
    paddingVertical: 2,
    borderRadius: 999,
    overflow: 'hidden',
    maxWidth: 96,
  },
  topTagText: {
    fontSize: 11,
    fontWeight: '600',
  },
  topRightGroup: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
  },
  topCircleWrap: {
    width: 38,
    height: 38,
    borderRadius: 999,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
    boxShadow: '0 4px 12px rgba(0, 0, 0, 0.16)',
  },
  topCircleBtn: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
  },

  // 2. Center Hero Stage
  heroStage: {
    flex: 1,
    minHeight: 118,
    width: '100%',
    alignItems: 'center',
    justifyContent: 'center',
    paddingVertical: 12,
  },
  heroCardWrap: {
    width: '100%',
    maxHeight: '100%',
    alignItems: 'center',
    justifyContent: 'center',
  },
  heroCard: {
    width: '100%',
    maxHeight: '100%',
    borderRadius: 20,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
    boxShadow: '0 8px 24px rgba(0, 0, 0, 0.24)',
  },
  heroCardCompact: {
    maxWidth: 320,
  },
  dragHandleBar: {
    height: 20,
    alignItems: 'center',
    justifyContent: 'center',
  },
  dragHandlePill: {
    width: 36,
    height: 4,
    borderRadius: 999,
    opacity: 0.65,
  },
  floatingHandleOverlay: {
    position: 'absolute',
    top: 2,
    left: 0,
    right: 0,
  },
  textScroll: {
    flexGrow: 0,
    flexShrink: 1,
  },
  textScrollContent: {
    paddingHorizontal: 16,
    paddingTop: 2,
    paddingBottom: 14,
  },
  previewText: {
    fontSize: 15,
    lineHeight: 22.5,
  },
  quoteWrap: {
    paddingHorizontal: 20,
    paddingTop: 14,
    paddingBottom: 22,
    alignItems: 'center',
    justifyContent: 'center',
  },
  quoteText: {
    fontSize: 20,
    lineHeight: 28,
    fontWeight: '700',
    textAlign: 'center',
  },
  heroFooter: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 14,
    paddingVertical: 9,
    borderTopWidth: StyleSheet.hairlineWidth,
    gap: 8,
  },
  heroFooterMeta: {
    fontSize: 11.5,
    flexShrink: 1,
  },
  detailBtn: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 2,
    paddingVertical: 3,
    paddingHorizontal: 6,
    borderRadius: 8,
  },
  detailBtnText: {
    fontSize: 12.5,
    fontWeight: '600',
  },
  urlBannerWrap: {
    marginHorizontal: 10,
    borderRadius: 16,
    overflow: 'hidden',
  },
  ogImage: {
    width: '100%',
    aspectRatio: 1.91,
  },
  ogFallback: {
    width: '100%',
    height: 124,
    alignItems: 'center',
    justifyContent: 'center',
    gap: 8,
    paddingHorizontal: 16,
  },
  ogFallbackDomain: {
    color: '#FFFFFF',
    fontSize: 15,
    fontWeight: '700',
  },
  urlInfo: {
    paddingHorizontal: 15,
    paddingTop: 12,
    paddingBottom: 12,
    gap: 5,
  },
  urlTitle: {
    fontSize: 15,
    fontWeight: '700',
    lineHeight: 20,
  },
  urlRow: {
    flexDirection: 'row',
    alignItems: 'flex-start',
    gap: 5,
  },
  urlText: {
    fontSize: 12.5,
    lineHeight: 17,
    flex: 1,
  },
  imagePlaceholder: {
    height: 180,
    alignItems: 'center',
    justifyContent: 'center',
  },
  fileBody: {
    paddingHorizontal: 20,
    paddingTop: 14,
    paddingBottom: 20,
    alignItems: 'center',
    gap: 10,
  },
  fileBadgeBox: {
    width: 58,
    height: 70,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
    paddingHorizontal: 6,
  },
  fileBadgeExt: {
    color: '#FFFFFF',
    fontSize: 15,
    fontWeight: '800',
    letterSpacing: 0.4,
  },
  fileName: {
    fontSize: 15.5,
    fontWeight: '700',
    textAlign: 'center',
    lineHeight: 21,
  },
  readyPill: {
    paddingHorizontal: 10,
    paddingVertical: 4,
    borderRadius: 999,
  },
  readyPillText: {
    fontSize: 11.5,
    fontWeight: '600',
  },

  // 3. Bottom Material 3 Expressive Dock
  dockOuter: {
    width: '100%',
  },
  dockCard: {
    borderRadius: 28,
    borderWidth: StyleSheet.hairlineWidth,
    padding: 11,
    gap: 10,
    boxShadow: '0 10px 28px rgba(0, 0, 0, 0.26)',
  },
  dockPrimaryRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  stadiumWrap: {
    flex: 1,
    height: 46,
    borderRadius: 999,
    overflow: 'hidden',
  },
  dockMainBtn: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 7,
    paddingHorizontal: 10,
  },
  dockMainBtnText: {
    fontSize: 14.5,
    fontWeight: '600',
    flexShrink: 1,
  },
  dockIconWrap: {
    width: 46,
    height: 46,
    borderRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  dockIconBtn: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    position: 'relative',
  },
  moreBadge: {
    position: 'absolute',
    top: 4,
    right: 4,
    minWidth: 15,
    height: 15,
    borderRadius: 999,
    paddingHorizontal: 3,
    alignItems: 'center',
    justifyContent: 'center',
  },
  moreBadgeText: {
    fontSize: 9,
    fontWeight: '800',
  },

  // Inline Delete Confirm
  confirmRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  confirmCancelWrap: {
    height: 46,
    borderRadius: 999,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  confirmCancelBtn: {
    flex: 1,
    paddingHorizontal: 16,
    alignItems: 'center',
    justifyContent: 'center',
  },
  confirmCancelText: {
    fontSize: 14,
    fontWeight: '600',
  },
  confirmDeleteWrap: {
    flex: 1,
    height: 46,
    borderRadius: 999,
    overflow: 'hidden',
  },
  confirmDeleteBtn: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 7,
    paddingHorizontal: 12,
  },
  confirmDeleteText: {
    fontSize: 14.5,
    fontWeight: '700',
    flexShrink: 1,
  },
  confirmTimerBar: {
    position: 'absolute',
    left: 0,
    bottom: 0,
    height: 3,
    opacity: 0.52,
  },

  // M3 Assist Chip Rail
  railWrap: {
    position: 'relative',
    marginHorizontal: -2,
  },
  railContent: {
    gap: 7,
    paddingHorizontal: 2,
    paddingVertical: 1,
  },
  chipWrap: {
    height: 36,
    borderRadius: 10,
    borderWidth: 1,
    overflow: 'hidden',
  },
  chipBtn: {
    flex: 1,
    paddingHorizontal: 12,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
  },
  chipLabel: {
    fontSize: 13,
    fontWeight: '600',
  },
  railFade: {
    position: 'absolute',
    top: 0,
    bottom: 0,
    width: 24,
  },
  railFadeLeft: {
    left: 0,
  },
  railFadeRight: {
    right: 0,
  },

  // Expanded 2-Column Categorized Grid
  expandedContent: {
    gap: 10,
    paddingBottom: 2,
  },
  expandedSection: {
    gap: 6,
  },
  sectionTitle: {
    fontSize: 11,
    fontWeight: '700',
    paddingLeft: 2,
  },
  gridTwoCol: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: 7,
  },
  gridTileWrap: {
    width: '48.8%',
    minHeight: 44,
    borderRadius: 14,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  gridTileBtn: {
    flex: 1,
    paddingHorizontal: 10,
    paddingVertical: 9,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  gridTileTextWrap: {
    flex: 1,
    minWidth: 0,
  },
  gridTileLabel: {
    fontSize: 13,
    fontWeight: '600',
  },
  gridTileSub: {
    fontSize: 10.5,
    marginTop: 1,
  },
});
