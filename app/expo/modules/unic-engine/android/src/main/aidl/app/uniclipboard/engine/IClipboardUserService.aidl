package app.uniclipboard.engine;

import android.os.IBinder;
import android.os.ParcelFileDescriptor;

interface IClipboardUserService {
    void init(in IBinder callerToken);
    String getPrimaryClipStamp();
    String getPrimaryClipJson();
    @nullable String getPrimaryClipVersion();
    boolean copyPrimaryClipToFile(in ParcelFileDescriptor destination);
    @nullable String setPrimaryClipText(String text, @nullable String expectedVersion);
    boolean resolveBackgroundClipboardRestriction();
    void destroy();
}
