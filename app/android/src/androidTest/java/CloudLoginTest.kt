package app.uniclipboard.engine

import android.net.Uri
import org.junit.Assert.*
import org.junit.Test

class CloudLoginTest {
    @Test fun onlyOneMatchingCallbackCanCompleteLogin() {
        val login = CloudLogin("Test", 0L)
        val url = login.authorization()
        assertEquals("https://cloud.uniclipboard.app/cli/authorize", url.buildUpon().clearQuery().build().toString())
        assertEquals("S256", url.getQueryParameter("code_challenge_method"))
        assertEquals(43, url.getQueryParameter("code_challenge")!!.length)
        assertNull(url.getQueryParameter("code_verifier"))
        val state = url.getQueryParameter("state")!!
        val query = "?state=$state&code=synthetic"
        val callback = CloudLogin.CALLBACK + query
        for (bad in listOf(CloudLogin.CALLBACK + "Extra" + query, callback + "&code=other",
            callback + "&state=$state", callback + "#fragment", callback + "&error=failed",
            callback.replace(state, "wrong"))) {
            assertNull(login.consume(Uri.parse(bad), 1L))
        }
        val uri = Uri.parse(callback)
        val grant = requireNotNull(login.consume(uri, 2L))
        assertEquals("synthetic", grant.getString("code"))
        assertEquals(43, grant.getString("code_verifier").length)
        assertNull(login.consume(uri, 3L))
    }

    @Test fun expiredAndReplacedAttemptsCannotResume() {
        val old = CloudLogin("Test", 0L)
        val current = CloudLogin("Test", 0L)
        val state = old.authorization().getQueryParameter("state")
        val callback = Uri.parse(CloudLogin.CALLBACK + "?state=$state&code=synthetic")
        assertNull(current.consume(callback, 1L))
        assertNull(old.consume(callback, CloudLogin.TIMEOUT))
    }
}
