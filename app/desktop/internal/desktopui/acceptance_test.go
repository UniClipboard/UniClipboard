package desktopui

import (
	"os"
	"testing"
)

// TestDesktopAcceptance is called only by the canonical Desktop runner.
func TestDesktopAcceptance(t *testing.T) {
	if os.Getenv("UNIC_DESKTOP_E2E") != "1" {
		t.Skip("run make desktop-e2e")
	}
	t.Run("boardui-production-migration", scenarioBoardUIProductionMigration)
	t.Run("i18n", scenarioI18n)
	t.Run("window-chrome", scenarioWindowChrome)
	t.Run("tray-icon-settings", scenarioTrayIconSettings)
	t.Run("boardui-surfaces", scenarioBoardUISurfaces)
	t.Run("interaction-motion", scenarioInteractionMotion)
	t.Run("data-binding", scenarioDesktopLiveData)
	t.Run("nearby-pairing", scenarioNearbyPairing)
	t.Run("boardui-menus", scenarioBoardUIMenus)
	t.Run("history-delete-selection", scenarioHistoryDeleteSelection)
	t.Run("unified-scrollbars", scenarioUnifiedScrollbars)
	t.Run("search-badge-delete", scenarioSearchBadgeDelete)
	t.Run("search-disclosure", scenarioSearchDisclosure)
	t.Run("search-disclosure-reduced-motion", scenarioSearchDisclosureReducedMotion)
	t.Run("search-contract", scenarioHistorySearchProcess)
	t.Run("incremental-browsing", scenarioIncrementalBrowsing)
	t.Run("event-wakeup", scenarioEventWakeup)
	t.Run("image-previews", scenarioImagePreviews)
	t.Run("history-link-preview", scenarioHistoryLinkPreview)
	t.Run("history-smart-previews", scenarioHistorySmartPreviews)
	t.Run("send-device-menu", scenarioSendDeviceMenu)
	t.Run("history-delivery-status", scenarioHistoryDeliveryStatus)
	t.Run("sheet-exit-stability", scenarioSheetExitStability)
	t.Run("sheet-motion", scenarioSheetMotion)
	t.Run("sidebar-collapse", scenarioSidebarCollapse)
	t.Run("sidebar-navigation", scenarioSidebarNavigation)
	t.Run("tag-fixed-columns", scenarioTagFixedColumns)
	t.Run("tag-editor", scenarioTagEditor)
	t.Run("tag-manager", scenarioTagManager)
	t.Run("tag-manager-platforms", scenarioTagManagerPlatforms)
	t.Run("token-search", scenarioTokenSearch)
	t.Run("toolbar-alignment", scenarioToolbarAlignment)
	t.Run("source-application", scenarioSourceApplication)
	t.Run("plugin-workspace", scenarioPluginWorkspace)
	t.Run("shared-plugin-icons", scenarioSharedPluginIcons)
	t.Run("settings-diagnostics", scenarioSettingsDiagnostics)
	t.Run("audit-management", scenarioAuditManagement)
	t.Run("settings-storage", scenarioSettingsStorageProcess)
	t.Run("settings-appearance", scenarioSettingsAppearance)
	t.Run("settings-external-api", scenarioSettingsExternalAPI)
	t.Run("settings-cloud-relay", scenarioSettingsCloudRelay)
	t.Run("settings-backup", scenarioSettingsBackup)
	t.Run("settings-shortcuts", scenarioSettingsShortcuts)
	t.Run("settings-notification-refresh", scenarioSettingsNotificationRefresh)
	t.Run("wetype-pairing", scenarioWeTypePairing)
	t.Run("peer-device-info", scenarioPeerDeviceInfo)
}
