#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#import <ServiceManagement/ServiceManagement.h>
#import <UserNotifications/UserNotifications.h>
#import <pthread.h>
#import "bridge.h"
#import "_cgo_export.h"

static NSStatusItem *tray;
static NSMenu *menu;
static CFRunLoopSourceRef pending;
static pthread_mutex_t pendingLock = PTHREAD_MUTEX_INITIALIZER;
static EventHandlerRef hotkeyHandler;
static UNUserNotificationCenter *notificationCenter;

@interface UnicHelperDelegate : NSObject <NSApplicationDelegate, UNUserNotificationCenterDelegate>
@end
static UnicHelperDelegate *delegate;

@implementation UnicHelperDelegate
- (void)applicationDidFinishLaunching:(NSNotification *)event {
    (void)event;
    goResidentReady();
}
- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)visible {
    (void)sender; (void)visible;
    goResidentReopen();
    return YES;
}
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    (void)sender;
    goResidentQuit();
    return NSTerminateCancel;
}
- (void)trayClicked:(NSStatusBarButton *)sender {
    (void)sender;
    NSEvent *event = NSApp.currentEvent;
    goResidentClick(event.type == NSEventTypeRightMouseUp || (event.modifierFlags & NSEventModifierFlagControl) != 0);
}
- (void)menuClicked:(NSMenuItem *)sender {
    goResidentMenu((int)sender.tag);
}
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
       willPresentNotification:(UNNotification *)notification
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))completion {
    (void)center; (void)notification;
    completion(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList | UNNotificationPresentationOptionSound);
}
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
didReceiveNotificationResponse:(UNNotificationResponse *)response
         withCompletionHandler:(void (^)(void))completion {
    (void)center;
    if ([response.actionIdentifier isEqualToString:UNNotificationDefaultActionIdentifier]) {
        goResidentNotification((char *)response.notification.request.identifier.UTF8String);
    }
    completion();
}
@end

static void runPending(void *info) {
    (void)info;
    @autoreleasepool {
        goResidentDispatch();
    }
}

int unic_run(void) {
    @autoreleasepool {
        NSApplication *app = NSApplication.sharedApplication;
        // LSUIElement may already set the policy before a direct child launch.
        // Request the same accessory policy as the standard Desktop Helper.
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        delegate = [UnicHelperDelegate new];
        app.delegate = delegate;
        CFRunLoopSourceContext context = {0};
        context.perform = runPending;
        pthread_mutex_lock(&pendingLock);
        pending = CFRunLoopSourceCreate(NULL, 0, &context);
        pthread_mutex_unlock(&pendingLock);
        if (!pending) return 2;
        CFRunLoopAddSource(CFRunLoopGetMain(), pending, kCFRunLoopCommonModes);

        [app run];
        unic_tray_destroy();
        if (hotkeyHandler) RemoveEventHandler(hotkeyHandler);
        hotkeyHandler = NULL;
        notificationCenter.delegate = nil;
        notificationCenter = nil;
        app.delegate = nil;
        delegate = nil;
        pthread_mutex_lock(&pendingLock);
        CFRunLoopSourceInvalidate(pending);
        CFRelease(pending);
        pending = NULL;
        pthread_mutex_unlock(&pendingLock);
        return 0;
    }
}

bool unic_main_thread(void) { return pthread_main_np(); }

void unic_signal(void) {
    pthread_mutex_lock(&pendingLock);
    if (pending) {
        CFRunLoopSourceSignal(pending);
        CFRunLoopWakeUp(CFRunLoopGetMain());
    }
    pthread_mutex_unlock(&pendingLock);
}

void unic_stop(void) {
    [menu cancelTracking];
    [NSApp stop:nil];
    NSEvent *wake = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                     location:NSZeroPoint modifierFlags:0 timestamp:0
                                 windowNumber:0 context:nil subtype:0 data1:0 data2:0];
    [NSApp postEvent:wake atStart:YES];
}

bool unic_tray_create(const char *name) {
    tray = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
    tray.autosaveName = @(name);
    tray.button.target = delegate;
    tray.button.action = @selector(trayClicked:);
    [tray.button sendActionOn:NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp];
    return tray.button != nil;
}

void unic_tray_destroy(void) {
    if (tray) [NSStatusBar.systemStatusBar removeStatusItem:tray];
    tray = nil;
    menu = nil;
}

bool unic_tray_image(const void *bytes, size_t length, bool template) {
    @autoreleasepool {
        NSImage *image = [[NSImage alloc] initWithData:[NSData dataWithBytes:bytes length:length]];
        if (!image || image.size.height <= 0 || !tray.button) return false;
        image.size = NSMakeSize(image.size.width * 18.0 / image.size.height, 18.0);
        image.template = template;
        tray.button.image = image;
        return true;
    }
}

void unic_tray_tooltip(const char *title) { tray.button.toolTip = @(title); }

void unic_menu_begin(void) { menu = [NSMenu new]; }

