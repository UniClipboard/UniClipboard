package app.uniclipboard.engine

import android.content.Intent
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class BootRecoveryTest {
    @Test fun onlySystemRecoveryActionsReadPreferences() {
        for (action in listOf(null, Intent.ACTION_PACKAGE_ADDED, Intent.ACTION_MAIN)) {
            assertFalse(shouldRecoverSync(action, { error("unexpected read") }, { null }, { true }, { true }))
        }
    }

    @Test fun disabledInstallSkipsRecoveryChecks() {
        assertFalse(shouldRecoverSync(Intent.ACTION_BOOT_COMPLETED, { false },
            { error("unexpected read") }, { error("unexpected read") }, { error("unexpected check") }))
    }

    @Test fun bootAndUpdateRespectStopPauseAndNotificationSettings() {
        for (action in listOf(Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_MY_PACKAGE_REPLACED)) {
            fun eligible(reason: String? = null, shown: Boolean = true, granted: Boolean = true) =
                shouldRecoverSync(action, { true }, { reason }, { shown }, { granted })

            assertTrue(eligible())
            assertTrue(eligible(ServiceStopRecord.SYSTEM_RESTART))
            assertFalse(eligible(ServiceStopRecord.USER_STOP))
            assertFalse(eligible(ServiceStopRecord.USER_PAUSE))
            assertFalse(eligible(ServiceStopRecord.POLICY))
            assertFalse(eligible(shown = false))
            assertFalse(eligible(granted = false))
        }
    }
}
