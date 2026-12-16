import React, { useCallback, useEffect, useState } from 'react';
import {
  FlatList,
  Image,
  Modal,
  PlatformColor,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
} from 'react-native';
import Animated, { useAnimatedStyle, type SharedValue } from 'react-native-reanimated';
import { BlurView } from 'expo-blur';
import * as Haptics from 'expo-haptics';
import Svg, { Defs, LinearGradient as SvgLinearGradient, Rect as SvgRect, Stop } from 'react-native-svg';
import {
  ChevronDown,
  ChevronRight,
  CircleCheck,
  ClipboardType,
  Copy,
  Ellipsis,
  ExternalLink,
  File,
  FileDown,
  FolderOpen,
  Globe,
  Image as ImageIcon,
  ImageDown,
  Laptop,
  Lock,
  Pin,
  RotateCcw,
  Send,
  Share2,
  Sparkles,
  Tag,
  TextCursor,
  Trash2,
  X,
  type LucideIcon,
} from 'lucide-react-native';
import { useTranslation } from 'react-i18next';
import { GlassContainer } from '@/components/ui';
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
  iosColors,
  iosAccentColor,
  iosOnAccentColor,
  iosKindTints,
  hexToRgba,
} from '@/theme/iosDesignTokens';
import {
  formatRelativeTime,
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

const ACTION_ICONS: Record<string, LucideIcon> = {
  copy: Copy,
  selectText: TextCursor,
  copyPlain: ClipboardType,
  openBrowser: ExternalLink,
  saveImage: ImageDown,
  saveFile: FileDown,
  resend: RotateCcw,
  share: Share2,
  sendTo: Send,
  togglePin: Pin,
  editTags: Tag,
  select: CircleCheck,
  delete: Trash2,
};

function getActionIcon(key: string): LucideIcon {
  if (key.startsWith('engine-action:')) return Sparkles;
  return ACTION_ICONS[key] ?? Copy;
}

interface DockPalette {
  orange: string;
  orangeBg: string;
  redBg: string;
  chipBg: string;
  borderColor: string;
}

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
  const isDark = theme.isDark;

  const t = useCardContextTransition(anchor, onDismiss);
  const dock = useCardContextDock(displayKind, actionGroups);

  useEffect(() => {
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Medium).catch(() => {});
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
    void Haptics.notificationAsync(Haptics.NotificationFeedbackType.Warning).catch(() => {});
    const act = dock.dangerAction;
    dock.cancelDeleteConfirm();
    t.close(act.onPress);
  }, [dock, t]);

  const handleOpenDetail = useCallback(() => {
    if (!onOpenDetail) return;
    t.close(() => onOpenDetail(item));
  }, [item, onOpenDetail, t]);

  const palette: DockPalette = {
    orange: isDark ? '#FFB340' : '#C26700',
    orangeBg: isDark ? 'rgba(255, 159, 10, 0.24)' : '#FFF3DC',
    redBg: isDark ? 'rgba(255, 69, 58, 0.24)' : '#FFEBEA',
    chipBg: isDark ? 'rgba(52, 52, 56, 0.88)' : 'rgba(255, 255, 255, 0.90)',
    borderColor: isDark ? 'rgba(255,255,255,0.12)' : 'rgba(60,60,67,0.14)',
  };

  return (
    <Modal
      visible
      transparent
      animationType="none"
      onRequestClose={() => dock.handleBackRequest(() => t.close())}
    >
      <View style={StyleSheet.absoluteFill}>
        <Animated.View style={[StyleSheet.absoluteFill, t.scrimStyle]} pointerEvents="none">
          <BlurView intensity={48} tint="systemMaterial" style={StyleSheet.absoluteFill} />
          <View
            style={[
              StyleSheet.absoluteFill,
              { backgroundColor: isDark ? 'rgba(0,0,0,0.46)' : 'rgba(0,0,0,0.20)' },
            ]}
          />
        </Animated.View>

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
            <TopContextRail
              item={item}
              pinAction={dock.pinAction}
              editTagsAction={dock.editTagsAction}
              palette={palette}
              onAction={runAction}
              onClose={() => t.close()}
            />
          </Animated.View>

          <View style={[s.heroStage, { maxWidth: t.maxContentWidth }]} pointerEvents="box-none">
            <Animated.View style={[s.heroCardWrap, t.heroStyle]}>
              <HeroPreviewCard
                item={item}
                displayKind={displayKind}
                isDark={isDark}
                maxWidth={t.maxContentWidth}
                maxImageHeight={t.maxImageHeight}
                dragPanHandlers={t.dragPanHandlers}
                onOpenDetail={onOpenDetail ? handleOpenDetail : undefined}
              />
            </Animated.View>
          </View>

          <Animated.View style={[s.dockOuter, { maxWidth: t.maxContentWidth }, t.dockStyle]}>
            <ActionDock
              item={item}
              dock={dock}
              palette={palette}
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

// ─── 1. Top Context & Quick Meta Rail ─────────────────────────────

function TopContextRail({
  item,
  pinAction,
  editTagsAction,
  palette,
  onAction,
  onClose,
}: {
  item: ClipboardItem;
  pinAction: ActionMenuItem | null;
  editTagsAction: ActionMenuItem | null;
  palette: DockPalette;
  onAction: (action: ActionMenuItem) => void;
  onClose: () => void;
}) {
  const { t: tr } = useTranslation('history');
  const { t: tHome } = useTranslation('home');
  const sourceDevice = item.deviceName || item.from || tHome('detail.unknownDevice');
  const relativeTime = formatRelativeTime(item.timestamp);
  const firstTag = item.tags?.[0];

  return (
    <>
      <GlassContainer shape="capsule" style={s.sourcePill}>
        <View style={s.sourcePillInner}>
          <Laptop size={13} color={iosColors!.label} />
          <Text style={[s.sourceName, { color: iosColors!.label }]} numberOfLines={1}>
            {sourceDevice}
          </Text>
          <Text style={[s.sourceTime, { color: iosColors!.secondaryLabel }]} numberOfLines={1}>
            · {relativeTime}
          </Text>
          {firstTag && editTagsAction ? (
            <Pressable
              testID="history-top-tag"
              onPress={() => onAction(editTagsAction)}
              style={[s.topTagChip, { backgroundColor: iosColors!.tertiarySystemFill }]}
            >
              <Text style={[s.topTagText, { color: iosColors!.label }]} numberOfLines={1}>
                #{firstTag}
              </Text>
            </Pressable>
          ) : null}
        </View>
      </GlassContainer>

      <View style={s.topRightGroup}>
        {pinAction ? (
          <GlassContainer shape="circle" interactive style={s.topCircleGlass}>
            <Pressable
              testID="history-top-pin"
              onPress={() => onAction(pinAction)}
              accessibilityRole="button"
              accessibilityLabel={pinAction.label}
              style={({ pressed }) => [
                s.topCircleBtn,
                item.pinned && { backgroundColor: palette.orangeBg },
                pressed && s.pressedScale,
              ]}
            >
              <Pin size={16} color={item.pinned ? palette.orange : iosColors!.label} />
            </Pressable>
          </GlassContainer>
        ) : null}
        <GlassContainer shape="circle" interactive style={s.topCircleGlass}>
          <Pressable
            testID="history-context-close"
            onPress={onClose}
            accessibilityRole="button"
            accessibilityLabel={tr('menu.closeMenu')}
            style={({ pressed }) => [s.topCircleBtn, pressed && s.pressedScale]}
          >
            <X size={17} color={iosColors!.label} />
          </Pressable>
        </GlassContainer>
      </View>
    </>
  );
}

// ─── 3. Bottom Liquid Glass Action Dock ───────────────────────────

function ActionDock({
  item,
  dock,
  palette,
  expandedPanelMaxHeight,
  onAction,
  onConfirmDelete,
}: {
  item: ClipboardItem;
  dock: ReturnType<typeof useCardContextDock>;
  palette: DockPalette;
  expandedPanelMaxHeight: number;
  onAction: (action: ActionMenuItem) => void;
  onConfirmDelete: () => void;
}) {
  return (
    <GlassContainer shape="card" cornerRadius={26} style={s.dockGlass}>
      <View style={s.dockInner}>
        {dock.confirmingDelete && dock.dangerAction ? (
          <DeleteConfirmRow
            confirmProgress={dock.confirmProgress}
            palette={palette}
            onCancel={() => {
              void Haptics.selectionAsync().catch(() => {});
              dock.cancelDeleteConfirm();
            }}
            onConfirm={onConfirmDelete}
          />
        ) : (
          <DockPrimaryRow
            primaryAction={dock.primaryAction}
            secondaryAction={dock.secondaryAction}
            dangerAction={dock.dangerAction}
            moreCount={dock.railActions.length}
            expanded={dock.expanded}
            palette={palette}
            onAction={onAction}
            onToggleExpand={() => {
              void Haptics.selectionAsync().catch(() => {});
              dock.toggleExpanded();
            }}
            onStartDelete={() => {
              void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light).catch(() => {});
              dock.startDeleteConfirm();
            }}
          />
        )}

        {dock.railActions.length > 0 ? (
          dock.expanded ? (
            <ExpandedActionGrid
              sections={dock.expandedSections}
              pinned={item.pinned}
              isPluginAction={dock.isPluginAction}
              palette={palette}
              maxHeight={expandedPanelMaxHeight}
              onAction={onAction}
            />
          ) : (
            <HorizontalChipRail
              actions={dock.railActions}
              pinned={item.pinned}
              isPluginAction={dock.isPluginAction}
              palette={palette}
              onAction={onAction}
            />
          )
        ) : null}
      </View>
    </GlassContainer>
  );
}

