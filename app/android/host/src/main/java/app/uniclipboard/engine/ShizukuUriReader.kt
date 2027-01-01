package app.uniclipboard.engine

import android.content.AttributionSource
import android.content.res.AssetFileDescriptor
import android.net.Uri
import android.os.Build
import android.os.IBinder
import android.os.ParcelFileDescriptor
import android.os.Process
import java.io.FileOutputStream
import java.lang.reflect.InvocationTargetException

/** Opens only the selected clipboard URI in the shell UserService process. */
internal object ShizukuUriReader {
  private const val SHELL_PACKAGE = "com.android.shell"
  private const val SHELL_UID = 2000
  private const val MAX_IMAGE_BYTES = 128L shl 20

  /** Resolves the MIME of a URI taken from the current clipboard item. */
  fun mimeType(uri: Uri): String? {
    if (Process.myUid() != SHELL_UID || uri.scheme != "content") return null
    val encodedAuthority = uri.authority ?: return null
    val providerUser = encodedAuthority.substringBefore('@').toIntOrNull()
      ?: Process.myUid() / 100000
    val authority = encodedAuthority.substringAfter('@')
    if (authority.isEmpty()) return null
    val providerUri = if (authority == encodedAuthority) uri
      else uri.buildUpon().encodedAuthority(authority).build()

    val compat = try { Class.forName("rikka.hidden.compat.ActivityManagerApis") }
      catch (_: Exception) { return null }
      catch (_: LinkageError) { return null }
    val getProvider = try {
      compat.getMethod("getContentProviderExternal", String::class.java, Int::class.javaPrimitiveType,
        IBinder::class.java, String::class.java)
    } catch (_: Exception) { return null }
      catch (_: LinkageError) { return null }
    val releaseProvider = try {
      compat.getMethod("removeContentProviderExternal", String::class.java, IBinder::class.java)
    } catch (_: Exception) { return null }
      catch (_: LinkageError) { return null }
    val provider = try { getProvider.invoke(null, authority, providerUser, null, authority) ?: return null }
      catch (_: Exception) { return null }
      catch (_: LinkageError) { return null }
    try {
      val providerInterface = Class.forName("android.content.IContentProvider")
      val method = providerInterface.methods
        .filter { it.name == "getType" && it.parameterTypes.lastOrNull() == Uri::class.java }
        .maxByOrNull { it.parameterCount } ?: return null
      val result = when (method.parameterCount) {
        2 -> {
          if (Build.VERSION.SDK_INT < 31) return null
          val source = AttributionSource.Builder(SHELL_UID).setPackageName(SHELL_PACKAGE).build()
          method.invoke(provider, source, providerUri)
        }
        1 -> method.invoke(provider, providerUri)
        else -> null
      }
      return (result as? String)?.takeIf { it.isNotEmpty() }
    } catch (_: Exception) {
      return null
    } catch (_: LinkageError) {
      return null
    } finally {
      try { releaseProvider.invoke(null, authority, null) } catch (_: Exception) {
      } catch (_: LinkageError) {
      }
    }
  }

  fun copy(uri: Uri, destination: ParcelFileDescriptor): String {
    if (Process.myUid() != SHELL_UID || uri.scheme != "content") return "unsupported"
    val encodedAuthority = uri.authority ?: return "unsupported"
    val providerUser = encodedAuthority.substringBefore('@').toIntOrNull()
      ?: Process.myUid() / 100000
    val authority = encodedAuthority.substringAfter('@')
    if (authority.isEmpty()) return "unsupported"
    val providerUri = if (authority == encodedAuthority) uri
      else uri.buildUpon().encodedAuthority(authority).build()

    val compat = try {
      Class.forName("rikka.hidden.compat.ActivityManagerApis")
    } catch (_: Exception) {
      return "unsupported"
    } catch (_: LinkageError) {
      return "unsupported"
    }
    val getProvider = try {
      compat.getMethod("getContentProviderExternal", String::class.java, Int::class.javaPrimitiveType,
        IBinder::class.java, String::class.java)
    } catch (_: Exception) {
      return "unsupported"
    } catch (_: LinkageError) {
      return "unsupported"
    }
    val releaseProvider = try {
      compat.getMethod("removeContentProviderExternal", String::class.java, IBinder::class.java)
    } catch (_: Exception) {
      return "unsupported"
    } catch (_: LinkageError) {
      return "unsupported"
    }
    val provider = try {
      getProvider.invoke(null, authority, providerUser, null, authority) ?: return "unavailable"
    } catch (error: InvocationTargetException) {
      return status(error.targetException)
    } catch (_: Exception) {
      return "unavailable"
    } catch (_: LinkageError) {
      return "unsupported"
    }
    try {
      val providerInterface = Class.forName("android.content.IContentProvider")
      val cancellation = Class.forName("android.os.ICancellationSignal")
      val descriptor = when {
        Build.VERSION.SDK_INT >= 31 -> {
          val source = AttributionSource.Builder(SHELL_UID).setPackageName(SHELL_PACKAGE).build()
          val method = providerInterface.getMethod("openAssetFile", AttributionSource::class.java,
            Uri::class.java, String::class.java, cancellation)
          method.invoke(provider, source, providerUri, "r", null)
        }
        Build.VERSION.SDK_INT == 30 -> {
          val method = providerInterface.getMethod("openAssetFile", String::class.java,
            String::class.java, Uri::class.java, String::class.java, cancellation)
          method.invoke(provider, SHELL_PACKAGE, null, providerUri, "r", null)
        }
        else -> {
          // Android 10 has no calling attribution tag.
          val method = providerInterface.getMethod("openAssetFile", String::class.java,
            Uri::class.java, String::class.java, cancellation)
          method.invoke(provider, SHELL_PACKAGE, providerUri, "r", null)
        }
      } as? AssetFileDescriptor ?: return "unavailable"
      descriptor.use { asset ->
        if (asset.length > MAX_IMAGE_BYTES) return "limit_exceeded"
        asset.createInputStream().use { input ->
          FileOutputStream(destination.fileDescriptor).use { output ->
            val buffer = ByteArray(64 * 1024)
            var copied = 0L
            while (true) {
              val count = input.read(buffer)
              if (count < 0) break
              if (count == 0) return "source_changed"
              if (copied + count > MAX_IMAGE_BYTES) return "limit_exceeded"
              output.write(buffer, 0, count)
              copied += count
            }
            if (copied == 0L || asset.length >= 0 && copied != asset.length) return "source_changed"
          }
        }
      }
      return "ok"
    } catch (error: InvocationTargetException) {
      return status(error.targetException)
    } catch (error: Exception) {
      return status(error)
    } catch (_: LinkageError) {
      return "unsupported"
    } finally {
      try { releaseProvider.invoke(null, authority, null) } catch (_: Exception) {
      } catch (_: LinkageError) {
      }
    }
  }

  private fun status(error: Throwable): String = when (error) {
    is SecurityException -> "permission_denied"
    is NoSuchMethodException, is ClassNotFoundException -> "unsupported"
    else -> "unavailable"
  }
}
