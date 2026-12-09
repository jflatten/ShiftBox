// Construct menu items and the About alert without displaying either or accessing a real pairing.
#import <AppKit/AppKit.h>
#include <stdint.h>

char *shiftboxMenuSnapshot(uintptr_t id) { return NULL; }
void shiftboxMenuAction(uintptr_t id, char *action, char *argument) { abort(); }
int shiftboxMenuOriginValid(char *value) { return 0; }
int shiftboxMenuConfirmAllowed(uintptr_t id) { return 0; }
void shiftboxMenuReady(uintptr_t id) { abort(); }
int shiftbox_auth_active(void) { return 0; }
void shiftbox_auth_stop(void) {}
#import "../tray_darwin.m"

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

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        ShiftBoxMenu *controller = [[[ShiftBoxMenu alloc] init] autorelease];
        NSMutableDictionary *snapshot = [@{
            @"Origin": @"https://test.shiftbox.dev", @"Connection": @"Offline", @"Pairing": @"Paired",
            @"ControllerVersion": @"controller-12", @"HelperVersion": @"helper-8", @"LastSeenLabel": @"yesterday",
            @"Compatibility": @"Compatible", @"StartupStatus": @"Starts automatically at login",
            @"UpdateStatus": @"Update failed", @"Detail": @"A diagnostic", @"RetryAvailable": @YES,
            @"PairAction": @"Re-pair Helper…", @"LoginSettings": @YES
        } mutableCopy];
        NSMenu *menu = [[[NSMenu alloc] init] autorelease];
        menu.autoenablesItems = NO;
        controller.snapshot = snapshot;
        [controller updateMenu:menu];
        // A stale update failure must not widen the menu or obscure what Retry will do.
        NSArray *titles = [menu.itemArray valueForKey:@"title"];
        NSArray *wanted = @[@"Controller: https://test.shiftbox.dev", @"Connection: Offline", @"Pairing: Paired",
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
        for (NSString *field in @[@"controller-12", @"helper-8", @"yesterday", @"Compatible", @"Starts automatically at login", @"Update failed", @"A diagnostic"]) {
            require([alert.informativeText containsString:field], [NSString stringWithFormat:@"About is missing %@", field]);
        }
        require(alert.buttons.count == 1, @"About needs a dismissal button");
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
            NSString *connection = [states[0] length] ? states[0] : @"Unknown";
            checkLight(menu, [NSString stringWithFormat:@"Connection: %@", connection], states[2]);
            checkLight(menu, [NSString stringWithFormat:@"Pairing: %@", states[1]], states[3]);
        }
        [snapshot release];
    }
    return 0;
}
