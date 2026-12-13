// Exercise the native tray without accessing a real pairing.
#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include <stdint.h>

static BOOL runningTray;
char *shiftboxMenuSnapshot(uintptr_t id) { return runningTray ? strdup("{}") : NULL; }
static NSUInteger updates;
void shiftboxMenuAction(uintptr_t id, char *action, char *argument) {
    if (strcmp(action, "update") || *argument) abort();
    updates++;
}

// Exercise the production modal response handler without presenting a window or starting an update.
static NSModalResponse aboutResponse;
static NSMutableDictionary *withdrawOffer;
static NSModalResponse testModal(id receiver, SEL selector) {
    if (withdrawOffer) withdrawOffer[@"UpdateAvailable"] = @NO;
    return aboutResponse;
}
int shiftboxMenuOriginValid(char *value) { return 0; }
int shiftboxMenuConfirmAllowed(uintptr_t id) { return 0; }
void shiftboxMenuReady(uintptr_t id);
int shiftbox_auth_active(void) { return 0; }
void shiftbox_auth_stop(void) {}
#import "../tray_darwin.m"

static BOOL openAbout;
void shiftboxMenuReady(uintptr_t handle) {
    void (^stopRunner)(void) = ^{
        dispatch_async(dispatch_get_global_queue(QOS_CLASS_DEFAULT, 0), ^{
            shiftbox_menu_stop(handle);
        });
    };
    if (openAbout) {
        // Request shutdown only after About is actually running modally.
        NSTimer *stop = [NSTimer timerWithTimeInterval:0.01 repeats:NO block:^(NSTimer *timer) {
            if (![NSApp modalWindow]) abort();
            stopRunner();
        }];
        [[NSRunLoop mainRunLoop] addTimer:stop forMode:NSModalPanelRunLoopMode];
        [NSTimer scheduledTimerWithTimeInterval:0.01 repeats:NO block:^(NSTimer *timer) {
            [activeMenu showAbout:nil];
        }];
    } else {
        stopRunner();
    }
}

@interface ShiftBoxMenu (PresentationProbe)
- (NSAlert *)aboutAlert;
@end

static void require(BOOL condition, NSString *failure) {
    if (!condition) {
        fprintf(stderr, "%s\n", failure.UTF8String);
        exit(1);
    }
}

// Static row views keep system status artwork in color and expose equivalent text to VoiceOver.
static void checkLight(NSMenu *menu, NSString *title, NSImageName name) {
    NSMenuItem *row = [menu itemWithTitle:title];
    NSStackView *view = (NSStackView *)row.view;
    require([view isKindOfClass:NSStackView.class], [NSString stringWithFormat:@"%@ needs a static status row", title]);
    require(view.frame.size.width >= 80 && view.frame.size.height >= 16, @"status view must reserve room for the text and circle");
    require([view.accessibilityLabel isEqual:title], [NSString stringWithFormat:@"%@ needs a spoken status", title]);
    NSImageView *light = view.arrangedSubviews.firstObject;
    require([light isKindOfClass:NSImageView.class] && light.image == [NSImage imageNamed:name] && !light.image.template,
            [NSString stringWithFormat:@"%@ needs %@", title, name]);
    NSTextField *label = view.arrangedSubviews.lastObject;
    require([label.stringValue isEqual:title] && label.enabled && light.enabled, @"status text and light should be fully legible");
}

