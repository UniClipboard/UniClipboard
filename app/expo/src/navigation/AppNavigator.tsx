import { useCallback, useEffect, useMemo, useRef } from "react";
import {
  NavigationContainer,
  DefaultTheme,
  DarkTheme,
  useNavigationContainerRef,
} from "@react-navigation/native";
import { createNativeStackNavigator } from "@react-navigation/native-stack";
import { ActivityIndicator, Text, View } from "react-native";
import { useTranslation } from "react-i18next";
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
import type { RootStackParamList } from "./AppNavigator.types";
export type {
  RootStackParamList,
  SettingsSubSection,
} from "./AppNavigator.types";
const Stack = createNativeStackNavigator<RootStackParamList>();

export function AppNavigator() {
  const { theme } = useTheme();
  const { t } = useTranslation();
  const insets = useSafeAreaInsets();
  const base = theme.isDark ? DarkTheme : DefaultTheme;
  const mode = useEngineStore((s) => s.mode);
  const bootStage = useEngineStore((s) => s.bootStage);
  const bootstrap = useEngineStore((s) => s.bootstrap);
  const completeSetupAndEnterMain = useEngineStore((s) => s.completeSetupAndEnterMain);
  const navigationRef = useNavigationContainerRef<RootStackParamList>();
  const demoNav = useMemo(() => getDemoInitialNavigation(), []);
  const demoNavAppliedRef = useRef(false);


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
    if (!demoNav || demoNavAppliedRef.current) return;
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
  }, [demoNav, navigationRef, syncSmoothnessScreen]);

  useEffect(() => {
    void bootstrap();
  }, [bootstrap]);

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

  const navigator = (
    <>
      <NavigationContainer
        ref={navigationRef}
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
          />
          <Stack.Screen
            name="SettingsSub"
            component={SettingsSubScreen}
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

  return navigator;
}
