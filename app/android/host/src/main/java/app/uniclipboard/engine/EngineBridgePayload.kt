package app.uniclipboard.engine

import android.content.Context
import android.os.Parcel
import android.os.ParcelFileDescriptor
import android.os.Parcelable
import java.io.Closeable
import java.io.File

/** Inline ordinary control traffic and transfer large JSON messages through an owned descriptor. */
internal class EngineBridgePayload private constructor(
  private val inline: String?,
  private val file: ParcelFileDescriptor?,
  val failure: Boolean,
) : Parcelable, Closeable {
  fun text(): String {
    inline?.let { return it }
    val descriptor = file ?: error("missing engine message")
    return ParcelFileDescriptor.AutoCloseInputStream(descriptor).bufferedReader().use { it.readText() }
  }

  override fun close() { file?.close() }

  override fun describeContents(): Int = file?.describeContents() ?: 0

  override fun writeToParcel(parcel: Parcel, flags: Int) {
    parcel.writeString(inline)
    // Pass write-return-value through so Binder closes the service's copy of a returned FD.
    parcel.writeTypedObject(file, flags)
    parcel.writeInt(if (failure) 1 else 0)
  }

  companion object {
    internal const val INLINE_CHARS = 24 * 1024

    @JvmField
    val CREATOR = object : Parcelable.Creator<EngineBridgePayload> {
      override fun createFromParcel(parcel: Parcel): EngineBridgePayload = EngineBridgePayload(
        parcel.readString(), parcel.readTypedObject(ParcelFileDescriptor.CREATOR), parcel.readInt() != 0,
      )

      override fun newArray(size: Int): Array<EngineBridgePayload?> = arrayOfNulls(size)
    }

    fun create(context: Context, text: String, failure: Boolean = false): EngineBridgePayload {
      if (text.length <= INLINE_CHARS) return EngineBridgePayload(text, null, failure)
      val file = File.createTempFile("engine-rpc-", null, context.cacheDir)
      try {
        file.writeText(text)
        val descriptor = ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
        return EngineBridgePayload(null, descriptor, failure)
      } finally {
        file.delete()
      }
    }
  }
}