function DeleteConfirmRow({
  confirmProgress,
  palette,
  onCancel,
  onConfirm,
}: {
  confirmProgress: SharedValue<number>;
  palette: DockPalette;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const { t: tr } = useTranslation('history');
  const { t: tCommon } = useTranslation('common');
  const confirmBarStyle = useAnimatedStyle(() => ({
    width: `${Math.max(0, Math.min(1, confirmProgress.value)) * 100}%`,
  }));

  return (
    <View style={s.confirmRow}>
      <Pressable
        testID="history-action-delete-cancel"
        onPress={onCancel}
        accessibilityRole="button"
        style={({ pressed }) => [
          s.confirmCancelBtn,
          { backgroundColor: palette.chipBg, borderColor: palette.borderColor },
          pressed && s.pressedScale,
        ]}
      >
        <Text style={[s.confirmCancelText, { color: iosColors!.label }]}>
          {tCommon('action.cancel')}
        </Text>
      </Pressable>
      <Pressable
        testID="history-action-delete-confirm"
        onPress={onConfirm}
        accessibilityRole="button"
        style={({ pressed }) => [
          s.confirmDeleteBtn,
          { backgroundColor: PlatformColor('systemRed') },
          pressed && { opacity: 0.86 },
        ]}
      >
        <Trash2 size={17} color="#FFFFFF" />
        <Text style={s.confirmDeleteText} numberOfLines={1}>
          {tr('menu.confirmDelete')}
        </Text>
        <Animated.View style={[s.confirmTimerBar, confirmBarStyle]} pointerEvents="none" />
      </Pressable>
    </View>
  );
}

function DockPrimaryRow({
  primaryAction,
  secondaryAction,
  dangerAction,
  moreCount,
  expanded,
  palette,
  onAction,
  onToggleExpand,
  onStartDelete,
}: {
  primaryAction: ActionMenuItem | null;
  secondaryAction: ActionMenuItem | null;
  dangerAction: ActionMenuItem | null;
  moreCount: number;
  expanded: boolean;
  palette: DockPalette;
  onAction: (action: ActionMenuItem) => void;
  onToggleExpand: () => void;
  onStartDelete: () => void;
}) {
  const { t: tr } = useTranslation('history');

  return (
    <View style={s.dockPrimaryRow}>
      {primaryAction ? (
        <Pressable
          testID={`history-action-${primaryAction.key}`}
          onPress={() => onAction(primaryAction)}
          accessibilityRole="button"
          style={({ pressed }) => [
            s.dockMainBtn,
            { backgroundColor: iosAccentColor },
            pressed && s.pressedScale,
          ]}
        >
          {React.createElement(getActionIcon(primaryAction.key), {
            size: 16,
            color: iosOnAccentColor,
          })}
          <Text style={[s.dockMainBtnText, { color: iosOnAccentColor }]} numberOfLines={1}>
            {primaryAction.label}
          </Text>
        </Pressable>
      ) : null}

      {secondaryAction ? (
        <Pressable
          testID={`history-action-${secondaryAction.key}`}
          onPress={() => onAction(secondaryAction)}
          accessibilityRole="button"
          style={({ pressed }) => [
            s.dockMainBtn,
            {
              backgroundColor: palette.chipBg,
              borderWidth: StyleSheet.hairlineWidth,
              borderColor: palette.borderColor,
            },
            pressed && s.pressedScale,
          ]}
        >
          {React.createElement(getActionIcon(secondaryAction.key), {
            size: 16,
            color: iosColors!.label,
          })}
          <Text style={[s.dockMainBtnText, { color: iosColors!.label }]} numberOfLines={1}>
            {secondaryAction.label}
          </Text>
        </Pressable>
      ) : null}

      {moreCount > 0 ? (
        <Pressable
          testID="history-action-more"
          onPress={onToggleExpand}
          accessibilityRole="button"
          accessibilityLabel={expanded ? tr('menu.collapseActions') : tr('menu.moreActions')}
          style={({ pressed }) => [
            s.dockSquareBtn,
            expanded
              ? { backgroundColor: iosAccentColor }
              : {
                  backgroundColor: palette.chipBg,
                  borderWidth: StyleSheet.hairlineWidth,
                  borderColor: palette.borderColor,
                },
            pressed && s.pressedScale,
          ]}
        >
          {expanded ? (
            <ChevronDown size={19} color={iosOnAccentColor} />
          ) : (
            <>
              <Ellipsis size={18} color={iosColors!.label} />
              <View style={[s.moreBadge, { backgroundColor: iosAccentColor }]}>
                <Text style={[s.moreBadgeText, { color: iosOnAccentColor }]}>{moreCount}</Text>
              </View>
            </>
          )}
        </Pressable>
      ) : null}

      {dangerAction ? (
        <Pressable
          testID={`history-action-${dangerAction.key}`}
          onPress={onStartDelete}
          accessibilityRole="button"
          accessibilityLabel={dangerAction.label}
          style={({ pressed }) => [
            s.dockSquareBtn,
            { backgroundColor: palette.redBg },
            pressed && s.pressedScale,
          ]}
        >
          <Trash2 size={17} color={PlatformColor('systemRed')} />
        </Pressable>
      ) : null}
    </View>
  );
}

const IosGridTile = React.memo(function IosGridTile({
  action,
  pinned,
  isPlugin,
  palette,
  pluginBadge,
  onAction,
}: {
  action: ActionMenuItem;
  pinned: boolean;
  isPlugin: boolean;
  palette: DockPalette;
  pluginBadge: string;
  onAction: (action: ActionMenuItem) => void;
}) {
  const Icon = getActionIcon(action.key);
  const isPinnedTile = action.key === 'togglePin' && pinned;
  const handlePress = useCallback(() => onAction(action), [onAction, action]);
  const color = isPinnedTile ? palette.orange : iosColors!.label;
  const tileSurface = {
    backgroundColor: isPinnedTile ? palette.orangeBg : palette.chipBg,
    borderColor: isPinnedTile
      ? 'transparent'
      : isPlugin
        ? hexToRgba(iosKindTints.group, 0.38)
        : palette.borderColor,
  };

  return (
    <Pressable
      testID={`history-action-${action.key}`}
      onPress={handlePress}
      accessibilityRole="button"
      style={({ pressed }) => [s.gridTile, tileSurface, pressed && s.pressedScale]}
    >
      <Icon size={16} color={color} />
      <View style={s.gridTileTextWrap}>
        <Text style={[s.gridTileLabel, { color }]} numberOfLines={1}>
          {action.label}
        </Text>
        {isPlugin ? (
          <Text style={[s.gridTileSub, { color: iosColors!.secondaryLabel }]} numberOfLines={1}>
            {pluginBadge}
          </Text>
        ) : null}
      </View>
    </Pressable>
  );
});

const IosExpandedSectionRow = React.memo(function IosExpandedSectionRow({
  section,
  title,
  pinned,
  isPluginAction,
  palette,
  pluginBadge,
  onAction,
}: {
  section: DockSection;
  title: string;
  pinned: boolean;
  isPluginAction: (key: string) => boolean;
  palette: DockPalette;
  pluginBadge: string;
  onAction: (action: ActionMenuItem) => void;
}) {
  return (
    <View style={s.expandedSection}>
      <Text style={[s.sectionTitle, { color: iosColors!.secondaryLabel }]}>{title}</Text>
      <View style={s.gridTwoCol}>
        {section.items.map((action) => (
          <IosGridTile
            key={action.key}
            action={action}
            pinned={pinned}
            isPlugin={isPluginAction(action.key)}
            palette={palette}
            pluginBadge={pluginBadge}
            onAction={onAction}
          />
        ))}
      </View>
    </View>
  );
});

const IosChipItem = React.memo(function IosChipItem({
  action,
  pinned,
  isPlugin,
  palette,
  onAction,
}: {
  action: ActionMenuItem;
  pinned: boolean;
  isPlugin: boolean;
  palette: DockPalette;
  onAction: (action: ActionMenuItem) => void;
}) {
  const Icon = getActionIcon(action.key);
  const isPinnedChip = action.key === 'togglePin' && pinned;
  const handlePress = useCallback(() => onAction(action), [onAction, action]);
  const color = isPinnedChip ? palette.orange : iosColors!.label;
  const chipSurface = {
    backgroundColor: isPinnedChip ? palette.orangeBg : palette.chipBg,
    borderColor: isPinnedChip
      ? 'transparent'
      : isPlugin
        ? hexToRgba(iosKindTints.group, 0.4)
        : palette.borderColor,
  };

  return (
    <Pressable
      testID={`history-action-${action.key}`}
      onPress={handlePress}
      accessibilityRole="button"
      style={({ pressed }) => [s.chip, chipSurface, pressed && s.pressedScale]}
    >
      <Icon size={15} color={color} />
      <Text style={[s.chipLabel, { color }]} numberOfLines={1}>
        {action.label}
      </Text>
    </Pressable>
  );
});

function ExpandedActionGrid({
  sections,
  pinned,
  isPluginAction,
  palette,
  maxHeight,
  onAction,
}: {
  sections: DockSection[];
  pinned: boolean;
  isPluginAction: (key: string) => boolean;
  palette: DockPalette;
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
      <IosExpandedSectionRow
        section={section}
        title={sectionTitle(section.id)}
        pinned={pinned}
        isPluginAction={isPluginAction}
        palette={palette}
        pluginBadge={pluginBadge}
        onAction={onAction}
      />
    ),
    [sectionTitle, pinned, isPluginAction, palette, pluginBadge, onAction]
  );

  return (
    <FlatList
      data={sections}
      keyExtractor={extractSectionKey}
      style={{ maxHeight }}
      contentContainerStyle={s.expandedContent}
      showsVerticalScrollIndicator={false}
      bounces
      renderItem={renderSection}
    />
  );
}

