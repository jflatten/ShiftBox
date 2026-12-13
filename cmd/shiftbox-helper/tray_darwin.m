//go:build darwin && cgo

#import <AppKit/AppKit.h>
int shiftbox_auth_active(void);
void shiftbox_auth_stop(void);
#import "_cgo_export.h"
#include <stdlib.h>
#include <string.h>

// The Go coordinator owns the observations. AppKit owns the status item, its
// tracking menu, and the short-lived panels opened by explicit user actions.
@interface ShiftBoxMenu : NSObject <NSMenuDelegate, NSTextFieldDelegate, NSApplicationDelegate>
@property(nonatomic) uintptr_t handle;
@property(nonatomic, retain) NSStatusItem *item;
@property(nonatomic, retain) NSDictionary *snapshot;
@property(nonatomic, retain) NSImage *mark;
@property(nonatomic, retain) NSImage *attentionMark;
@property(nonatomic, retain) NSAlert *inputAlert;
@property(nonatomic, retain) NSTextField *originField;
@property(nonatomic, retain) NSTextField *validation;
@property(nonatomic) BOOL confirming;
- (void)refresh;
@end

static ShiftBoxMenu *activeMenu;
static uintptr_t activeConfirmation;

// Both development labels end in the 12-character Git abbreviation.
// Preserve other release labels when there is no embedded revision.
static NSString *displayVersion(NSString *label) {
    if (!label.length) return @"Unavailable";
    NSString *revision = [label componentsSeparatedByString:@"-"].lastObject;
    NSCharacterSet *hex = [NSCharacterSet characterSetWithCharactersInString:@"0123456789abcdef"];
    if (revision.length == 12 && [revision rangeOfCharacterFromSet:hex.invertedSet].location == NSNotFound) {
        return revision;
    }
    return label;
}

// Static rows carry information, so draw them using primary text and full-color
// status lights even though they have no menu command to activate.
static void addRow(NSMenu *menu, NSString *title, NSImageName light) {
    NSTextField *label = [NSTextField labelWithString:title];
    label.font = [NSFont menuFontOfSize:0];
    label.textColor = NSColor.labelColor;
    [label setAccessibilityElement:NO];
    NSStackView *view = [NSStackView stackViewWithViews:@[label]];
    if (light) {
        NSImageView *image = [NSImageView imageViewWithImage:[NSImage imageNamed:light]];
        [image setAccessibilityElement:NO];
        [view insertArrangedSubview:image atIndex:0];
    }
    view.orientation = NSUserInterfaceLayoutOrientationHorizontal;
    view.alignment = NSLayoutAttributeCenterY;
    view.spacing = 5;
    view.edgeInsets = NSEdgeInsetsMake(3, 14, 3, 14);
    [view setFrameSize:view.fittingSize];
    [view setAccessibilityElement:YES];
    [view setAccessibilityRole:NSAccessibilityStaticTextRole];
    [view setAccessibilityLabel:title];
    NSMenuItem *row = [menu addItemWithTitle:title action:nil keyEquivalent:@""];
    row.enabled = NO;
    row.view = view;
}

static NSMenuItem *addAction(NSMenu *menu, NSString *title, SEL selector, id target) {
    NSMenuItem *row = [menu addItemWithTitle:title action:selector keyEquivalent:@""];
    row.target = target;
    return row;
}

static NSImage *attentionImage(NSImage *source) {
    NSImage *image = [NSImage imageWithSize:NSMakeSize(23, 18) flipped:NO drawingHandler:^BOOL(NSRect bounds) {
        [source drawInRect:NSMakeRect(0, 1, 16, 16)];
        // A visible exclamation mark also works in monochrome or high contrast.
        [[NSColor blackColor] setFill];
        [[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(18, 7, 2.4, 9) xRadius:1 yRadius:1] fill];
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(18, 3, 2.4, 2.4)] fill];
        return YES;
    }];
    image.template = YES;
    return image;
}

