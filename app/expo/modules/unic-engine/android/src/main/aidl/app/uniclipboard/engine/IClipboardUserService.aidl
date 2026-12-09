package app.uniclipboard.engine;

import android.os.IBinder;
import android.os.ParcelFileDescriptor;

interface IClipboardUserService {
    void init(in IBinder callerToken);
    String getPrimaryClipStamp();
    String getPrimaryClipJson();
    @nullable String getPrimaryClipVersion();
    String copyPrimaryClipToFile(in ParcelFileDescriptor destination, String expectedVersion);
    @nullable String setPrimaryClipText(String text, @nullable String expectedVersion);
    @nullable String setPrimaryClipUri(String uriString, String mimeType, @nullable String expectedVersion);
    boolean resolveBackgroundClipboardRestriction();
    void destroy();
}