function HorizontalChipRail({
  actions,
  pinned,
  isPluginAction,
  palette,
  onAction,
}: {
  actions: ActionMenuItem[];
  pinned: boolean;
  isPluginAction: (key: string) => boolean;
  palette: DockPalette;
  onAction: (action: ActionMenuItem) => void;
}) {
  const renderChip = useCallback(
    ({ item: action }: { item: ActionMenuItem }) => (
      <IosChipItem
        action={action}
        pinned={pinned}
        isPlugin={isPluginAction(action.key)}
        palette={palette}
        onAction={onAction}
      />
    ),
    [pinned, isPluginAction, palette, onAction]
  );

  return (
    <View style={s.railWrap}>
      <FlatList
        horizontal
        data={actions}
        keyExtractor={extractActionKey}
        showsHorizontalScrollIndicator={false}
        contentContainerStyle={s.railContent}
        renderItem={renderChip}
      />
    </View>
  );
}

function extractSectionKey(section: DockSection): string {
  return section.id;
}

function extractActionKey(action: ActionMenuItem): string {
  return action.key;
}

// ─── 2. Hero Preview Card ─────────────────────────────────────────

interface HeroPreviewProps {
  item: ClipboardItem;
  displayKind: DisplayKind;
  isDark: boolean;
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
  light,
}: {
  dragPanHandlers: HeroPreviewProps['dragPanHandlers'];
  light?: boolean;
}) {
  return (
    <View {...dragPanHandlers} style={s.dragHandleBar}>
      <View
        style={[
          s.dragHandlePill,
          { backgroundColor: light ? 'rgba(255,255,255,0.72)' : iosColors!.tertiaryLabel },
        ]}
      />
    </View>
  );
}

