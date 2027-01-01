package app.uniclipboard.engine

import android.content.Context
import mobile.Mobile
import mobile.SupportReports
import java.util.UUID

internal class AndroidSupportReports {
  private class Session(val reports: SupportReports) {
    val id = UUID.randomUUID().toString()
    val token = Mobile.newCancelToken()
  }

  private var active: Session? = null

  @Synchronized
  fun open(context: Context, logs: String): String {
    close()
    val reports = Mobile.newSupportReports(
      logs, context.noBackupFilesDir.absolutePath, BuildConfig.VERSION_NAME, BuildConfig.VERSION_CODE.toString()
    )
    return Session(checkNotNull(reports)).also { active = it }.id
  }

  @Synchronized
  fun close(id: String? = null) {
    val session = active ?: return
    if (id != null && id != session.id) return
    active = null
    session.token.cancel()
  }

  fun run(id: String, action: String, index: Long): String = synchronized(journal) {
    val session = synchronized(this) { checkNotNull(active?.takeIf { it.id == id }) }
    when (action) {
      "history" -> session.reports.history()
      "prepare" -> session.reports.prepare(session.token, UnicEngineHost.engine)
      "upload", "check", "retry", "delete" -> session.reports.update(session.token, action, index)
      else -> error("invalid report action")
    }
  }

  private companion object {
    val journal = Any()
  }
}