// Restore the app the user was working in unless they switched elsewhere while the panel was open.
static NSModalResponse runUserAlert(NSAlert *alert) {
    NSRunningApplication *previous = [[NSWorkspace sharedWorkspace] frontmostApplication];
    [NSApp activateIgnoringOtherApps:YES];
    NSModalResponse response = [alert runModal];
    if (previous && !previous.terminated && [NSRunningApplication currentApplication].active &&
        previous.processIdentifier != [NSRunningApplication currentApplication].processIdentifier) {
        [previous activateWithOptions:0];
    }
    return response;
}

@implementation ShiftBoxMenu

- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)visible {
    [self send:"explicit-open" argument:@""];
    return NO;
}

// Only the completion handler of an active authentication session accepts callbacks.
- (void)application:(NSApplication *)sender openURLs:(NSArray<NSURL *> *)urls {}

- (void)refresh {
    char *json = shiftboxMenuSnapshot(self.handle);
    if (!json) return;
    NSData *data = [NSData dataWithBytes:json length:strlen(json)];
    free(json);
    NSDictionary *snapshot = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![snapshot isKindOfClass:[NSDictionary class]]) return;
    if ([self.snapshot isEqualToDictionary:snapshot]) return;
    self.snapshot = snapshot;
    BOOL attention = [snapshot[@"NeedsAttention"] boolValue];
    NSString *label = attention ? @"ShiftBox Local Helper, pairing needs attention" : @"ShiftBox Local Helper";
    self.item.button.image = attention ? self.attentionMark : self.mark;
    self.item.button.toolTip = label;
    [self.item.button setAccessibilityLabel:label];
    [self updateMenu:self.item.menu];
}

- (NSString *)updateActionTitle {
    if (![self.snapshot[@"UpdateAvailable"] boolValue]) return nil;
    return [self.snapshot[@"RetryAvailable"] boolValue] ? @"Retry Update" : @"Update Helper";
}

- (void)updateMenu:(NSMenu *)menu {
    NSDictionary *s = self.snapshot;
    [menu removeAllItems];
    NSString *origin = [s[@"Origin"] length] ? s[@"Origin"] : @"Not configured";
    addRow(menu, [NSString stringWithFormat:@"Controller: %@", origin], nil);
    NSString *connection = [s[@"Connection"] length] ? s[@"Connection"] : @"Unknown";
    NSString *pairing = [s[@"Pairing"] length] ? s[@"Pairing"] : @"Unpaired";
    if ([pairing isEqualToString:@"Paired"] && [s[@"AccountLabel"] length]) {
        addRow(menu, [NSString stringWithFormat:@"User: %@", s[@"AccountLabel"]], nil);
    }
    NSImageName connectionLight = NSImageNameStatusPartiallyAvailable;
    if ([connection isEqualToString:@"Connected"]) connectionLight = NSImageNameStatusAvailable;
    else if ([connection isEqualToString:@"Offline"] || [connection isEqualToString:@"Unavailable"]) connectionLight = NSImageNameStatusUnavailable;
    NSImageName pairingLight = NSImageNameStatusUnavailable;
    if ([pairing isEqualToString:@"Paired"]) pairingLight = NSImageNameStatusAvailable;
    else if ([pairing isEqualToString:@"Checking pairing"] || [pairing isEqualToString:@"Awaiting pairing approval"] || [pairing isEqualToString:@"Waiting for Keychain"] || [pairing isEqualToString:@"Sign in to continue"]) pairingLight = NSImageNameStatusPartiallyAvailable;
    addRow(menu, [NSString stringWithFormat:@"Connection: %@", connection], connectionLight);
    addRow(menu, [NSString stringWithFormat:@"Pairing: %@", pairing], pairingLight);
    [menu addItem:[NSMenuItem separatorItem]];
    BOOL pending = [pairing isEqualToString:@"Awaiting pairing approval"];
    addAction(menu, @"Change Controller…", @selector(change:), self).enabled = !pending;
    NSString *pairAction = [s[@"PairAction"] length] ? s[@"PairAction"] : @"Pair Helper…";
    if (![pairing isEqualToString:@"Waiting for Keychain"]) {
        SEL action = [pairing isEqualToString:@"Sign in to continue"] ? @selector(signIn:) : @selector(pair:);
        addAction(menu, pairAction, action, self).enabled = !pending;
    }
    NSString *updateTitle = [self updateActionTitle];
    addAction(menu, updateTitle ?: @"Update Helper", @selector(update:), self).enabled = updateTitle != nil;
    if ([s[@"LoginSettings"] boolValue]) {
        addAction(menu, @"Open Login Items Settings…", @selector(loginSettings:), self);
    }
    [menu addItem:[NSMenuItem separatorItem]];
    addAction(menu, @"About ShiftBox Helper", @selector(showAbout:), self);
}