function HeroFooter({
  leftText,
  onOpenDetail,
}: {
  leftText: string;
  onOpenDetail?: () => void;
}) {
  const { t: tHome } = useTranslation('home');
  return (
    <View style={[s.heroFooter, { borderTopColor: iosColors!.separator }]}>
      <Text style={[s.heroFooterMeta, { color: iosColors!.secondaryLabel }]} numberOfLines={1}>
        {leftText}
      </Text>
      {onOpenDetail ? (
        <Pressable
          testID="history-action-detail"
          onPress={onOpenDetail}
          accessibilityRole="button"
          style={({ pressed }) => [s.detailBtn, pressed && { opacity: 0.65 }]}
        >
          <Text style={[s.detailBtnText, { color: PlatformColor('systemBlue') }]}>
            {tHome('detail.view')}
          </Text>
          <ChevronRight size={14} color={PlatformColor('systemBlue')} />
        </Pressable>
      ) : null}
    </View>
  );
}

function TextHeroPreview({ item, dragPanHandlers, onOpenDetail }: HeroPreviewProps) {
  const { t: tHome } = useTranslation('home');
  const { t: tr } = useTranslation('history');
  const trimmed = item.text.trim();
  const isQuote = trimmed.length <= QUOTE_MAX_CHARS && !trimmed.includes('\n');
  const lineCount = Math.max(1, item.text.split('\n').length);
  const statsText = isQuote
    ? `${tHome('detail.stats.chars', { count: trimmed.length })} · ${tr('menu.shortText')}`
    : `${tHome('detail.stats.chars', { count: item.text.length })} · ${tHome('detail.stats.lines', { count: lineCount })}`;

  return (
    <View style={[s.heroCard, isQuote && s.heroCardCompact]}>
      <DragHandle dragPanHandlers={dragPanHandlers} />
      {isQuote ? (
        <View style={s.quoteWrap}>
          <Text testID="history-preview-text" style={[s.quoteText, { color: iosColors!.label }]}>
            {trimmed}
          </Text>
        </View>
      ) : (
        <ScrollView
          style={s.textScroll}
          contentContainerStyle={s.textScrollContent}
          showsVerticalScrollIndicator
          bounces
        >
          <Text testID="history-preview-text" style={[s.previewText, { color: iosColors!.label }]}>
            {item.text}
          </Text>
        </ScrollView>
      )}
      <HeroFooter leftText={statsText} onOpenDetail={onOpenDetail} />
    </View>
  );
}

