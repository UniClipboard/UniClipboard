import React, { useCallback, useEffect, useState } from 'react';
import {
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
import Animated, { useAnimatedStyle } from 'react-native-reanimated';
import Ionicons from '@expo/vector-icons/Ionicons';
import * as Haptics from 'expo-haptics';
import Svg, { Defs, LinearGradient as SvgLinearGradient, Rect as SvgRect, Stop } from 'react-native-svg';
import { useTranslation } from 'react-i18next';
import { useTheme } from '@/hooks/useTheme';
import { useURLMetadata } from '@/hooks/useURLMetadata';
import { useHistoryImagePreview } from '@/hooks/useHistoryImagePreview';
import { useCardContextTransition } from '@/hooks/useCardContextTransition';
import { useCardContextDock, type DockSectionId } from '@/hooks/useCardContextDock';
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
  const { t: tHome } = useTranslation('home');
  const { t: tCommon } = useTranslation('common');
  const { theme } = useTheme();
  const { colors } = theme;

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

  const handleOpenDetail = useCallback(() => {
    if (!onOpenDetail) return;
    t.close(() => onOpenDetail(item));
  }, [item, onOpenDetail, t]);

  const confirmBarStyle = useAnimatedStyle(() => ({
    width: `${Math.max(0, Math.min(1, dock.confirmProgress.value)) * 100}%`,
  }));

  const sourceDevice = item.deviceName || item.from || tHome('detail.unknownDevice');
  const relativeTime = formatRelativeTime(item.timestamp);
  const firstTag = item.tags?.[0];
  const rippleColor = colors.fillSecondary as string;
  const dockBg = colors.surfaceHigh as string;

  const sectionTitle = (id: DockSectionId) => {
    switch (id) {
      case 'content':
        return tr('menu.sectionContent');
      case 'organize':
        return tr('menu.sectionOrganize');
      case 'plugins':
        return tr('menu.sectionPlugins');
    }
  };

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
          {/* 1. Top M3 Tonal Context Rail */}
          <Animated.View
            style={[s.topRail, { maxWidth: t.maxContentWidth }, t.topRailStyle]}
            pointerEvents="box-none"
          >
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
              {firstTag && dock.editTagsAction ? (
                <Pressable
                  testID="history-top-tag"
                  onPress={() => runAction(dock.editTagsAction!)}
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
              {dock.pinAction ? (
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
                    onPress={() => runAction(dock.pinAction!)}
                    accessibilityRole="button"
                    accessibilityLabel={dock.pinAction.label}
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
                  onPress={() => t.close()}
                  accessibilityRole="button"
                  accessibilityLabel={tr('menu.closeMenu')}
                  android_ripple={{ color: rippleColor, foreground: true }}
                  style={s.topCircleBtn}
                >
                  <Ionicons name="close" size={19} color={colors.textPrimary} />
                </Pressable>
              </View>
            </View>
          </Animated.View>

          {/* 2. Center Maximized M3 Hero Preview (with Drag-to-Dismiss) */}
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

          {/* 3. Bottom Material 3 Expressive Action Dock */}
          <Animated.View style={[s.dockOuter, { maxWidth: t.maxContentWidth }, t.dockStyle]}>
            <View
              style={[
                s.dockCard,
                { backgroundColor: colors.surfaceHigh, borderColor: colors.separator },
              ]}
            >
              {dock.confirmingDelete && dock.dangerAction ? (
                <View style={s.confirmRow}>
                  <View
                    style={[
                      s.confirmCancelWrap,
                      { backgroundColor: colors.surfaceLow, borderColor: colors.separator },
                    ]}
                  >
                    <Pressable
                      testID="history-action-delete-cancel"
                      onPress={() => dock.cancelDeleteConfirm()}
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
                      onPress={() => {
                        const act = dock.dangerAction!;
                        dock.cancelDeleteConfirm();
                        t.close(act.onPress);
                      }}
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
              ) : (
                <View style={s.dockPrimaryRow}>
                  {dock.primaryAction ? (
                    <View style={[s.stadiumWrap, { backgroundColor: colors.accent }]}>
                      <Pressable
                        testID={`history-action-${dock.primaryAction.key}`}
                        onPress={() => runAction(dock.primaryAction!)}
                        accessibilityRole="button"
                        android_ripple={{ color: colors.fillPrimary as string, foreground: true }}
                        style={s.dockMainBtn}
                      >
                        <Ionicons
                          name={dock.primaryAction.icon as any}
                          size={18}
                          color={colors.onAccent}
                        />
                        <Text style={[s.dockMainBtnText, { color: colors.onAccent }]} numberOfLines={1}>
                          {dock.primaryAction.label}
                        </Text>
                      </Pressable>
                    </View>
                  ) : null}

                  {dock.secondaryAction ? (
                    <View style={[s.stadiumWrap, { backgroundColor: colors.accentContainer }]}>
                      <Pressable
                        testID={`history-action-${dock.secondaryAction.key}`}
                        onPress={() => runAction(dock.secondaryAction!)}
                        accessibilityRole="button"
                        android_ripple={{ color: rippleColor, foreground: true }}
                        style={s.dockMainBtn}
                      >
                        <Ionicons
                          name={dock.secondaryAction.icon as any}
                          size={18}
                          color={colors.onAccentContainer}
                        />
                        <Text
                          style={[s.dockMainBtnText, { color: colors.onAccentContainer }]}
                          numberOfLines={1}
                        >
                          {dock.secondaryAction.label}
                        </Text>
                      </Pressable>
                    </View>
                  ) : null}

                  {dock.railActions.length > 0 ? (
                    <View
                      style={[
                        s.dockIconWrap,
                        dock.expanded
                          ? { backgroundColor: colors.accent, borderColor: 'transparent' }
                          : { backgroundColor: colors.surfaceLow, borderColor: colors.separator },
                      ]}
                    >
                      <Pressable
                        testID="history-action-more"
                        onPress={() => dock.toggleExpanded()}
                        accessibilityRole="button"
                        accessibilityLabel={
                          dock.expanded ? tr('menu.collapseActions') : tr('menu.moreActions')
                        }
                        android_ripple={{ color: rippleColor, foreground: true }}
                        style={s.dockIconBtn}
                      >
                        <Ionicons
                          name={dock.expanded ? 'chevron-down' : 'ellipsis-horizontal'}
                          size={20}
                          color={dock.expanded ? colors.onAccent : colors.textPrimary}
                        />
                        {!dock.expanded ? (
                          <View style={[s.moreBadge, { backgroundColor: colors.accent }]}>
                            <Text style={[s.moreBadgeText, { color: colors.onAccent }]}>
                              {dock.railActions.length}
                            </Text>
                          </View>
                        ) : null}
                      </Pressable>
                    </View>
                  ) : null}

                  {dock.dangerAction ? (
                    <View
                      style={[
                        s.dockIconWrap,
                        { backgroundColor: colors.errorContainer, borderColor: 'transparent' },
                      ]}
                    >
                      <Pressable
                        testID={`history-action-${dock.dangerAction.key}`}
                        onPress={() => dock.startDeleteConfirm()}
                        accessibilityRole="button"
                        accessibilityLabel={dock.dangerAction.label}
                        android_ripple={{ color: rippleColor, foreground: true }}
                        style={s.dockIconBtn}
                      >
                        <Ionicons name="trash-outline" size={19} color={colors.onErrorContainer} />
                      </Pressable>
                    </View>
                  ) : null}
                </View>
              )}

              {dock.railActions.length > 0 ? (
                dock.expanded ? (
                  <ScrollView
                    style={{ maxHeight: t.expandedPanelMaxHeight }}
                    contentContainerStyle={s.expandedContent}
                    showsVerticalScrollIndicator={false}
                  >
                    {dock.expandedSections.map((section) => (
                      <View key={section.id} style={s.expandedSection}>
                        <Text style={[s.sectionTitle, { color: colors.textSecondary }]}>
                          {sectionTitle(section.id)}
                        </Text>
                        <View style={s.gridTwoCol}>
                          {section.items.map((action) => {
                            const isPinnedTile = action.key === 'togglePin' && item.pinned;
                            const isPlugin = dock.isPluginAction(action.key);
                            return (
                              <View
                                key={action.key}
                                style={[
                                  s.gridTileWrap,
                                  {
                                    backgroundColor: isPinnedTile
                                      ? colors.warningContainer
                                      : colors.surfaceLow,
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
                                  onPress={() => runAction(action)}
                                  accessibilityRole="button"
                                  android_ripple={{ color: rippleColor, foreground: true }}
                                  style={s.gridTileBtn}
                                >
                                  <Ionicons
                                    name={action.icon as any}
                                    size={18}
                                    color={
                                      isPinnedTile
                                        ? colors.onWarningContainer
                                        : isPlugin
                                          ? colors.accent
                                          : colors.textPrimary
                                    }
                                  />
                                  <View style={s.gridTileTextWrap}>
                                    <Text
                                      style={[
                                        s.gridTileLabel,
                                        {
                                          color: isPinnedTile
                                            ? colors.onWarningContainer
                                            : colors.textPrimary,
                                        },
                                      ]}
                                      numberOfLines={1}
                                    >
                                      {action.label}
                                    </Text>
                                    {isPlugin ? (
                                      <Text
                                        style={[s.gridTileSub, { color: colors.textSecondary }]}
                                        numberOfLines={1}
                                      >
                                        {tr('menu.pluginBadge')}
                                      </Text>
                                    ) : null}
                                  </View>
                                </Pressable>
                              </View>
                            );
                          })}
                        </View>
                      </View>
                    ))}
                  </ScrollView>
                ) : (
                  <M3EdgeFadedChipRail
                    actions={dock.railActions}
                    pinned={item.pinned}
                    isPluginAction={dock.isPluginAction}
                    theme={theme}
                    fadeColor={dockBg}
                    onPressAction={runAction}
                  />
                )
              ) : null}
            </View>
          </Animated.View>
        </View>
      </View>
    </Modal>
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
  theme: ReturnType<typeof useTheme>['theme'];
  fadeColor: string;
  onPressAction: (action: ActionMenuItem) => void;
}) {
  const { colors } = theme;
  const rippleColor = colors.fillSecondary as string;
  const [scrollState, setScrollState] = useState({ x: 0, contentW: 0, layoutW: 0 });

  const onScroll = useCallback((e: NativeSyntheticEvent<NativeScrollEvent>) => {
    const { contentOffset, contentSize, layoutMeasurement } = e.nativeEvent;
    setScrollState({
      x: contentOffset.x,
      contentW: contentSize.width,
      layoutW: layoutMeasurement.width,
    });
  }, []);

  const showLeftFade = scrollState.x > 4;
  const showRightFade =
    scrollState.contentW > scrollState.layoutW + 6 &&
    scrollState.x + scrollState.layoutW < scrollState.contentW - 4;

  return (
    <View style={s.railWrap}>
      <ScrollView
        horizontal
        showsHorizontalScrollIndicator={false}
        contentContainerStyle={s.railContent}
        scrollEventThrottle={16}
        onScroll={onScroll}
        onContentSizeChange={(contentW) =>
          setScrollState((prev) => ({ ...prev, contentW }))
        }
        onLayout={(e) => {
          const layoutW = e.nativeEvent.layout.width;
          setScrollState((prev) => ({ ...prev, layoutW }));
        }}
      >
        {actions.map((action) => {
          const isPinnedChip = action.key === 'togglePin' && pinned;
          const isPlugin = isPluginAction(action.key);
          return (
            <View
              key={action.key}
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
                onPress={() => onPressAction(action)}
                accessibilityRole="button"
                android_ripple={{ color: rippleColor, foreground: true }}
                style={s.chipBtn}
              >
                <Ionicons
                  name={action.icon as any}
                  size={16}
                  color={
                    isPinnedChip
                      ? colors.onWarningContainer
                      : isPlugin
                        ? colors.accent
                        : colors.textPrimary
                  }
                />
                <Text
                  style={[
                    s.chipLabel,
                    { color: isPinnedChip ? colors.onWarningContainer : colors.textPrimary },
                  ]}
                  numberOfLines={1}
                >
                  {action.label}
                </Text>
              </Pressable>
            </View>
          );
        })}
      </ScrollView>
      {showLeftFade ? <RailEdgeFade side="left" color={fadeColor} /> : null}
      {showRightFade ? <RailEdgeFade side="right" color={fadeColor} /> : null}
    </View>
  );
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

// ─── M3 Hero Preview Card ─────────────────────────────────────────

interface HeroPreviewProps {
  item: ClipboardItem;
  displayKind: DisplayKind;
  theme: ReturnType<typeof useTheme>['theme'];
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
  theme: ReturnType<typeof useTheme>['theme'];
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
    elevation: 4,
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
    elevation: 4,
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
    elevation: 6,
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
    elevation: 8,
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
