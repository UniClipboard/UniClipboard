package app.uniclipboard.engine

import android.content.Context
import android.content.Intent
import android.content.res.Configuration
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.*
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.unit.sp
import androidx.lifecycle.ViewModelProvider
import androidx.compose.runtime.DisposableEffect
import androidx.core.view.WindowCompat
import androidx.core.os.ConfigurationCompat
import androidx.core.os.LocaleListCompat

class HomeActivity : ComponentActivity() {
    private val model by lazy { ViewModelProvider(this)[HomeViewModel::class.java] }

    override fun attachBaseContext(base: Context) {
        val tag = if (Build.VERSION.SDK_INT < 33)
            base.getSharedPreferences("home-layout", 0).getString("language", "").orEmpty() else ""
        super.attachBaseContext(if (tag.isBlank()) base else base.createConfigurationContext(
            Configuration(base.resources.configuration).apply {
                ConfigurationCompat.setLocales(this, LocaleListCompat.forLanguageTags(tag))
            }
        ))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null && intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY == 0) {
            receiveShare(intent)
        }
        enableEdgeToEdge()
        setContent {
            val dark = when (model.theme) {
                ThemeChoice.System -> isSystemInDarkTheme()
                ThemeChoice.Dark -> true
                ThemeChoice.Light -> false
            }
            DisposableEffect(dark) {
                WindowCompat.getInsetsController(window, window.decorView).apply {
                    isAppearanceLightStatusBars = !dark
                    isAppearanceLightNavigationBars = !dark
                }
                onDispose {}
            }
            val colors = when {
                Build.VERSION.SDK_INT >= 31 && dark -> dynamicDarkColorScheme(this)
                Build.VERSION.SDK_INT >= 31 -> dynamicLightColorScheme(this)
                dark -> darkColorScheme()
                else -> lightColorScheme()
            }
            MaterialTheme(colorScheme = colors, motionScheme = motion) {
                ProvideTextStyle(TextStyle(fontSize = 16.sp, letterSpacing = 0.sp)) {
                    HomeRoute(model)
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        if (!BuildConfig.LAB && intent.action == Intent.ACTION_VIEW) {
            intent.data?.let(model::cloudCallback)
        } else receiveShare(intent)
    }

    private fun receiveShare(incoming: Intent) {
        if (BuildConfig.LAB || !isShareIntent(incoming)) return
        // Never replay a consumed launch intent after a theme or configuration change.
        setIntent(Intent(Intent.ACTION_MAIN))
        model.receiveShare(incoming)
    }

    override fun onStart() {
        super.onStart()
        model.start()
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        model.focusChanged(hasFocus)
    }

    override fun onStop() {
        if (!isChangingConfigurations) model.stop()
        super.onStop()
    }
}
