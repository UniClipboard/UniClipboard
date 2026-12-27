import { useCallback, useMemo, useRef, useState } from 'react';
import {
  useNavigation,
  type CompositeNavigationProp,
} from '@react-navigation/native';
import {
  createBottomTabNavigator,
  type BottomTabBarProps,
  type BottomTabNavigationOptions,
  type BottomTabNavigationProp,
} from '@react-navigation/bottom-tabs';
import type { NativeStackNavigationProp } from '@react-navigation/native-stack';
import { useReducedMotion, useSharedValue } from 'react-native-reanimated';
import { useTranslation } from 'react-i18next';
import type { HomeAddActions } from '@/components/HomeTopBar.types';
import { IosFloatingNavigationBar } from '@/components/ios/IosFloatingNavigationBar';
import { useEngineStore } from '@/engine/store';
import { useTheme } from '@/hooks/useTheme';
import {
  IosFloatingBarContext,
  type IosFloatingBarContextValue,
} from '@/navigation/ios/iosFloatingBarContext';
import { HomeView } from '@/screens/HomeView';
import { needsDeviceApproval } from '@/screens/pairing/pairingUtils';
import { SettingsScreen } from '@/screens/SettingsScreen';
import { DevicesScreen } from '@/screens/DevicesScreen';
import { useCloudStore } from '@/stores/cloudStore';
import { duration, easing } from '@/theme/motion';
import type {
  MainTabParamList,
  RootStackParamList,
} from './AppNavigator.types';

const Tab = createBottomTabNavigator<MainTabParamList>();

type ClipboardNavigation = CompositeNavigationProp<
  BottomTabNavigationProp<MainTabParamList, 'Clipboard'>,
  NativeStackNavigationProp<RootStackParamList>
>;

/** 向下滚动收起与向上滚动展开的迟滞阈值（pt）。 */
const SCROLL_TOP_EXPAND_Y = 18;
const SCROLL_DOWN_MINIMIZE_Y = 44;
const SCROLL_DOWN_DELTA = 4;
const SCROLL_UP_DELTA = -8;

function ClipboardDestination({
  onImmersiveModeChange,
}: {
  onImmersiveModeChange: (immersive: boolean) => void;
}) {
  const navigation = useNavigation<ClipboardNavigation>();
  const openSettings = useCallback(
    () => navigation.navigate('Preferences'),
    [navigation],
  );
  return (
    <HomeView
      onOpenSettings={openSettings}
      onImmersiveModeChange={onImmersiveModeChange}
    />
  );
}

/**
 * iOS 主页面：顶级目的地 剪贴板 / 设备 / 设置。
 * 底部采用重新设计的 Liquid Glass 纯图标悬浮胶囊 + 右侧独立「+」圆钮（下滑自动收起为左右 48pt 圆钮，
 * 点按左下圆钮立即展开，点按「+」交错弹出 Liquid Glass 胶囊梯队）。
 * 首页搜索已移至顶栏右上玻璃胶囊；搜索 / 多选 / 详情 / 二级设置页打开时收起整个底部悬浮栏。
 */