function URLHeroPreview({ item, dragPanHandlers, onOpenDetail }: HeroPreviewProps) {
  const { t: tr } = useTranslation('history');
  const url = item.text.trim();
  const metadata = useURLMetadata(url);
  const domain = getURLDomain(url);
  const isSecure = url.toLowerCase().startsWith('https://');
  const gradient = getDomainGradient(domain);

  return (
    <View style={s.heroCard}>
      <DragHandle dragPanHandlers={dragPanHandlers} />
      <View style={s.urlBannerWrap}>
        {metadata?.ogImageUrl ? (
          <Image source={{ uri: metadata.ogImageUrl }} style={s.ogImage} resizeMode="cover" />
        ) : (
          <View style={s.ogFallback}>
            <Svg style={StyleSheet.absoluteFill}>
              <Defs>
                <SvgLinearGradient id="urlHeroGrad" x1="0" y1="0" x2="1" y2="1">
                  <Stop offset="0" stopColor={gradient.start} stopOpacity={1} />
                  <Stop offset="1" stopColor={gradient.end} stopOpacity={1} />
                </SvgLinearGradient>
              </Defs>
              <SvgRect width="100%" height="100%" fill="url(#urlHeroGrad)" />
            </Svg>
            <Globe size={34} color="rgba(255,255,255,0.88)" />
            <Text style={s.ogFallbackDomain} numberOfLines={1}>
              {domain}
            </Text>
          </View>
        )}
      </View>
      <View style={s.urlInfo}>
        {metadata?.title ? (
          <Text style={[s.urlTitle, { color: iosColors!.label }]} numberOfLines={2}>
            {metadata.title}
          </Text>
        ) : null}
        <View style={s.urlRow}>
          {isSecure ? <Lock size={12} color={iosKindTints.url} /> : null}
          <Text
            testID="history-preview-text"
            style={[s.urlText, { color: iosKindTints.url }]}
            numberOfLines={3}
          >
            {getURLWithoutScheme(url)}
          </Text>
        </View>
      </View>
      <HeroFooter
        leftText={isSecure ? `${tr('menu.secureLink')} · HTTPS` : tr('menu.webLink')}
        onOpenDetail={onOpenDetail}
      />
    </View>
  );
}

