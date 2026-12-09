import { useEffect, useState } from "react";
import { ActivityIndicator, Alert, ScrollView, StyleSheet, Text, View } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import { useTranslation } from "react-i18next";
import { AppButton } from "@/components/ui/AppButton";
import { AppColumn } from "@/components/ui/AppColumn";
import { AppHost } from "@/components/ui/AppHost";
import { isRootModeRecoveryState, unicEngineNative } from "@/engine/nativeModule";
import { useEngineStore } from "@/engine/store";
import { useTheme } from "@/hooks/useTheme";
import { MATERIAL_SEED_COLOR } from "@/theme/colors";

export function RootModeRecoveryScreen() {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const bootstrap = useEngineStore((s) => s.bootstrap);
  const status = useEngineStore((s) => s.rootModeRecoveryState);
  const showRecovery = useEngineStore((s) => s.showRootModeRecovery);
  const [requesting, setRequesting] = useState(false);

  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const refresh = async () => {
      try {
        const next = await unicEngineNative.getRootModeProbeState();
        if (!active) return;
        if (isRootModeRecoveryState(next)) {
          if (next !== useEngineStore.getState().rootModeRecoveryState) showRecovery(next);
        } else {
          await bootstrap();
        }
      } finally {
        if (active) timer = setTimeout(() => void refresh().catch(() => {}), 1_000);
      }
    };
    timer = setTimeout(() => void refresh().catch(() => {}), 1_000);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [bootstrap, showRecovery]);

  const request = (enable: boolean) => {
    setRequesting(true);
    void unicEngineNative.requestRootModeProbe(enable)
      .then(() => showRecovery("pending"))
      .catch(() => Alert.alert(t("settingsBackground:rootProbe.requestFailed")))
      .finally(() => setRequesting(false));
  };

  if (!status) return null;

  return (
    <SafeAreaView
      testID="root-mode-recovery"
      style={[styles.container, { backgroundColor: theme.colors.background }]}
    >
      <ScrollView contentContainerStyle={styles.scrollContent}>
        <View style={styles.content}>
          {status === "pending" || status === "recovering" ? (
            <ActivityIndicator size="large" color={theme.colors.accent} />
          ) : null}
          <Text
            accessibilityRole="header"
            style={[styles.title, { color: theme.colors.textPrimary }]}
          >
            {t("settingsBackground:rootProbe.title")}
          </Text>
          <Text
            testID="root-mode-recovery-status"
            accessibilityLiveRegion="polite"
            style={[styles.status, { color: theme.colors.textSecondary }]}
          >
            {t(`settingsBackground:rootProbe.state.${status}`)}
          </Text>
          {status === "unavailable" || status === "blocked" ? (
            <AppHost
              matchContents={{ vertical: true }}
              colorScheme={theme.isDark ? "dark" : "light"}
              seedColor={MATERIAL_SEED_COLOR}
            >
              <AppColumn fullWidth spacing={12}>
                {status === "unavailable" ? (
                  <AppButton
                    testID="root-mode-retry"
                    title={t("common:action.retry")}
                    disabled={requesting}
                    fullWidth
                    onPress={() => request(true)}
                  />
                ) : null}
                <AppButton
                  testID="root-mode-switch-to-app"
                  title={t("settingsBackground:rootProbe.switchBack")}
                  disabled={requesting}
                  fullWidth
                  variant={status === "blocked" ? "filled" : "outlined"}
                  onPress={() => request(false)}
                />
              </AppColumn>
            </AppHost>
          ) : null}
        </View>
      </ScrollView>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  container: { flex: 1 },
  scrollContent: { flexGrow: 1, padding: 24, justifyContent: "center" },
  content: { width: "100%", maxWidth: 400, alignSelf: "center", gap: 16 },
  title: { textAlign: "center", fontSize: 24, fontWeight: "600" },
  status: { textAlign: "center", fontSize: 16 },
});
