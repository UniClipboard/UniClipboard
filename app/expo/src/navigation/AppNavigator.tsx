import { useCallback, useEffect, useMemo, useRef } from "react";
import {
  NavigationContainer,
  DefaultTheme,
  DarkTheme,
  useNavigationContainerRef,
  type InitialState,
} from "@react-navigation/native";
import { createNativeStackNavigator } from "@react-navigation/native-stack";
import { ActivityIndicator, Platform, Text, View } from "react-native";
import { useTranslation } from "react-i18next";
import { M3IconButton } from "@/components/android/M3IconButton";
import { getDemoInitialNavigation } from "@/engine/demoRuntimeLoader";
import { unicEngineNative } from "@/engine/nativeModule";
import { useEngineStore } from "@/engine/store";
import { useTheme } from "@/hooks/useTheme";
import { MigrationSetupScreen } from "@/screens/setup/MigrationSetupScreen";
import { OnboardingScreen } from "@/screens/OnboardingScreen";
import { SettingsScreen } from "@/screens/SettingsScreen";
import { SettingsSubScreen } from "@/screens/settings/SettingsSubScreen";
import { MainScreen } from "./MainScreen";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { SendSheetHost } from "@/screens/SendSheetHost";
import { PairingApprovalHost } from "@/screens/pairing/PairingApprovalHost";
import { AndroidUpdateHost } from "@/updates/AndroidUpdateHost";
import { hideLaunchSplash } from "@/utils/splashScreen";
import type { RootStackParamList, SettingsSubSection } from "./AppNavigator.types";
export type {
  RootStackParamList,
  SettingsSubSection,
} from "./AppNavigator.types";
const Stack = createNativeStackNavigator<RootStackParamList>();