function ImageHeroPreview({
  item,
  maxWidth,
  maxImageHeight,
  dragPanHandlers,
  onOpenDetail,
}: HeroPreviewProps) {
  const { t: tHome } = useTranslation('home');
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
    return (
      <View style={[s.heroCard, { width: Math.min(maxWidth, 280) }]}>
        <DragHandle dragPanHandlers={dragPanHandlers} />
        <View style={[s.imagePlaceholder, { backgroundColor: hexToRgba(iosKindTints.image, 0.12) }]}>
          <ImageIcon size={40} color={hexToRgba(iosKindTints.image, 0.55)} />
        </View>
        <HeroFooter leftText={footerText} onOpenDetail={onOpenDetail} />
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
    <View style={[s.heroCard, { width: Math.min(maxWidth, width) }]}>
      <View style={{ width: '100%', height }}>
        <Image
          key={preview.retry}
          source={{ uri }}
          style={StyleSheet.absoluteFill}
          resizeMode="cover"
          onError={preview.onError}
        />
        <View style={s.floatingHandleOverlay}>
          <DragHandle dragPanHandlers={dragPanHandlers} light />
        </View>
      </View>
      <HeroFooter leftText={footerText} onOpenDetail={onOpenDetail} />
    </View>
  );
}

function FileHeroPreview({
  item,
  displayKind,
  isDark,
  maxWidth,
  dragPanHandlers,
  onOpenDetail,
}: HeroPreviewProps) {
  const { t: tr } = useTranslation('history');
  const { t: tHome } = useTranslation('home');
  const fileName = item.dataName || item.fileName || item.text;
  const ext = getFileExtension(fileName);
  const isGroup = displayKind === 'group' || item.isFolder;
  const badgeColor = isGroup ? iosKindTints.group : getExtensionColor(ext);
  const badgeLabel = isGroup ? tr('kind.group') : ext || tr('kind.file');
  const readyText = item.isLocalFileReady
    ? tHome('detail.info.localReady')
    : tHome('detail.info.localMissing');
  const readyColor = isDark ? '#30D158' : '#1F8A3C';
  const readyBg = isDark ? 'rgba(48, 209, 88, 0.18)' : 'rgba(52, 199, 89, 0.14)';

  return (
    <View style={[s.heroCard, { width: Math.min(maxWidth, 320) }]}>
      <DragHandle dragPanHandlers={dragPanHandlers} />
      <View style={s.fileBody}>
        <View style={[s.fileBadgeBox, { backgroundColor: badgeColor }]}>
          {isGroup ? (
            <FolderOpen size={28} color="#FFFFFF" />
          ) : ext ? (
            <Text style={s.fileBadgeExt} numberOfLines={1}>
              {badgeLabel}
            </Text>
          ) : (
            <File size={28} color="#FFFFFF" />
          )}
        </View>
        <Text
          testID="history-preview-text"
          style={[s.fileName, { color: iosColors!.label }]}
          numberOfLines={3}
        >
          {fileName}
        </Text>
        <View style={[s.readyPill, { backgroundColor: readyBg }]}>
          <Text style={[s.readyPillText, { color: readyColor }]} numberOfLines={1}>
            {item.size ? `${readyText} · ${formatFileSize(item.size)}` : readyText}
          </Text>
        </View>
      </View>
      <HeroFooter leftText={badgeLabel} onOpenDetail={onOpenDetail} />
    </View>
  );
}