// NSAlert wraps the detailed report and provides standard keyboard and VoiceOver navigation.
- (NSAlert *)aboutAlert {
    NSDictionary *s = self.snapshot;
    NSString *controller = displayVersion(s[@"ControllerVersion"]);
    if ([s[@"LastSeenLabel"] length]) {
        controller = [NSString stringWithFormat:@"%@ (last seen %@)", controller, s[@"LastSeenLabel"]];
    }
    NSString *helper = displayVersion(s[@"HelperVersion"]);
    NSMutableArray *lines = [NSMutableArray arrayWithObjects:
        [NSString stringWithFormat:@"Helper version: %@", helper],
        [NSString stringWithFormat:@"Controller version: %@", controller],
        [s[@"Compatibility"] length] ? s[@"Compatibility"] : @"Compatibility unknown", nil];
    for (NSString *key in @[@"StartupStatus", @"Detail", @"UpdateStatus"]) {
        if ([s[key] length]) [lines addObject:s[key]];
    }
    NSAlert *alert = [[[NSAlert alloc] init] autorelease];
    alert.messageText = @"About ShiftBox Helper";
    alert.informativeText = [lines componentsJoinedByString:@"\n\n"];
    [alert addButtonWithTitle:@"OK"];
    NSString *updateTitle = [self updateActionTitle];
    if (updateTitle) [alert addButtonWithTitle:updateTitle];
    return alert;
}

- (void)showAbout:(id)sender {
    if (self.confirming || self.inputAlert || shiftbox_auth_active()) return;
    [self refresh];
    self.confirming = YES;
    NSModalResponse response = runUserAlert([self aboutAlert]);
    self.confirming = NO;
    if (response == NSAlertSecondButtonReturn) {
        [self refresh];
        if ([self updateActionTitle]) [self update:sender];
    }
}

- (void)menuWillOpen:(NSMenu *)menu {
    [self refresh];
}

- (void)send:(const char *)command argument:(NSString *)value {
    shiftboxMenuAction(self.handle, (char *)command, (char *)[value UTF8String]);
}

- (void)controlTextDidChange:(NSNotification *)note { [self validateOrigin]; }

- (void)validateOrigin {
    BOOL valid = shiftboxMenuOriginValid((char *)self.originField.stringValue.UTF8String);
    self.inputAlert.buttons.firstObject.enabled = valid;
    self.validation.stringValue = valid || !self.originField.stringValue.length ? @"" : @"Enter an HTTPS address without a path.";
}

