package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class SectionStateTest {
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
        val path = DevicePath("fixture", 1, "test", false, true, true)
        val pending = DeviceRow("fixture", 1, "", "", false, true, "", "", listOf(path))
        assertFalse(pending.online)
        assertFalse(pending.copy(trusted = true).online)
        assertTrue(pending.copy(trusted = true, paths = listOf(path.copy(authorized = true))).online)
    }

    @Test fun temporaryLabelsAndUnrelatedQrCodesCannotJoin() {
        assertNull(pairingInput("1234"))
        assertNull(pairingInput("https://example.invalid"))
        assertNull(pairingInput("unic-pair:"))
        assertEquals("123-456", pairingInput(" 123 456 "))
        assertEquals("unic-pair:test", pairingInput("unic-pair:test"))
    }

    @Test fun normalApprovalRequiresOneDisplayedPendingCrossNetworkPath() {
        val path = DevicePath("path", 1, "builtin.tailcat", false, false, false, pending = true)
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
