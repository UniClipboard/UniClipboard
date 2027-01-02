package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class FirstRunTest {
    @Test fun distributionGatesTheConsentPage() {
        assertEquals(GuideStep.Nearby, firstSetupStep("fdroid"))
        for (channel in listOf("play", "direct", "dev"))
            assertEquals(GuideStep.Privacy, firstSetupStep(channel))
    }

    @Test fun consentRequiresThisSaveAndAFreshMatchingRead() {
        for (value in listOf(false, true)) {
            val choice = SettingChange.Telemetry(value)
            val data = SectionData("1", "", "", "", emptyList(), emptyList(), emptySet(), false,
                RoutePolicy(), false, 0, 0, emptyList(), 0, 0, telemetry = TelemetryChoice(value, false))
            val page = SectionState(tab = AppTab.Settings, page = SettingPage.Privacy, data = data, savedTelemetry = choice)
            assertTrue(page.confirmed(choice))
            assertFalse(page.confirmed(choice.copy()))
            assertFalse(page.copy(saving = true).confirmed(choice))
            assertFalse(page.copy(loading = true).confirmed(choice))
            assertFalse(page.copy(failed = true).confirmed(choice))
            assertFalse(page.copy(data = data.copy(telemetry = TelemetryChoice(!value, false))).confirmed(choice))
            assertFalse(page.navigate(AppTab.Devices).confirmed(choice))
        }
    }
}