export function AppNavigator() {
  const { theme, isThemeReady } = useTheme();
  const { t } = useTranslation();
  const insets = useSafeAreaInsets();
  const base = theme.isDark ? DarkTheme : DefaultTheme;
  const mode = useEngineStore((s) => s.mode);
  const bootStage = useEngineStore((s) => s.bootStage);
  const bootstrap = useEngineStore((s) => s.bootstrap);
  const completeSetupAndEnterMain = useEngineStore((s) => s.completeSetupAndEnterMain);
  const splashHiddenRef = useRef(false);
  const navigationRef = useNavigationContainerRef<RootStackParamList>();
  const isAndroid = Platform.OS === "android";
  const demoNav = useMemo(() => getDemoInitialNavigation(), []);
  const demoNavAppliedRef = useRef(false);

  const initialNavigationState = useMemo<InitialState | undefined>(() => {
    if (!isAndroid || !demoNav) return undefined;
    const tabRoutes = [{ name: "Clipboard" }, { name: "Devices" }, { name: "Preferences" }];
    const tabIndex = Math.max(
      0,
      tabRoutes.findIndex((route) => route.name === demoNav.tab),
    );
    const mainRoute = {
      name: "Main",
      state: {
        index: tabIndex,
        routes: tabRoutes,
      },
    };
    if (demoNav.settingsSection) {
      return {
        index: 1,
        routes: [
          mainRoute,
          { name: "SettingsSub", params: { section: demoNav.settingsSection } },
        ],
      };
    }
    return {
      index: 0,
      routes: [mainRoute],
    };
  }, [demoNav, isAndroid]);

  const syncSmoothnessScreen = useCallback(() => {
    const route = navigationRef.getCurrentRoute();
    if (!route?.name) return;
    const params = route.params as { section?: string } | undefined;
    const screenName =
      route.name === "SettingsSub" && params?.section
        ? `SettingsSub:${params.section}`
        : route.name;
    unicEngineNative.setSmoothnessScreen(screenName);
  }, [navigationRef]);

  const handleNavigationReady = useCallback(() => {
    syncSmoothnessScreen();
    if (isAndroid || !demoNav || demoNavAppliedRef.current) return;
    demoNavAppliedRef.current = true;
    const navigateToTarget = () => {
      if (!navigationRef.isReady()) return;
      if (demoNav.tab === "Preferences") {
        navigationRef.navigate("Main", {
          screen: "Preferences",
          params: demoNav.settingsSection ? { section: demoNav.settingsSection } : undefined,
        });
      } else if (demoNav.tab === "Devices") {
        navigationRef.navigate("Main", { screen: "Devices" });
      }
    };
    // Defer one tick so iOS UITabBarController confirms initial provenance before programmatic switch.
    setTimeout(navigateToTarget, 150);
  }, [demoNav, isAndroid, navigationRef, syncSmoothnessScreen]);

  useEffect(() => {
    void bootstrap();
  }, [bootstrap]);

  useEffect(() => {
    if (splashHiddenRef.current || bootStage === "loading" || !isThemeReady) {
      return;
    }
    let frame1 = 0;
    let frame2 = 0;
    frame1 = requestAnimationFrame(() => {
      frame2 = requestAnimationFrame(() => {
        if (!splashHiddenRef.current) {
          splashHiddenRef.current = true;
          hideLaunchSplash();
        }
      });
    });
    return () => {
      cancelAnimationFrame(frame1);
      cancelAnimationFrame(frame2);
    };
  }, [bootStage, isThemeReady]);

  if (bootStage === "loading") {
    return (
      <View
        style={{
          flex: 1,
          alignItems: "center",
          justifyContent: "center",
          backgroundColor: theme.colors.background,
        }}
      >
        <ActivityIndicator size="large" color={theme.colors.accent} />
      </View>
    );
  }

  if (mode === "live" && bootStage === "setup") {
    return <MigrationSetupScreen />;
  }

  if (mode === "live" && bootStage === "onboarding") {
    return (
      <OnboardingScreen
        onComplete={async (shareTelemetry) => {
          await useEngineStore.getState().ensureEngineStartedForOnboarding();
          await unicEngineNative.setTelemetryEnabled(shareTelemetry);
          await completeSetupAndEnterMain();
        }}
      />
    );
  }

  const subScreenTitle = (section: SettingsSubSection) =>
    section === "clipboard"
      ? t("settings:ios.extensions.clipboardAccess")
      : section === "keyboard" || section === "share"
        ? t(`settings:ios.extensions.${section}`)
        : t(`settings:category.${section}`, { defaultValue: section });

  const navigator = (
    <>
      <NavigationContainer
        ref={navigationRef}
        initialState={initialNavigationState}
        onReady={handleNavigationReady}
        onStateChange={syncSmoothnessScreen}
        theme={{
          ...base,
          colors: {
            ...base.colors,
            background: theme.colors.background as string,
            card: theme.colors.surface as string,
            text: theme.colors.textPrimary as string,
            primary: theme.colors.accent as string,
          },
        }}
      >
        <Stack.Navigator
          initialRouteName="Main"
          screenOptions={{ headerShown: false }}
        >
          <Stack.Screen name="Main" component={MainScreen} />
          <Stack.Screen
            name="Settings"
            component={SettingsScreen}
            options={
              isAndroid
                ? {
                    headerShown: true,
                    title: t("common:action.settings"),
                    presentation: "card",
                    animation: "slide_from_right",
                    headerStyle: { backgroundColor: theme.colors.background as string },
                    headerShadowVisible: false,
                    headerTintColor: theme.colors.textPrimary as string,
                  }
                : undefined
            }
          />
          <Stack.Screen
            name="SettingsSub"
            component={SettingsSubScreen}
            options={
              isAndroid
                ? ({ navigation, route }) => ({
                    headerShown: true,
                    title: subScreenTitle(route.params.section),
                    presentation: "card",
                    animation: "slide_from_right",
                    headerStyle: { backgroundColor: theme.colors.background as string },
                    headerShadowVisible: false,
                    headerTintColor: theme.colors.textPrimary as string,
                    headerLeft: () => (
                      <M3IconButton
                        testID="settings-back"
                        icon="arrow-back"
                        accessibilityLabel={t("common:action.back")}
                        onPress={() => navigation.goBack()}
                        colors={theme.colors}
                        iconColor={theme.colors.textPrimary}
                      />
                    ),
                  })
                : undefined
            }
          />
        </Stack.Navigator>
      </NavigationContainer>
      <SendSheetHost />
      <PairingApprovalHost />
    </>
  );

  if (mode === "unavailable") {
    return (
      <View
        style={{
          flex: 1,
          paddingTop: insets.top,
          paddingHorizontal: 24,
          alignItems: "center",
          justifyContent: "center",
          backgroundColor: theme.colors.background,
        }}
      >
        <Text
          testID="engine-unavailable"
          style={{ color: theme.colors.textPrimary, fontSize: 16, textAlign: "center" }}
        >
          {t("shell:unavailable")}
        </Text>
      </View>
    );
  }

  return <AndroidUpdateHost>{navigator}</AndroidUpdateHost>;
}
