import React from 'react';
import { ScrollView, StyleSheet } from 'react-native';
import {
  HStack,
  Host,
  Image,
  Label,
  Menu,
  Picker,
  Text as SwiftUIText,
} from '@expo/ui/swift-ui';
import {
  fixedSize,
  font,
  foregroundStyle,
  frame,
  glassEffect,
  lineLimit,
  padding,
  pickerStyle,
  tag,
} from '@expo/ui/swift-ui/modifiers';
import type { SFSymbol } from 'sf-symbols-typescript';
import { useTranslation } from 'react-i18next';
import { iosAccent, iosOnAccent, iosSystemHex } from '@/theme/iosDesignTokens';
import { getDisplayKindLabel, type DisplayKind } from '@/utils/displayKind';
import {
  getHistoryDateFilterLabel,
  getHistoryFilterDateOptions,
  getHistoryFilterSourceOptions,
  getHistorySourceFilterLabel,
  HISTORY_FILTER_KIND_OPTIONS,
} from '@/utils/historyFilterOptions';
import type { HistoryDateFilter, HistorySourceFilter } from '@/utils/historyFilters';
import type { HomeController } from '../useHomeController';

export const SEARCH_FILTER_BAR_HEIGHT = 34;

const KIND_SYMBOL: Record<DisplayKind, SFSymbol> = {
  text: 'text.alignleft',
  url: 'link',
  image: 'photo',
  file: 'doc',
  group: 'square.stack',
};
const SOURCE_SYMBOL: Record<Exclude<HistorySourceFilter, 'all'>, SFSymbol> = {
  local: 'iphone',
  remote: 'laptopcomputer',
};
const ALL = 'all';

/**
 * 搜索结果视图的固定筛选行(iOS):类型 / 时间 / 来源 / 标签独立下拉胶囊,全宽贴边横向滚动,
 * 避免多维度或长标签时溢出裁切。每个胶囊打开原生单选 Picker 菜单(首项「全部」清除该维度),
 * 生效态以墨色玻璃与维度图标高亮;统一「清除」入口位于下方结果数行右侧。
 */
export function HomeSearchFilterBar({ c }: { c: HomeController }) {
  const { t } = useTranslation('history');
  const kind = c.selectedFilterKinds[0] ?? null;
  const date = c.selectedDateFilter;
  const source = c.selectedSourceFilter;
  const isDark = c.theme.isDark;

  return (
    <ScrollView
      testID="history-search-filter-bar"
      horizontal
      showsHorizontalScrollIndicator={false}
      keyboardShouldPersistTaps="handled"
      style={styles.scroll}
      contentContainerStyle={styles.content}
    >
      <FilterMenu
        testID="history-filter-kind"
        label={kind ? getDisplayKindLabel(kind) : t('filter.chip.kind')}
        symbol={kind ? KIND_SYMBOL[kind] : undefined}
        active={kind !== null}
        isDark={isDark}
        selection={kind ?? ALL}
        onChange={(value) => c.handleSelectFilterKind(value === ALL ? null : (value as DisplayKind))}
      >
        <Label title={t('search.allTypes', { ns: 'home' })} systemImage="square.grid.2x2" modifiers={[tag(ALL)]} />
        {HISTORY_FILTER_KIND_OPTIONS.map((option) => (
          <Label
            key={option}
            title={getDisplayKindLabel(option)}
            systemImage={KIND_SYMBOL[option]}
            modifiers={[tag(option)]}
          />
        ))}
      </FilterMenu>
      <FilterMenu
        testID="history-filter-date"
        label={date !== 'all' ? getHistoryDateFilterLabel(date) : t('filter.chip.date')}
        symbol={date !== 'all' ? 'calendar' : undefined}
        active={date !== 'all'}
        isDark={isDark}
        selection={date}
        onChange={(value) => c.setSelectedDateFilter(value as HistoryDateFilter)}
      >
        {getHistoryFilterDateOptions().map((option) => (
          <SwiftUIText key={option.value} modifiers={[tag(option.value)]}>
            {option.value === 'all' ? t('search.anyTime', { ns: 'home' }) : option.label}
          </SwiftUIText>
        ))}
      </FilterMenu>
      <FilterMenu
        testID="history-filter-source"
        label={source !== 'all' ? getHistorySourceFilterLabel(source) : t('filter.chip.source')}
        symbol={source !== 'all' ? SOURCE_SYMBOL[source] : undefined}
        active={source !== 'all'}
        isDark={isDark}
        selection={source}
        onChange={(value) => c.setSelectedSourceFilter(value as HistorySourceFilter)}
      >
        {getHistoryFilterSourceOptions().map((option) => (
          <Label
            key={option.value}
            title={option.label}
            systemImage={option.value === 'all' ? 'square.grid.2x2' : SOURCE_SYMBOL[option.value]}
            modifiers={[tag(option.value)]}
          />
        ))}
      </FilterMenu>
      {c.availableTags.length > 0 && (
        <FilterMenu
          testID="history-filter-tag"
          label={c.selectedTag ?? t('tags.filter')}
          symbol={c.selectedTag !== null ? 'tag' : undefined}
          active={c.selectedTag !== null}
          isDark={isDark}
          selection={c.selectedTag === null ? ALL : `tag:${c.selectedTag}`}
          onChange={(value) => c.setSelectedTag(value === ALL ? null : value.slice(4))}
        >
          <SwiftUIText modifiers={[tag(ALL)]}>{t('tags.all')}</SwiftUIText>
          {c.availableTags.map((value) => (
            <SwiftUIText key={value} modifiers={[tag(`tag:${value}`)]}>{value}</SwiftUIText>
          ))}
        </FilterMenu>
      )}
    </ScrollView>
  );
}

