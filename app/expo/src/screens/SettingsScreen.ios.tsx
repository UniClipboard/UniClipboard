import { useCallback, useEffect, useState } from 'react';
import { StyleSheet, View } from 'react-native';
import { Host, NavigationDestination, NavigationStack, ZStack } from '@expo/ui/swift-ui';
import { frame, tint } from '@expo/ui/swift-ui/modifiers';
import { useTranslation } from 'react-i18next';

import { IosPageChromeProvider, type IosPageChrome } from '@/components/ui';
import { IosTabHeader } from '@/components/ui/IosTabHeader.ios';
import { unicEngineNative } from '@/engine/nativeModule';
import type { SettingsSubSection } from '@/navigation/AppNavigator.types';
import { useHideTabBarOnSubPage } from '@/navigation/ios/useHideTabBarOnSubPage';
import { iosAccentColor } from '@/theme/iosDesignTokens';
import { AboutPage } from './settings/ios/AboutPage';
import { AccountPage } from './settings/ios/AccountPage';
import { ClipboardAccessPage } from './settings/ios/ClipboardAccessPage';
import { ClipboardSettingsGuideSheet } from './settings/ios/ClipboardSettingsGuideSheet';
import { DeveloperPage } from './settings/ios/DeveloperPage';
import { DiagnosticsPage } from './settings/ios/DiagnosticsPage';
import { HistoryPage } from './settings/ios/HistoryPage';
import { KeyboardPage } from './settings/ios/KeyboardPage';
import { ExternalAccessPage } from './settings/ios/ExternalAccessPage';
import { NetworkPage } from './settings/ios/NetworkPage';
import { PrivacyPage } from './settings/ios/PrivacyPage';
import { SettingFieldSheet } from './settings/ios/SettingFieldSheet';
import { SettingsRootPage } from './settings/ios/SettingsRootPage';
import { ShareFavoritesGuideSheet } from './settings/ios/ShareFavoritesGuideSheet';
import { SharePage } from './settings/ios/SharePage';
import { ShortcutsPage } from './settings/ios/ShortcutsPage';
import { StoragePage } from './settings/ios/StoragePage';
import { SyncPage } from './settings/ios/SyncPage';
import type { IosSettingFieldEdit, IosSettingsPage } from './settings/ios/types';

const fillModifier = frame({ maxWidth: Infinity, maxHeight: Infinity });
const NAVIGATION_CHROME: IosPageChrome = { kind: 'navigation' };
const IOS_SETTINGS_PAGES = new Set<string>([
  'account',
  'sync',
  'history',
  'storage',
  'externalAccess',
  'network',
  'clipboard',
  'keyboard',
  'share',
  'shortcuts',
  'diagnostics',
  'privacy',
  'about',
  'developer',
]);

/**
 * iOS「设置」标签页（对齐 v1 SettingsScreen.ios.tsx）。
 * 全屏 Host 内持有 SwiftUI NavigationStack，子页原生推入/侧滑返回并自动隐藏底部 Tab Bar；
 * 剪贴板授权图文引导、分享收藏引导与文本编辑 sheet 均作为导航栈兄弟节点由本稳定宿主持有。
 */
export function SettingsScreen({ initialSection }: { initialSection?: SettingsSubSection } = {}) {
  const { t } = useTranslation('home');
  const [previousSection, setPreviousSection] = useState(initialSection);
  const [path, setPath] = useState<string[]>(() =>
    initialSection && IOS_SETTINGS_PAGES.has(initialSection) ? [initialSection] : [],
  );
  const [clipboardGuideVisible, setClipboardGuideVisible] = useState(false);
  const [shareGuideVisible, setShareGuideVisible] = useState(false);
  const [fieldEdit, setFieldEdit] = useState<IosSettingFieldEdit | null>(null);
  useHideTabBarOnSubPage(path, 'Preferences');

  if (initialSection !== previousSection) {
    setPreviousSection(initialSection);
    if (initialSection && IOS_SETTINGS_PAGES.has(initialSection)) {
      setPath([initialSection]);
    }
  }

  useEffect(() => {
    const active = path[path.length - 1];
    unicEngineNative.setSmoothnessScreen(active ? `SettingsSub:${active}` : 'Settings');
  }, [path]);

  const openSubPage = useCallback((page: IosSettingsPage) => {
    if (page === 'root') return;
    setPath((current) => [...current, page]);
  }, []);

  const popSubPage = useCallback(() => {
    setPath((current) => (current.length > 0 ? current.slice(0, -1) : current));
  }, []);

  return (
    <View style={styles.host}>
      <Host style={styles.host}>
        <ZStack modifiers={[fillModifier, ...(iosAccentColor ? [tint(iosAccentColor)] : [])]}>
          <IosPageChromeProvider value={NAVIGATION_CHROME}>
            <NavigationStack path={path} onPathChange={setPath}>
              <SettingsRootPage onNavigate={openSubPage} />
              <NavigationDestination value="account">
                <AccountPage onClose={popSubPage} />
              </NavigationDestination>
              <NavigationDestination value="sync">
                <SyncPage onEdit={setFieldEdit} />
              </NavigationDestination>
              <NavigationDestination value="history">
                <HistoryPage onEdit={setFieldEdit} />
              </NavigationDestination>
              <NavigationDestination value="storage">
                <StoragePage active={path.at(-1) === 'storage'} />
              </NavigationDestination>
              <NavigationDestination value="externalAccess">
                {path.at(-1) === 'externalAccess' ? <ExternalAccessPage onEdit={setFieldEdit} /> : null}
              </NavigationDestination>
              <NavigationDestination value="network">
                <NetworkPage onEdit={setFieldEdit} onOpenAccount={() => openSubPage('account')} />
              </NavigationDestination>
              <NavigationDestination value="clipboard">
                <ClipboardAccessPage onOpenSettingsGuide={() => setClipboardGuideVisible(true)} />
              </NavigationDestination>
              <NavigationDestination value="keyboard">
                <KeyboardPage />
              </NavigationDestination>
              <NavigationDestination value="share">
                <SharePage onOpenFavoritesGuide={() => setShareGuideVisible(true)} />
              </NavigationDestination>
              <NavigationDestination value="shortcuts">
                <ShortcutsPage />
              </NavigationDestination>
              <NavigationDestination value="diagnostics">
                <DiagnosticsPage />
              </NavigationDestination>
              <NavigationDestination value="privacy">
                <PrivacyPage />
              </NavigationDestination>
              <NavigationDestination value="about">
                <AboutPage />
              </NavigationDestination>
              <NavigationDestination value="developer">
                <DeveloperPage />
              </NavigationDestination>
            </NavigationStack>
          </IosPageChromeProvider>

          <ClipboardSettingsGuideSheet
            visible={clipboardGuideVisible}
            onClose={() => setClipboardGuideVisible(false)}
          />
          <ShareFavoritesGuideSheet
            visible={shareGuideVisible}
            onClose={() => setShareGuideVisible(false)}
          />
          <SettingFieldSheet edit={fieldEdit} onClose={() => setFieldEdit(null)} />
        </ZStack>
      </Host>
      {path.length === 0 ? <IosTabHeader overlay title={t('nav.settings')} /> : null}
    </View>
  );
}

const styles = StyleSheet.create({
  host: { flex: 1 },
});
