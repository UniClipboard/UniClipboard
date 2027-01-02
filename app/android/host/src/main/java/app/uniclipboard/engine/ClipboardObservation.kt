package app.uniclipboard.engine

internal class ClipboardObservation {
  @Volatile var generation = 0L
    private set
  @Volatile var resumeAt = 0L
    private set
  var epoch = ""
    private set
  var sequence = 0L
    private set
  var uncertain = false
    private set

  private var pausedSending = false

  fun reset(backgroundSending: Boolean = false) {
    pausedSending = backgroundSending
    epoch = ""
    sequence = 0L
    uncertain = false
    resumeAt = 0L
    generation++
  }

  fun resume(now: Long) {
    resumeAt = if (pausedSending) now else 0L
    pausedSending = false
    generation++
  }

  fun baselineOnly(copiedAt: Long): Boolean = resumeAt != 0L && copiedAt <= resumeAt

  inline fun prepareApply(automatic: Boolean, suspended: Boolean, recover: () -> Unit): Boolean {
    if (automatic && suspended) return false
    if (uncertain) recover()
    return true
  }

  fun baseline(newEpoch: String, submit: () -> Unit) {
    try {
      submit()
    } catch (error: Exception) {
      uncertain = true
      throw error
    }
    epoch = newEpoch
    sequence = 1L
    resumeAt = 0L
    uncertain = false
  }

  fun <Result> advance(submit: (Long) -> Result): Result {
    check(!uncertain && epoch.isNotEmpty())
    val next = sequence + 1L
    try {
      val result = submit(next)
      sequence = next
      return result
    } catch (error: Exception) {
      uncertain = true
      throw error
    }
  }
}
