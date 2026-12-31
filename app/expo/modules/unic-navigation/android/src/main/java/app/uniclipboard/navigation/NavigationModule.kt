package app.uniclipboard.navigation

import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.platform.LocalDensity
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import expo.modules.ui.ModifierRegistry

private const val SCROLL = "unicNavigationScroll"

// Expo UI 57's LazyColumn does not expose its scroll state. Observe the
// distances it actually consumes, including flings, without taking any input.
class NavigationModule : Module() {
  override fun definition() = ModuleDefinition {
    Name("UnicNavigation")
    OnCreate {
      ModifierRegistry.register(SCROLL) { _, _, _, dispatch ->
        val send = rememberUpdatedState(dispatch)
        val density = LocalDensity.current.density
        val observer = remember(density) {
          object : NestedScrollConnection {
            private var offset = 0f

            override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset {
              val next = if (available.y > 0f) 0f else (offset - consumed.y / density).coerceAtLeast(0f)
              if (offset != next) {
                offset = next
                send.value(SCROLL, mapOf("y" to offset))
              }
              return Offset.Zero
            }
          }
        }
        Modifier.nestedScroll(observer)
      }
    }
    OnDestroy { ModifierRegistry.unregister(SCROLL) }
  }
}