// URL entry is deliberately presented only as a consequence of choosing Pair or Change.
- (void)enterOriginFor:(const char *)command {
    if (self.inputAlert || self.confirming) return;
    NSAlert *alert = [[[NSAlert alloc] init] autorelease];
    alert.messageText = @"ShiftBox Controller";
    alert.informativeText = @"Enter the HTTPS address of your ShiftBox controller.";
    [alert addButtonWithTitle:@"Continue"];
    [alert addButtonWithTitle:@"Cancel"].keyEquivalent = @"\033";
    NSView *content = [[[NSView alloc] initWithFrame:NSMakeRect(0, 0, 340, 52)] autorelease];
    NSTextField *field = [[[NSTextField alloc] initWithFrame:NSMakeRect(0, 27, 340, 24)] autorelease];
    field.stringValue = self.snapshot[@"Origin"] ?: @"";
    field.placeholderString = @"https://controller.example.com";
    field.delegate = self;
    [field setAccessibilityLabel:@"Controller HTTPS address"];
    [content addSubview:field];
    NSTextField *hint = [NSTextField labelWithString:@""];
    hint.frame = NSMakeRect(0, 0, 340, 20);
    hint.textColor = [NSColor secondaryLabelColor];
    [content addSubview:hint];
    alert.accessoryView = content;
    self.originField = field;
    self.validation = hint;
    self.inputAlert = alert;
    [self validateOrigin];
    alert.window.initialFirstResponder = field;
    NSModalResponse response = runUserAlert(alert);
    NSString *value = [field.stringValue stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
    if (response == NSAlertFirstButtonReturn && shiftboxMenuOriginValid((char *)value.UTF8String)) {
        [self send:command argument:value];
    }
    self.inputAlert = nil;
    self.originField = nil;
    self.validation = nil;
}
- (void)signIn:(id)sender { [self send:"sign-in" argument:@""]; }
- (void)pair:(id)sender {
    if (![self.snapshot[@"Origin"] length]) {
        [self enterOriginFor:"pair"];
    } else {
        [self send:"pair" argument:self.snapshot[@"Origin"]];
    }
}
- (void)change:(id)sender { [self enterOriginFor:"change"]; }
- (void)update:(id)sender { [self send:"update" argument:@""]; }
- (void)loginSettings:(id)sender { [self send:"login-settings" argument:@""]; }
- (void)didWake:(NSNotification *)note { [self send:"wake" argument:@""]; }

- (void)dealloc {
    [_item release];
    [_mark release];
    [_attentionMark release];
    [_snapshot release];
    [_inputAlert release];
    [_originField release];
    [_validation release];
    [super dealloc];
}
@end

// Standard edit commands are needed by the URL field even in an accessory app.
static void installEditMenu(void) {
    NSMenu *main = [[[NSMenu alloc] initWithTitle:@""] autorelease];
    NSMenuItem *edit = [main addItemWithTitle:@"Edit" action:nil keyEquivalent:@""];
    NSMenu *commands = [[[NSMenu alloc] initWithTitle:@"Edit"] autorelease];
    [commands addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
    [commands addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
    [commands addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
    [commands addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
    edit.submenu = commands;
    NSApp.mainMenu = main;
}

int shiftbox_menu_run(uintptr_t handle) {
    @autoreleasepool {
        if (![NSThread isMainThread]) return 0;
        NSApplication *app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        installEditMenu();
        activeMenu = [[ShiftBoxMenu alloc] init];
        activeMenu.handle = handle;
        app.delegate = activeMenu;
        activeMenu.item = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
        NSURL *url = [[NSBundle mainBundle] URLForResource:@"ShiftBoxMenuMark" withExtension:@"png"];
        NSImage *mark = url ? [[[NSImage alloc] initWithContentsOfURL:url] autorelease] : nil;
        if (!mark) mark = [NSImage imageWithSystemSymbolName:@"shippingbox" accessibilityDescription:@"ShiftBox"];
        mark.size = NSMakeSize(18, 18);
        mark.template = YES;
        activeMenu.mark = mark;
        activeMenu.attentionMark = attentionImage(mark);
        NSMenu *menu = [[[NSMenu alloc] initWithTitle:@"ShiftBox Local Helper"] autorelease];
        menu.autoenablesItems = NO;
        menu.delegate = activeMenu;
        activeMenu.item.menu = menu;
        [activeMenu refresh];
        NSNotificationCenter *events = [NSWorkspace sharedWorkspace].notificationCenter;
        [events addObserver:activeMenu selector:@selector(didWake:) name:NSWorkspaceDidWakeNotification object:nil];
        if (activeMenu.item.button && menu.numberOfItems > 0) dispatch_async(dispatch_get_main_queue(), ^{ shiftboxMenuReady(handle); });
        [app run];
        [events removeObserver:activeMenu];
        [[NSStatusBar systemStatusBar] removeStatusItem:activeMenu.item];
        menu.delegate = nil;
        app.delegate = nil;
        [activeMenu release];
        activeMenu = nil;
        return 1;
    }
}

void shiftbox_menu_refresh(uintptr_t handle) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (activeMenu.handle == handle) [activeMenu refresh];
    });
}

void shiftbox_menu_stop(uintptr_t handle) {
    // A panel can be running inside a main-queue callback. Reach its nested
    // run loop even when that callback cannot return to the dispatch queue.
    CFRunLoopRef loop = CFRunLoopGetMain();
    CFRunLoopPerformBlock(loop, kCFRunLoopCommonModes, ^{
        if (activeMenu.handle != handle) return;
        [activeMenu.item.menu cancelTracking];
        if ([NSApp modalWindow]) [NSApp abortModal];
        shiftbox_auth_stop();
        // stop: applies to the innermost AppKit loop. Wait for the regular
        // application loop so closing About also retires the helper process.
        CFRunLoopPerformBlock(loop, kCFRunLoopDefaultMode, ^{
            if (activeMenu.handle != handle) return;
            [NSApp stop:nil];
            [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined location:NSZeroPoint
                                          modifierFlags:0 timestamp:0 windowNumber:0 context:nil
                                                subtype:0 data1:0 data2:0] atStart:NO];
        });
        CFRunLoopWakeUp(loop);
    });
    CFRunLoopWakeUp(loop);
}

int shiftbox_menu_confirm(uintptr_t request, int move, const char *from, const char *to) {
    __block int accepted = 0;
    void (^present)(void) = ^{
        @autoreleasepool {
            if (!activeMenu || activeMenu.confirming || activeMenu.inputAlert || !shiftboxMenuConfirmAllowed(request)) return;
            activeConfirmation = request;
            activeMenu.confirming = YES;
            NSAlert *alert = [[[NSAlert alloc] init] autorelease];
            alert.messageText = move ? @"Move ShiftBox Local Helper?" : @"Disconnect active workspace connections?";
            alert.informativeText = move
                ? [NSString stringWithFormat:@"Updating %@ requires administrator approval. Move this user’s helper to %@ for future updates?", @(from), @(to)]
                : [NSString stringWithFormat:@"Switching from %@ to %@ will close active connections using the current pairing.", @(from), @(to)];
            [alert addButtonWithTitle:move ? @"Keep Current Location" : @"Keep Current Controller"].keyEquivalent = @"\r";
            [alert addButtonWithTitle:move ? @"Move Helper" : @"Switch and Disconnect"];
            accepted = runUserAlert(alert) == NSAlertSecondButtonReturn;
            activeConfirmation = 0;
            activeMenu.confirming = NO;
        }
    };
    if ([NSThread isMainThread]) present();
    else dispatch_sync(dispatch_get_main_queue(), present);
    return accepted;
}

void shiftbox_menu_cancel_confirm(uintptr_t request) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (activeConfirmation == request) [NSApp abortModal];
    });
}

void shiftbox_first_connect(const char *origin) {
    @autoreleasepool {
        NSString *controller = [NSString stringWithUTF8String:origin];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!activeMenu || activeMenu.confirming || activeMenu.inputAlert || shiftbox_auth_active()) return;
            activeMenu.confirming = YES;
            NSAlert *alert = [[[NSAlert alloc] init] autorelease];
            alert.messageText = @"Connect ShiftBox Local Helper?";
            alert.informativeText = controller.length
                ? [NSString stringWithFormat:@"Sign in to %@ to connect this Mac to your workspaces.", controller]
                : @"Choose your ShiftBox controller and sign in to connect this Mac to your workspaces.";
            [alert addButtonWithTitle:@"Connect"];
            [alert addButtonWithTitle:@"Later"].keyEquivalent = @"\033";
            NSModalResponse response = runUserAlert(alert);
            activeMenu.confirming = NO;
            if (response == NSAlertFirstButtonReturn) {
                if (controller.length) [activeMenu send:"pair" argument:controller];
                else [activeMenu enterOriginFor:"pair"];
            }
        });
    }
}