int main(int argc, char **argv) {
    @autoreleasepool {
        if (argc == 2) {
            runningTray = YES;
            openAbout = strcmp(argv[1], "about") == 0;
            return shiftbox_menu_run(1) ? 0 : 1;
        }
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
        Method modal = class_getInstanceMethod(NSAlert.class, @selector(runModal));
        class_replaceMethod(NSAlert.class, @selector(runModal), (IMP)testModal, method_getTypeEncoding(modal));
        ShiftBoxMenu *controller = [[[ShiftBoxMenu alloc] init] autorelease];
        NSMutableDictionary *snapshot = [@{
            @"Origin": @"https://test.shiftbox.dev", @"Connection": @"Offline", @"Pairing": @"Paired",
            @"ControllerVersion": @"dev-20261213090909-123456abcdef", @"HelperVersion": @"development-e033ae170913",
            @"AccountLabel": @"alex@example.test", @"LastSeenLabel": @"yesterday",
            @"Compatibility": @"Compatible", @"StartupStatus": @"Starts automatically at login",
            @"UpdateStatus": @"Update failed", @"Detail": @"A diagnostic", @"RetryAvailable": @YES, @"UpdateAvailable": @YES,
            @"PairAction": @"Re-pair Helper…", @"LoginSettings": @YES
        } mutableCopy];
        NSMenu *menu = [[[NSMenu alloc] init] autorelease];
        menu.autoenablesItems = NO;
        controller.snapshot = snapshot;
        [controller updateMenu:menu];
        // A stale update failure must not widen the menu or obscure what Retry will do.
        NSArray *titles = [menu.itemArray valueForKey:@"title"];
        NSArray *wanted = @[@"Controller: https://test.shiftbox.dev", @"User: alex@example.test", @"Connection: Offline", @"Pairing: Paired",
            @"Change Controller…", @"Re-pair Helper…", @"Retry Update", @"Open Login Items Settings…", @"About ShiftBox Helper"];
        NSArray *shown = [titles filteredArrayUsingPredicate:[NSPredicate predicateWithBlock:^BOOL(NSString *title, NSDictionary *bindings) { return title.length > 0; }]];
        require([shown isEqualToArray:wanted], [NSString stringWithFormat:@"compact menu = %@, want %@", shown, wanted]);
        NSMenuItem *about = [menu itemWithTitle:@"About ShiftBox Helper"];
        require(about.target == controller && [controller respondsToSelector:about.action], @"About must be an actionable native menu item");

        // Offline is independently red even when the saved pairing remains green.
        checkLight(menu, @"Connection: Offline", NSImageNameStatusUnavailable);
        checkLight(menu, @"Pairing: Paired", NSImageNameStatusAvailable);
        NSAlert *alert = [controller aboutAlert];
        require([alert.messageText isEqual:@"About ShiftBox Helper"], @"About title");
        for (NSString *field in @[@"Controller version: 123456abcdef (last seen yesterday)", @"Helper version: e033ae170913", @"Compatible", @"Starts automatically at login", @"Update failed", @"A diagnostic"]) {
            require([alert.informativeText containsString:field], [NSString stringWithFormat:@"About is missing %@", field]);
        }
        // About exposes the same update command for a new offer and for a retry.
        for (NSNumber *retry in @[@YES, @NO]) {
            snapshot[@"RetryAvailable"] = retry;
            NSString *title = retry.boolValue ? @"Retry Update" : @"Update Helper";
            NSArray *buttons = [[[controller aboutAlert] buttons] valueForKey:@"title"];
            require(([buttons isEqualToArray:@[@"OK", title]]), @"About needs dismissal and the available update action");
            NSUInteger before = updates;
            aboutResponse = NSAlertFirstButtonReturn;
            [controller showAbout:nil];
            require(updates == before, @"dismissing About must not start an update");
            aboutResponse = NSAlertSecondButtonReturn;
            [controller showAbout:nil];
            require(updates == before + 1, @"the update button must dispatch exactly one update command");
        }
        // The controller may withdraw its offer while the dialog is open.
        NSUInteger before = updates;
        withdrawOffer = snapshot;
        [controller showAbout:nil];
        withdrawOffer = nil;
        require(updates == before, @"an offer withdrawn before confirmation must not start an update");
        // A stale retry or unavailable offer must not let the user start an update from either surface.
        snapshot[@"RetryAvailable"] = @YES;
        snapshot[@"UpdateAvailable"] = @NO;
        [controller updateMenu:menu];
        require([[controller aboutAlert].buttons count] == 1, @"About should offer only dismissal when no update is available");
        NSMenuItem *inactive = [menu itemWithTitle:@"Update Helper"];
        require(inactive && !inactive.enabled, @"the menu must disable updates when the controller has no offer");
        // A long, unbroken diagnostic path should wrap inside the modal and never widen the menu.
        NSString *longPath = [@"/Applications/ShiftBox/" stringByPaddingToLength:380 withString:@"long-path/" startingAtIndex:0];
        snapshot[@"Detail"] = longPath;
        NSAlert *longAlert = [controller aboutAlert];
        [longAlert layout];
        require([longAlert.informativeText containsString:longPath] && NSWidth(longAlert.window.frame) <= 700, @"long diagnostic must fit a readable dialog");
        // Reachable, pending, unset and revoked states must retain independent text and light colors.
        for (NSArray *states in @[
            @[@"Connected", @"Pairing revoked", NSImageNameStatusAvailable, NSImageNameStatusUnavailable],
            @[@"", @"Awaiting pairing approval", NSImageNameStatusPartiallyAvailable, NSImageNameStatusPartiallyAvailable],
            @[@"Unavailable", @"Checking pairing", NSImageNameStatusUnavailable, NSImageNameStatusPartiallyAvailable]
        ]) {
            snapshot[@"Connection"] = states[0];
            snapshot[@"Pairing"] = states[1];
            [controller updateMenu:menu];
            require(![menu itemWithTitle:@"User: alex@example.test"], @"Only a paired session should show the user");
            NSString *connection = [states[0] length] ? states[0] : @"Unknown";
            checkLight(menu, [NSString stringWithFormat:@"Connection: %@", connection], states[2]);
            checkLight(menu, [NSString stringWithFormat:@"Pairing: %@", states[1]], states[3]);
        }
        [snapshot release];
    }
    return 0;
}