void unic_menu_add(const char *title, int action) {
    if (!title) {
        [menu addItem:NSMenuItem.separatorItem];
        return;
    }
    NSMenuItem *item = [menu addItemWithTitle:@(title) action:@selector(menuClicked:) keyEquivalent:@""];
    item.tag = action;
    item.target = delegate;
}

void unic_menu_popup(void) {
    NSStatusItem *item = tray;
    item.menu = menu;
    [item.button performClick:nil];
    item.menu = nil;
    menu = nil;
}

char *unic_languages(void) {
    @autoreleasepool {
        return strdup([NSLocale.preferredLanguages componentsJoinedByString:@"\n"].UTF8String);
    }
}

void unic_badge(int count) {
    @autoreleasepool {
        if (count > 0) NSApp.dockTile.badgeLabel = [NSString stringWithFormat:@"%d", count];
        else NSApp.dockTile.badgeLabel = nil;
    }
}

static OSStatus dispatchHotkey(EventHandlerCallRef call, EventRef event, void *info) {
    (void)call; (void)info;
    EventHotKeyID key;
    OSStatus status = GetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID,
                                        NULL, sizeof(key), NULL, &key);
    if (status != noErr || key.signature != 'UniC') return eventNotHandledErr;
    goResidentHotkey(key.id);
    return noErr;
}

int unic_hotkey_register(unsigned int key, unsigned int modifiers, unsigned int id, uintptr_t *handle) {
    EventTargetRef target = GetApplicationEventTarget();
    if (!hotkeyHandler) {
        const EventTypeSpec event = {kEventClassKeyboard, kEventHotKeyPressed};
        OSStatus status = InstallEventHandler(target, dispatchHotkey, 1, &event, NULL, &hotkeyHandler);
        if (status != noErr) return status;
    }
    EventHotKeyRef ref = NULL;
    OSStatus status = RegisterEventHotKey(key, modifiers, (EventHotKeyID){'UniC', id}, target, 0, &ref);
    *handle = (uintptr_t)ref;
    return status;
}

void unic_hotkey_unregister(uintptr_t handle) {
    UnregisterEventHotKey((EventHotKeyRef)handle);
}

static bool hasBundle(void) {
    return [NSBundle.mainBundle.bundleURL.pathExtension isEqualToString:@"app"];
}

bool unic_login_enabled(void) {
    if (@available(macOS 13.0, *)) {
        return hasBundle() && SMAppService.mainAppService.status == SMAppServiceStatusEnabled;
    }
    return false;
}

bool unic_login_set(bool enabled) {
    if (@available(macOS 13.0, *)) {
        if (!hasBundle()) return false;
        SMAppService *service = SMAppService.mainAppService;
        if (!enabled && service.status == SMAppServiceStatusNotRegistered) return true;
        if (enabled) {
            return [service registerAndReturnError:NULL] && service.status == SMAppServiceStatusEnabled;
        }
        return [service unregisterAndReturnError:NULL];
    }
    return false;
}

bool unic_notifications_ready(void) {
    if (!hasBundle()) return false;
    @try {
        notificationCenter = UNUserNotificationCenter.currentNotificationCenter;
        notificationCenter.delegate = delegate;
        return notificationCenter != nil;
    } @catch (NSException *exception) {
        (void)exception;
        return false;
    }
}

void unic_notify(const char *id, const char *title, const char *subtitle, const char *body,
                      const char *group, bool silent, unsigned long sequence) {
    @autoreleasepool {
        UNMutableNotificationContent *content = [UNMutableNotificationContent new];
        content.title = @(title);
        content.subtitle = @(subtitle);
        content.body = @(body);
        content.threadIdentifier = @(group);
        if (!silent) content.sound = UNNotificationSound.defaultSound;
        UNNotificationRequest *request = [UNNotificationRequest requestWithIdentifier:@(id) content:content trigger:nil];
        UNAuthorizationOptions options = UNAuthorizationOptionAlert;
        if (!silent) options |= UNAuthorizationOptionSound;
        [notificationCenter requestAuthorizationWithOptions:options completionHandler:^(BOOL granted, NSError *error) {
            if (error || !granted) {
                goResidentNotified(sequence, false);
                return;
            }
            [notificationCenter addNotificationRequest:request withCompletionHandler:^(NSError *deliveryError) {
                goResidentNotified(sequence, deliveryError == nil);
            }];
        }];
    }
}


void unic_set_appearance(const char *mode) {
    NSString *name = @(mode);
    if ([name isEqualToString:@"dark"]) NSApp.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
    else if ([name isEqualToString:@"light"]) NSApp.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    else NSApp.appearance = nil;
}

void unic_play_chime(const void *bytes, size_t length) {
    @autoreleasepool {
        static NSSound *sound;
        if (!sound) {
            sound = [[NSSound alloc] initWithData:[NSData dataWithBytes:bytes length:length]];
        }
        [sound stop];
        [sound play];
    }
}