const s = StyleSheet.create({
  spatialRoot: {
    flex: 1,
    justifyContent: 'space-between',
    alignItems: 'center',
  },
  pressedScale: {
    transform: [{ scale: 0.96 }],
    opacity: 0.85,
  },

  // 1. Top Context Rail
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
  },
  sourcePillInner: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    paddingHorizontal: 12,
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
  topCircleGlass: {
    width: 38,
    height: 38,
  },
  topCircleBtn: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: 999,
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
    borderRadius: 24,
    borderCurve: 'continuous' as const,
    backgroundColor: iosColors?.secondarySystemGroupedBackground,
    overflow: 'hidden',
    boxShadow: '0 14px 30px rgba(0, 0, 0, 0.24)',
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
    paddingVertical: 2,
    paddingLeft: 4,
  },
  detailBtnText: {
    fontSize: 12.5,
    fontWeight: '600',
  },
  urlBannerWrap: {
    marginHorizontal: 10,
    borderRadius: 16,
    borderCurve: 'continuous' as const,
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
    borderCurve: 'continuous' as const,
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

  // 3. Bottom Action Dock
  dockOuter: {
    width: '100%',
  },
  dockGlass: {},
  dockInner: {
    padding: 11,
    gap: 10,
  },
  dockPrimaryRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  dockMainBtn: {
    flex: 1,
    height: 46,
    borderRadius: 15,
    borderCurve: 'continuous' as const,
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
  dockSquareBtn: {
    width: 46,
    height: 46,
    borderRadius: 15,
    borderCurve: 'continuous' as const,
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
  confirmCancelBtn: {
    height: 46,
    paddingHorizontal: 16,
    borderRadius: 15,
    borderCurve: 'continuous' as const,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
  confirmCancelText: {
    fontSize: 14,
    fontWeight: '600',
  },
  confirmDeleteBtn: {
    flex: 1,
    height: 46,
    borderRadius: 15,
    borderCurve: 'continuous' as const,
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 7,
    paddingHorizontal: 12,
    overflow: 'hidden',
  },
  confirmDeleteText: {
    color: '#FFFFFF',
    fontSize: 14.5,
    fontWeight: '700',
    flexShrink: 1,
  },
  confirmTimerBar: {
    position: 'absolute',
    left: 0,
    bottom: 0,
    height: 3,
    backgroundColor: 'rgba(255,255,255,0.52)',
  },

  // Horizontal Chip Rail
  railWrap: {
    overflow: 'hidden',
    borderRadius: 18,
  },
  railContent: {
    gap: 7,
    paddingVertical: 1,
  },
  chip: {
    height: 36,
    paddingHorizontal: 12,
    borderRadius: 999,
    borderWidth: StyleSheet.hairlineWidth,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
  },
  chipLabel: {
    fontSize: 13,
    fontWeight: '600',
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
  gridTile: {
    width: '48.8%',
    minHeight: 44,
    borderRadius: 13,
    borderCurve: 'continuous' as const,
    borderWidth: StyleSheet.hairlineWidth,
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