function FilterMenu({
  testID,
  label,
  symbol,
  active,
  isDark,
  selection,
  onChange,
  children,
}: {
  testID: string;
  label: string;
  symbol?: SFSymbol;
  active: boolean;
  isDark: boolean;
  selection: string;
  onChange: (value: string) => void;
  children: React.ReactNode;
}) {
  const ink = isDark ? iosAccent.dark : iosAccent.light;
  const onInk = isDark ? iosOnAccent.dark : iosOnAccent.light;
  const foreground = active ? onInk : isDark ? iosSystemHex.label.dark : iosSystemHex.label.light;
  const chevronColor = active
    ? onInk
    : isDark
      ? iosSystemHex.secondaryLabel.dark
      : iosSystemHex.secondaryLabel.light;

  return (
    <Host matchContents style={styles.pillHost}>
      <Menu
        testID={testID}
        label={
          <HStack
            spacing={4}
            modifiers={[
              fixedSize(),
              padding({ leading: symbol ? 10 : 12, trailing: 10 }),
              frame({ height: SEARCH_FILTER_BAR_HEIGHT }),
              glassEffect({
                glass: { variant: 'regular', interactive: true, tint: active ? ink : undefined },
                shape: 'capsule',
              }),
            ]}
          >
            {symbol ? <Image systemName={symbol} size={13} color={foreground} /> : null}
            <SwiftUIText
              modifiers={[
                font({ size: 14, weight: active ? 'semibold' : 'medium' }),
                foregroundStyle(foreground),
                lineLimit(1),
              ]}
            >
              {label}
            </SwiftUIText>
            <Image
              systemName="chevron.down"
              size={10}
              color={chevronColor}
              modifiers={[font({ weight: 'semibold' })]}
            />
          </HStack>
        }
      >
        <Picker selection={selection} onSelectionChange={(value) => onChange(String(value))} modifiers={[pickerStyle('inline')]}>
          {children}
        </Picker>
      </Menu>
    </Host>
  );
}

const styles = StyleSheet.create({
  scroll: {
    flexGrow: 0,
    height: SEARCH_FILTER_BAR_HEIGHT,
  },
  content: {
    paddingHorizontal: 16,
    gap: 8,
    alignItems: 'center',
  },
  pillHost: {
    height: SEARCH_FILTER_BAR_HEIGHT,
  },
});
