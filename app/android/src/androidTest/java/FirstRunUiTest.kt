package app.uniclipboard.engine

import androidx.compose.foundation.layout.Column
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.material3.MaterialExpressiveTheme
import androidx.compose.ui.platform.LocalContext
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.*
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class FirstRunUiTest {
    @get:Rule val ui = createComposeRule()
    private fun text(id: Int) = ui.onNodeWithText(InstrumentationRegistry.getInstrumentation().targetContext.getString(id))

    @Test fun introReversesAndOnlyEndsOnExplicitAction() {
        var started = 0
        ui.setContent { MaterialTheme(colorScheme = darkColorScheme()) { GuideIntro { started++ } } }
        text(R.string.guide_slogan).assertIsDisplayed()
        ui.onRoot().performTouchInput { swipeLeft() }
        text(R.string.guide_flow_body).assertIsDisplayed()
        ui.onRoot().performTouchInput { swipeRight() }
        text(R.string.guide_slogan).assertIsDisplayed()
        ui.runOnIdle { assertEquals(0, started) }
        text(R.string.guide_skip).performClick()
        ui.runOnIdle { assertEquals(1, started) }
    }

    @Test fun nextAdvancesOnePageAndSetupRequiresAnotherTap() {
        var started = 0
        ui.setContent { MaterialTheme { GuideIntro { started++ } } }
        text(R.string.guide_next).performClick()
        text(R.string.guide_flow_body).assertIsDisplayed()
        text(R.string.guide_next).performClick()
        text(R.string.guide_share_body).assertIsDisplayed()
        ui.runOnIdle { assertEquals(0, started) }
        text(R.string.guide_setup).performClick()
        ui.runOnIdle { assertEquals(1, started) }
    }

    @Test fun nearbyRequiresExplicitSelectionAndDoesNotApprovePeers() {
        val peer = Observation("7319", "synthetic")
        val view = NearbyView("ready", "2846", listOf(peer))
        val actions = mutableListOf<HomeAction>()
        ui.setContent { MaterialTheme { Column { GuideRadar(view) { actions.add(it) } } } }
        text(R.string.guide_check).assertIsDisplayed()
        ui.runOnIdle { assertTrue(actions.isEmpty()) }
        ui.onNodeWithText(peer.label).performClick()
        ui.runOnIdle {
            val choice = actions.single() as NearbyChoice.Select
            assertSame(view, choice.view)
            assertSame(peer, choice.peer)
        }
    }

    @Test fun openingDiscoveryKeepsOneRadarAcrossTabSwitchAndFirstResult() {
        var section by mutableStateOf(SectionState(AppTab.Settings, SettingPage.Privacy))
        val actions = mutableListOf<HomeAction>()
        ui.setContent {
            FixtureTheme {
                GuidePairing(GuideStep.Nearby, section, true, { actions.add(it) }, {}) {}
            }
        }
        fun radarId(): Int {
            text(R.string.near_unavailable).assertDoesNotExist()
            text(R.string.guide_cross).assertIsDisplayed()
            return text(R.string.guide_searching).assertIsDisplayed().fetchSemanticsNode().id
        }
        val initial = radarId()
        ui.runOnIdle {
            assertTrue(actions.isEmpty())
            section = section.navigate(AppTab.Devices)
        }
        assertEquals(initial, radarId())
        ui.runOnIdle {
            assertEquals(listOf(PairingAction.Nearby), actions)
            section = section.copy(pairing = PairingPanel.Working)
        }
        assertEquals(initial, radarId())
        ui.runOnIdle { section = section.copy(pairing = NearbyView("ready", "2846")) }
        assertEquals(initial, radarId())
        ui.onNodeWithText("2846").assertIsDisplayed()
    }

    @Test fun crossNetworkShowsOnlyRequestsNeedingReview() {
        val trusted = DeviceRow("known", 1, "Already paired", "", true, false, "", "", emptyList())
        val pending = DeviceRow("new", 1, "Review me", "fixture", false, true, "", "",
            listOf(DevicePath("p", 1, "builtin.tailcat", false, false, false, pending = true)))
        val data = SectionData("1", "", "", "", listOf(trusted, pending), emptyList(), emptySet(),
            false, RoutePolicy(), false, 0, 0, emptyList(), 0, 0)
        val actions = mutableListOf<HomeAction>()
        ui.setContent {
            FixtureTheme {
                GuidePairing(GuideStep.Cross, SectionState(AppTab.Devices, data = data),
                    true, { actions.add(it) }, {}) {}
            }
        }
        ui.onNodeWithText(trusted.name).assertDoesNotExist()
        text(R.string.pair_scan).assertIsDisplayed()
        text(R.string.guide_code).assertIsDisplayed()
        text(R.string.pair_show).assertIsDisplayed()
        ui.onNodeWithText(pending.name).performScrollTo().performClick()
        ui.runOnIdle { assertEquals(listOf(SectionAction.Device(pending.id)), actions) }
    }

    @Test fun unavailableNearbyOffersCrossNetworkWithoutStartingPairing() {
        var step by mutableStateOf(GuideStep.Nearby)
        val actions = mutableListOf<HomeAction>()
        ui.setContent {
            MaterialTheme {
                GuidePairing(step, SectionState(tab = AppTab.Devices,
                    pairing = if (step == GuideStep.Nearby) NearbyView("unsupported") else null),
                    true, { actions.add(it) }, {}) { step = it }
            }
        }
        ui.runOnIdle { assertTrue(actions.isEmpty()) }
        text(R.string.near_unsupported).assertIsDisplayed()
        text(R.string.guide_cross).performClick()
        text(R.string.guide_code).assertIsDisplayed()
        ui.runOnIdle { assertEquals(listOf(PairingAction.Close), actions) }
        text(R.string.guide_code).performClick()
        ui.runOnIdle { assertTrue(actions.last() is PairingAction.Input) }
    }

    @OptIn(androidx.compose.material3.ExperimentalMaterial3ExpressiveApi::class)
    @Composable
    private fun FixtureTheme(content: @Composable () -> Unit) {
        MaterialExpressiveTheme(colorScheme = if (android.os.Build.VERSION.SDK_INT >= 31)
            dynamicLightColorScheme(LocalContext.current) else lightColorScheme(), content = content)
    }

    @Test fun deniedLocalAccessKeepsCrossNetworkAndSettingsAvailable() {
        var next: GuideStep? = null
        ui.setContent {
            FixtureTheme {
                GuidePairing(GuideStep.Nearby, SectionState(tab = AppTab.Devices, pairing = NearbyView("permission")),
                    true, {}, {}) { next = it }
            }
        }
        text(R.string.sec_open_settings).assertIsDisplayed()
        snapshot("blocked")
        text(R.string.guide_cross).performClick()
        ui.runOnIdle { assertEquals(GuideStep.Cross, next) }
    }

    @Test fun discoveryShowsThePeerAndRequiresSeparateApproval() {
        val peer = Observation("7319", "synthetic")
        val paths = listOf("engine:lan", "builtin.tailcat").map {
            DevicePath(it, 1, it, false, false, false, pending = true)
        }
        val device = DeviceRow("fixture", 1, "Mac", "A3F2   8B61   4C09   7D35",
            false, true, "", "", paths, lanReview = true)
        var panel by mutableStateOf(NearbyView("scanning", "2846"))
        val actions = mutableListOf<HomeAction>()
        ui.setContent {
            FixtureTheme {
                GuideDiscovery(panel, { actions.add(it) }, {}, {}, {})
            }
        }
        text(R.string.guide_searching).assertIsDisplayed()
        snapshot("search")
        ui.runOnIdle { panel = NearbyView("ready", "2846", listOf(peer)) }
        ui.onNodeWithText(peer.label).assertIsDisplayed()
        snapshot("found")
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        ui.onNodeWithText(context.getString(R.string.guide_connect, peer.label)).performClick()
        ui.runOnIdle {
            assertSame(peer, (actions.single() as NearbyChoice.Select).peer)
            panel = NearbyView("review", review = LanReview(device, "fixture", false))
        }
        ui.onNodeWithText(device.fingerprint).assertIsDisplayed()
        snapshot("verify")
        text(R.string.near_both).performClick()
        ui.runOnIdle {
            assertEquals(2, actions.size)
            val choice = actions.last() as NearbyChoice.Decide
            assertTrue(choice.allow && choice.both)
            panel = NearbyView("review", review = LanReview(device.copy(paths = paths.take(1)), "lan", false))
        }
        text(R.string.near_both).assertDoesNotExist()
        text(R.string.near_allow).assertIsDisplayed()
    }

    private fun snapshot(name: String) {
        if (InstrumentationRegistry.getArguments().getString("guideFixtures") != "true") return
        val bitmap = ui.onRoot().captureToImage().asAndroidBitmap()
        InstrumentationRegistry.getInstrumentation().targetContext.openFileOutput("fixture-$name.png", 0).use {
            bitmap.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
        }
    }
}
