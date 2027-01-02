package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class SectionStateTest {
    @Test fun reportBackDiscardsTheSnapshotAndStaleCommands() {
        val page = SectionState().navigate(AppTab.Settings, SettingPage.Diagnostics)
        val panel = ReportPanel(preview = ReportSummary(12, 1024, false))
        val upload = ReportAction.Command(panel, ReportOperation.Upload)
        assertTrue(panel.allows(upload))
        assertFalse(panel.copy().allows(upload))
        val busy = panel.copy(busy = true)
        assertFalse(busy.allows(ReportAction.Command(busy, ReportOperation.Upload)))
        assertEquals(page, page.copy(reports = busy).back())
        assertNull(page.copy(reports = panel).navigate(AppTab.Devices).reports)
        val empty = ReportPanel()
        assertFalse(empty.allows(ReportAction.Command(empty, ReportOperation.Upload)))
    }

    @Test fun reportIdExpiresAndCannotBeCopiedDuringWithdrawal() {
        val live = ReportReceipt("demo", 10, 50, false, false)
        assertTrue(live.canCopy(49))
        assertFalse(live.canCopy(50))
        val removing = ReportReceipt("demo", 10, 50, true, false)
        assertFalse(removing.canCopy(20))
        val panel = ReportPanel(listOf(removing), 0)
        assertFalse(panel.allows(ReportAction.Command(panel, ReportOperation.Copy)))
        assertTrue(panel.allows(ReportAction.Command(panel, ReportOperation.Delete)))
    }

    @Test fun everySettingsPageReturnsToHubThenClipboard() {
        val root = SectionState().navigate(AppTab.Settings)
        for (page in SettingPage.entries) {
            val detail = root.navigate(AppTab.Settings, page)
            assertFalse(detail.atRoot)
            assertEquals(root, detail.back())
            assertEquals(AppTab.Home, detail.back().back().tab)
        }
    }

    @Test fun deviceDetailsCannotLeakIntoSettings() {
        val device = SectionState().navigate(AppTab.Devices, device = "fixture")
        assertEquals(AppTab.Devices, device.back().tab)
        assertNull(device.back().selectedDevice)
        assertTrue(device.navigate(AppTab.Settings).atRoot)
    }

    @Test fun transportRequiresAtLeastOneChannelWhenEnabled() {
        val empty = RoutePolicy(false, emptySet())
        assertEquals(Channel.entries.toSet(), empty.enable(true).channels)
        for (channel in Channel.entries) {
            val last = RoutePolicy(true, setOf(channel))
            assertEquals(last, last.toggle(channel))
            assertEquals(last.channels, last.enable(false).channels)
        }
    }

    @Test fun pendingBindingsAreNeverShownAsOnline() {
        val path = DevicePath("fixture", 1, "test", false, "connected", true)
        val pending = DeviceRow("fixture", 1, "", "", false, true, "", "", listOf(path))
        assertFalse(pending.online)
        assertFalse(pending.copy(trusted = true).online)
        assertTrue(pending.copy(trusted = true, paths = listOf(path.copy(authorized = true))).online)
    }

    @Test fun deviceBadgeUsesOnlyAuthorizedAndEnabledPaths() {
        val active = DevicePath("fixture", 1, "test", true, "connected", true)
        val peer = DeviceRow("fixture", 1, "", "", true, false, "", "", listOf(active))
        assertEquals(PeerStatus.Pending, peer.copy(pending = true).displayStatus)
        assertEquals(PeerStatus.NoPath, peer.copy(paths = emptyList()).displayStatus)
        assertEquals(PeerStatus.Paused, peer.copy(paths = listOf(active.copy(allowed = false))).displayStatus)
        for ((value, expected) in listOf("connected" to PeerStatus.Online, "connecting" to PeerStatus.Connecting,
            "" to PeerStatus.Unknown, "disconnected" to PeerStatus.Offline)) {
            val paths = listOf(active.copy(enabled = false), active.copy(connection = value))
            assertEquals(expected, peer.copy(paths = paths).displayStatus)
            assertEquals(expected, peer.copy(paths = paths.reversed()).displayStatus)
        }
    }

    @Test fun temporaryLabelsAndUnrelatedQrCodesCannotJoin() {
        assertNull(pairingInput("1234"))
        assertNull(pairingInput("https://example.invalid"))
        assertNull(pairingInput("unic-pair:"))
        assertEquals("123-456", pairingInput(" 123 456 "))
        assertEquals("unic-pair:test", pairingInput("unic-pair:test"))
    }

    @Test fun normalApprovalRequiresOneDisplayedPendingCrossNetworkPath() {
        val path = DevicePath("path", 1, "builtin.tailcat", false, "", false, pending = true)
        val row = DeviceRow("test", 2, "Device", "fingerprint", false, true, "", "", listOf(path))
        assertTrue(row.canReviewCode)
        assertFalse(row.copy(lanReview = true).canReviewCode)
        assertFalse(row.copy(fingerprint = "").canReviewCode)
        assertFalse(row.copy(paths = emptyList()).canReviewCode)
        assertFalse(row.copy(paths = listOf(path.copy(pending = false))).canReviewCode)
        assertFalse(row.copy(paths = listOf(path, path.copy(backend = "engine:lan"))).canReviewCode)
        assertFalse(row.copy(paths = listOf(path.copy(backend = "unknown"))).canReviewCode)
    }
}
