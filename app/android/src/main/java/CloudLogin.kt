package app.uniclipboard.engine

import android.net.Uri
import android.os.SystemClock
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Base64
import org.json.JSONObject

// In-process only. Neither the verifier nor the temporary grant belongs in saved state or logs.
internal class CloudLogin(private val name: String, private val started: Long = SystemClock.elapsedRealtime()) {
    private val verifier = random(32)
    private val state = random(24)
    private var used = false

    fun remaining() = (TIMEOUT - (SystemClock.elapsedRealtime() - started)).coerceAtLeast(0)

    fun authorization(): Uri = Uri.Builder().scheme("https").authority("cloud.uniclipboard.app")
        .path("/cli/authorize")
        .appendQueryParameter("redirect_uri", CALLBACK)
        .appendQueryParameter("state", state)
        .appendQueryParameter("code_challenge",
            encode(MessageDigest.getInstance("SHA-256").digest(verifier.toByteArray(Charsets.US_ASCII))))
        .appendQueryParameter("code_challenge_method", "S256")
        .appendQueryParameter("device_name", name)
        .build()

    fun consume(uri: Uri, now: Long = SystemClock.elapsedRealtime()): JSONObject? {
        if (used || now - started !in 0 until TIMEOUT || !uri.isHierarchical ||
            uri.toString().length > 8192 || uri.fragment != null ||
            uri.buildUpon().clearQuery().build().toString() != CALLBACK ||
            uri.getQueryParameters("state").singleOrNull() != state ||
            uri.getQueryParameters("error").isNotEmpty()) return null
        val code = uri.getQueryParameters("code").singleOrNull()?.takeIf { it.isNotBlank() } ?: return null
        used = true
        return JSONObject().put("code", code).put("code_verifier", verifier)
            .put("redirect_uri", CALLBACK).put("device_name", name)
    }

    companion object {
        const val CALLBACK = BuildConfig.CLOUD_SCHEME + "://auth/callback"
        const val TIMEOUT = 300_000L
        private fun encode(bytes: ByteArray) = Base64.getUrlEncoder().withoutPadding().encodeToString(bytes)
        private fun random(size: Int) = encode(ByteArray(size).also(SecureRandom()::nextBytes))
    }
}
