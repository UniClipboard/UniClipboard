package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class AccessUpdateStateTest {
    @Test fun portsAreCanonical() {
        for (value in listOf("", "0", "01", "65536", "1.0", "+80", " 55", "١", "99999999999"))
            assertFalse(ExternalConfig.validPort(value))
        for (value in listOf("1", "8000", "65535")) assertTrue(ExternalConfig.validPort(value))
    }

    @Test fun leavingPageInvalidatesTokenAndDialogOwner() {
        val visible = ExternalPanel(ExternalConfig(true, "127.0.0.1", "8111", true, false), "fixture-token")
        val old = SectionState(AppTab.Settings, SettingPage.External, external = visible)
        assertFalse(old.toString().contains("fixture-token"))
        val next = old.back().navigate(AppTab.Settings, SettingPage.External)
        assertNull(next.external.token)
        assertNotSame(visible, next.external)
        assertNull(ExternalAction.Token(next.external, true).command())
        assertEquals("rotate", ExternalAction.Token(visible, true).command())
    }

    @Test fun updateRequiresAnIdleLoadedState() {
        val idle = UpdateState(loaded = true)
        assertTrue(UpdateState().busy)
        assertFalse(idle.busy)
        assertTrue(idle.copy(progress = 0f).busy)
        assertTrue(idle.copy(progress = 1f, dialog = false).busy)
        assertTrue(idle.copy(checking = true).busy)
    }
}
