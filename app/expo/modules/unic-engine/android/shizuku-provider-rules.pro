# ShizukuUriReader invokes this compatibility shim by name in the shell UserService.
-keep class rikka.hidden.compat.ActivityManagerApis {
    public static android.content.IContentProvider getContentProviderExternal(java.lang.String, int, android.os.IBinder, java.lang.String);
    public static void removeContentProviderExternal(java.lang.String, android.os.IBinder);
}

# HiddenApi compat links Android framework interfaces that are absent from the
# public android.jar. The API-level branches use only classes on that OS.
-dontwarn android.app.ActivityManagerNative
-dontwarn android.app.ActivityTaskManager$RootTaskInfo
-dontwarn android.app.ContentProviderHolder
-dontwarn android.app.IActivityManager$ContentProviderHolder
-dontwarn android.app.IActivityManager$Stub
-dontwarn android.app.IActivityManager
-dontwarn android.app.IApplicationThread
-dontwarn android.app.IProcessObserver
-dontwarn android.app.ITaskStackListener
-dontwarn android.app.IUidObserver
-dontwarn android.app.ProfilerInfo
-dontwarn android.content.IContentProvider
-dontwarn android.content.IIntentReceiver$Stub
-dontwarn android.content.IIntentReceiver
-dontwarn android.content.pm.ILauncherApps
-dontwarn android.content.pm.IPackageManager
-dontwarn android.hardware.display.IDisplayManager
-dontwarn android.os.IBatteryPropertiesRegistrar
-dontwarn android.os.IDeviceIdleController
-dontwarn android.os.IUserManager
-dontwarn android.os.ServiceManager
-dontwarn android.permission.IPermissionManager
-dontwarn android.view.IWindowManager
-dontwarn com.android.internal.app.IAppOpsService