export function MainScreen() {
  const { t } = useTranslation('home');
  const { theme } = useTheme();
  const reduceMotion = useReducedMotion();
  const [homeImmersive, setHomeImmersive] = useState(false);
  const [subPageHiddenByTab, setSubPageHiddenByTab] = useState<
    Record<keyof MainTabParamList, boolean>
  >({
    Clipboard: false,
    Devices: false,
    Preferences: false,
  });
  // 用 ref 持有首页最新动作回调，仅在「有无可用动作」布尔值切换时触发重渲，避免首页渲染引起 MainScreen 级联重渲
  const addActionsRef = useRef<HomeAddActions | null>(null);
  const [hasAddActions, setHasAddActions] = useState(false);
  const activeTabRef = useRef<keyof MainTabParamList>('Clipboard');
  const lastScrollYRef = useRef<Record<keyof MainTabParamList, number>>({
    Clipboard: 0,
    Devices: 0,
    Preferences: 0,
  });

  const minimized = useSharedValue(false);
  const fabOpen = useSharedValue(false);

  const pendingApprovalCount = useEngineStore((s) =>
    s.mode === 'live' ? s.devices.filter(needsDeviceApproval).length : 0,
  );
  const needsCloudReauth = useCloudStore((s) => s.status?.reauth_required === true);

  const expandBar = useCallback(() => {
    minimized.value = false;
  }, [minimized]);

  const reportScrollOffset = useCallback(
    (tab: keyof MainTabParamList, y: number) => {
      const clampedY = Math.max(0, y);
      const prevY = lastScrollYRef.current[tab] ?? 0;
      const dy = clampedY - prevY;
      lastScrollYRef.current[tab] = clampedY;

      if (tab !== activeTabRef.current) return;
      if (clampedY <= SCROLL_TOP_EXPAND_Y) {
        if (minimized.value) minimized.value = false;
      } else if (dy > SCROLL_DOWN_DELTA && clampedY > SCROLL_DOWN_MINIMIZE_Y) {
        if (!minimized.value) minimized.value = true;
      } else if (dy < SCROLL_UP_DELTA) {
        if (minimized.value) minimized.value = false;
      }
    },
    [minimized],
  );

  const registerAddActions = useCallback((actions: HomeAddActions | null) => {
    addActionsRef.current = actions;
    const nextHas = actions != null;
    setHasAddActions((prev) => (prev === nextHas ? prev : nextHas));
  }, []);

  const stableAddActions = useMemo<HomeAddActions | null>(
    () =>
      hasAddActions
        ? {
            onTakePhoto: () => addActionsRef.current?.onTakePhoto(),
            onPickImage: () => addActionsRef.current?.onPickImage(),
            onPickFile: () => addActionsRef.current?.onPickFile(),
            onUploadClipboard: () => addActionsRef.current?.onUploadClipboard(),
            onSync: () => addActionsRef.current?.onSync(),
          }
        : null,
    [hasAddActions],
  );

  const setSubPageHidden = useCallback(
    (tab: keyof MainTabParamList, hidden: boolean) => {
      if (!hidden) {
        minimized.value = false;
      }
      setSubPageHiddenByTab((prev) =>
        prev[tab] === hidden ? prev : { ...prev, [tab]: hidden },
      );
    },
    [minimized],
  );

  const handleHomeImmersiveChange = useCallback(
    (immersive: boolean) => {
      if (!immersive) {
        minimized.value = false;
      }
      setHomeImmersive(immersive);
    },
    [minimized],
  );

  const floatingBarContext = useMemo<IosFloatingBarContextValue>(
    () => ({
      minimized,
      fabOpen,
      reportScrollOffset,
      expandBar,
      registerAddActions,
      setSubPageHidden,
    }),
    [minimized, fabOpen, reportScrollOffset, expandBar, registerAddActions, setSubPageHidden],
  );

  const renderTabBar = useCallback(
    (props: BottomTabBarProps) => {
      const activeRouteName = props.state.routes[props.state.index]?.name as
        | keyof MainTabParamList
        | undefined;
      if (activeRouteName && activeTabRef.current !== activeRouteName) {
        activeTabRef.current = activeRouteName;
        minimized.value = false;
      }
      const hidden =
        (activeRouteName === 'Clipboard' && homeImmersive) ||
        (activeRouteName != null && subPageHiddenByTab[activeRouteName]);

      return (
        <IosFloatingNavigationBar
          {...props}
          hidden={hidden}
          minimized={minimized}
          fabOpenSignal={fabOpen}
          onExpandBar={expandBar}
          addActions={stableAddActions}
          onBeforeGlobalAddAction={
            activeRouteName && activeRouteName !== 'Clipboard'
              ? () => props.navigation.navigate('Clipboard')
              : undefined
          }
        />
      );
    },
    [
      stableAddActions,
      expandBar,
      fabOpen,
      homeImmersive,
      minimized,
      subPageHiddenByTab,
    ],
  );

  const screenOptions = useMemo<BottomTabNavigationOptions>(
    () => ({
      headerShown: false,
      lazy: false,
      animation: reduceMotion ? 'none' : 'fade',
      transitionSpec: reduceMotion
        ? undefined
        : {
            animation: 'timing',
            config: { duration: duration.fast, easing: easing.standard },
          },
      sceneStyle: { backgroundColor: theme.colors.background as string },
    }),
    [reduceMotion, theme.colors.background],
  );

  return (
    <IosFloatingBarContext.Provider value={floatingBarContext}>
      <Tab.Navigator tabBar={renderTabBar} screenOptions={screenOptions}>
        <Tab.Screen name="Clipboard" options={{ title: t('nav.clipboard') }}>
          {() => (
            <ClipboardDestination onImmersiveModeChange={handleHomeImmersiveChange} />
          )}
        </Tab.Screen>
        <Tab.Screen
          name="Devices"
          options={{
            title: t('nav.devices'),
            tabBarBadge:
              pendingApprovalCount > 0 ? pendingApprovalCount : undefined,
          }}
        >
          {({ route }) => <DevicesScreen {...route.params} />}
        </Tab.Screen>
        <Tab.Screen
          name="Preferences"
          options={{
            title: t('nav.settings'),
            tabBarBadge: needsCloudReauth ? t('settings:live.cloudReauthRequired') : undefined,
          }}
        >
          {({ route }) => <SettingsScreen initialSection={route.params?.section} />}
        </Tab.Screen>
      </Tab.Navigator>
    </IosFloatingBarContext.Provider>
  );
}
