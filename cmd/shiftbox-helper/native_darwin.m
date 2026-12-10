//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import <LocalAuthentication/LocalAuthentication.h>
#import <ServiceManagement/ServiceManagement.h>

#include <stdint.h>
#include <libproc.h>
#include <mach/vm_prot.h>
#include <sys/stat.h>
#include <stdlib.h>
#include <string.h>

// One generic password per installation origin belongs to the macOS login
// keychain. The account ID and expiry travel with the scoped credential.
static NSMutableDictionary *helper_query(const char *origin) {
    // File-based login Keychains use legacy ACLs. Deny UI for this process
    // as well as for the query so a background poll cannot display an ACL dialog.
    static dispatch_once_t once;
    static OSStatus policy;
    dispatch_once(&once, ^{
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
        policy = SecKeychainSetUserInteractionAllowed(false);
#pragma clang diagnostic pop
    });
    if (policy != errSecSuccess) return nil;
    LAContext *context = [[[LAContext alloc] init] autorelease];
    if (context == nil) return nil;
    context.interactionNotAllowed = YES;
    if (!context.interactionNotAllowed) return nil;
    return [NSMutableDictionary dictionaryWithDictionary:@{
        (__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
        (__bridge id)kSecAttrService: @"com.shiftbox.local-helper.workspace-ssh",
        (__bridge id)kSecAttrAccount: [NSString stringWithUTF8String:origin],
        (__bridge id)kSecUseAuthenticationContext: context,
    }];
}

int32_t shiftbox_keychain_read(const char *origin, void **value, size_t *length) {
    @autoreleasepool {
        NSMutableDictionary *query = helper_query(origin);
        if (query == nil) return errSecInteractionNotAllowed;
        query[(__bridge id)kSecReturnData] = @YES;
        query[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
        CFTypeRef item = NULL;
        OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)query, &item);
        if (status != errSecSuccess) {
            return status;
        }
        if (item == NULL || CFGetTypeID(item) != CFDataGetTypeID()) {
            if (item != NULL) {
                CFRelease(item);
            }
            return errSecDecode;
        }
        CFDataRef data = (CFDataRef)item;
        CFIndex size = CFDataGetLength(data);
        if (size <= 0 || size > 8192) {
            CFRelease(item);
            return errSecDecode;
        }
        void *copy = malloc((size_t)size);
        if (copy == NULL) {
            CFRelease(item);
            return errSecAllocate;
        }
        memcpy(copy, CFDataGetBytePtr(data), (size_t)size);
        CFRelease(item);
        *length = (size_t)size;
        *value = copy;
        return errSecSuccess;
    }
}

int32_t shiftbox_keychain_save(const char *origin, const void *value, size_t length) {
    @autoreleasepool {
        NSDictionary *query = helper_query(origin);
        if (query == nil) return errSecInteractionNotAllowed;
        NSData *data = [NSData dataWithBytes:value length:length];
        NSDictionary *update = @{(__bridge id)kSecValueData: data};
        OSStatus status = SecItemUpdate((__bridge CFDictionaryRef)query, (__bridge CFDictionaryRef)update);
        if (status != errSecItemNotFound) {
            return status;
        }
        NSMutableDictionary *entry = [NSMutableDictionary dictionaryWithDictionary:query];
        [entry addEntriesFromDictionary:update];
        return SecItemAdd((__bridge CFDictionaryRef)entry, NULL);
    }
}

int32_t shiftbox_keychain_remove(const char *origin) {
    @autoreleasepool {
        NSDictionary *query = helper_query(origin);
        if (query == nil) return errSecInteractionNotAllowed;
        return SecItemDelete((__bridge CFDictionaryRef)query);
    }
}

#import <AppKit/AppKit.h>

static int startup_error(char **message, NSString *description) {
    *message = strdup(description.UTF8String);
    return 1;
}

// Register from the installed bundle. A supervised run only observes its registration.
int shiftbox_login_item(int supervised, int repair, char **message) {
    @autoreleasepool {
        if (@available(macOS 13.0, *)) {
            SMAppService *agent = [SMAppService agentServiceWithPlistName:@"com.shiftbox.local-helper.plist"];
            SMAppService *legacy = [SMAppService mainAppService];
            if (agent.status == SMAppServiceStatusRequiresApproval ||
                (agent.status != SMAppServiceStatusEnabled && legacy.status == SMAppServiceStatusRequiresApproval)) {
                return 2;
            }
            if (repair) {
                // Only renew a service still approved by the user. A bootout can
                // remove the launchd job while Service Management retains approval.
                if (agent.status != SMAppServiceStatusEnabled)
                    return startup_error(message, @"Login registration changed. Reopen the installed helper.");
                NSError *error = nil;
                if (![agent unregisterAndReturnError:&error] && agent.status != SMAppServiceStatusNotRegistered) {
                    if (agent.status == SMAppServiceStatusRequiresApproval) return 2;
                    return startup_error(message, error.localizedDescription ?: @"Could not refresh the login item.");
                }
            }
            if (repair || agent.status != SMAppServiceStatusEnabled) {
                if (supervised) {
                    return 2;
                }
                NSError *error = nil;
                if (![agent registerAndReturnError:&error] && agent.status != SMAppServiceStatusEnabled) {
                    if (agent.status == SMAppServiceStatusRequiresApproval) {
                        return 2;
                    }
                    return startup_error(message, error.localizedDescription ?: @"Unable to register the ShiftBox login item.");
                }
                if (agent.status != SMAppServiceStatusEnabled) {
                    return 2;
                }
            }
            if (!supervised && legacy.status == SMAppServiceStatusEnabled) {
                NSError *error = nil;
                if (![legacy unregisterAndReturnError:&error]) {
                    return startup_error(message, error.localizedDescription ?: @"Unable to retire the previous ShiftBox login item.");
                }
            }
            return 0;
        }
        return startup_error(message, @"Automatic login startup requires macOS 13 or later.");
    }
}

void shiftbox_open_login_settings(void) {
    if (@available(macOS 13.0, *)) {
        [SMAppService openSystemSettingsLoginItems];
    }
}

void shiftbox_install_guide(const char *directory) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSAlert *alert = [[[NSAlert alloc] init] autorelease];
        alert.messageText = @"Install ShiftBox Local Helper";
        alert.informativeText = [NSString stringWithFormat:@"Download the macOS installer package from your ShiftBox controller, complete Installer, then open ShiftBox Local Helper from %@.", [NSString stringWithUTF8String:directory]];
        [alert addButtonWithTitle:@"OK"];
        [NSApp activateIgnoringOtherApps:YES];
        [alert runModal];
    }
}

// Resolve a single registered application bundle and inspect that bundle's
// version. The Go opener uses exactly this path for the handoff.
int shiftbox_claude_desktop(char **path, char **version) {
    @autoreleasepool {
        NSString *identifier = @"com.anthropic.claudefordesktop";
        NSURL *url = [[NSWorkspace sharedWorkspace] URLForApplicationWithBundleIdentifier:identifier];
        if (url == nil || ![url isFileURL]) {
            return 0;
        }
        NSBundle *bundle = [NSBundle bundleWithURL:url];
        NSString *release = [bundle objectForInfoDictionaryKey:@"CFBundleShortVersionString"];
        if (![[bundle bundleIdentifier] isEqualToString:identifier] || ![release isKindOfClass:[NSString class]] || [release length] == 0) {
            return 0;
        }
        *path = strdup([[url path] fileSystemRepresentation]);
        *version = strdup([release UTF8String]);
        return *path != NULL && *version != NULL;
    }
}

// Read the identity sealed into this running bundle and the actual host OS.
void shiftbox_installed_release(char **release, int *build, int *protocol, char **osVersion) {
    @autoreleasepool {
        NSDictionary *info = NSBundle.mainBundle.infoDictionary;
        NSString *label = info[@"ShiftBoxHelperRelease"];
        *release = strdup(label.length ? label.UTF8String : "Development");
        *build = [info[@"CFBundleVersion"] intValue];
        *protocol = [info[@"ShiftBoxHelperProtocol"] intValue];
        NSOperatingSystemVersion v = NSProcessInfo.processInfo.operatingSystemVersion;
        NSString *os = [NSString stringWithFormat:@"%ld.%ld.%ld", (long)v.majorVersion,
                            (long)v.minorVersion, (long)v.patchVersion];
        *osVersion = strdup(os.UTF8String);
    }
}

int32_t shiftbox_keychain_add_slot(const char *slot, const void *value, size_t length) {
    @autoreleasepool {
        NSMutableDictionary *entry = helper_query(slot);
        if (entry == nil) return errSecInteractionNotAllowed;
        entry[(__bridge id)kSecValueData] = [NSData dataWithBytes:value length:length];
        return SecItemAdd((__bridge CFDictionaryRef)entry, NULL);
    }
}

int shiftbox_unregister_login(void) {
    @autoreleasepool {
        if (@available(macOS 13.0, *)) {
            SMAppService *agent = [SMAppService agentServiceWithPlistName:@"com.shiftbox.local-helper.plist"];
            if (agent.status == SMAppServiceStatusRequiresApproval) return 2;
            if (agent.status == SMAppServiceStatusNotRegistered || agent.status == SMAppServiceStatusNotFound) return 0;
            return [agent unregisterAndReturnError:NULL] ? 0 : 1;
        }
        return 1;
    }
}

// A newly copied bundle can have the same executable path and release label.
// Match its on-disk identity against the running process's mapped Mach-O text.
int shiftbox_pid_maps_executable(int pid, const char *expected) {
    struct stat file;
    if (stat(expected, &file) != 0) return 0;
    struct proc_regionwithpathinfo region;
    uint64_t address = 0;
    while (proc_pidinfo(pid, PROC_PIDREGIONPATHINFO, address, &region, sizeof(region)) == sizeof(region)) {
        struct vinfo_stat *mapped = &region.prp_vip.vip_vi.vi_stat;
        if ((region.prp_prinfo.pri_protection & VM_PROT_EXECUTE) && mapped->vst_ino != 0) {
            // The main Mach-O image precedes the shared cache and other libraries.
            return mapped->vst_ino == file.st_ino && mapped->vst_dev == (uint32_t)file.st_dev;
        }
        uint64_t next = region.prp_prinfo.pri_address + region.prp_prinfo.pri_size;
        if (next <= address) break;
        address = next;
    }
    return 0;
}

// Installer may unlink the old executable before the postinstall hook runs.
// LaunchServices records the bundle URL when the menu application starts.
int shiftbox_pid_bundle(int pid, const char *expected) {
    @autoreleasepool {
        NSURL *bundle = [NSRunningApplication runningApplicationWithProcessIdentifier:pid].bundleURL;
        return bundle.isFileURL && [bundle.path isEqualToString:[NSString stringWithUTF8String:expected]];
    }
}

int shiftbox_pid_executable(int pid, const char *expected) {
    char path[PROC_PIDPATHINFO_MAXSIZE] = {0};
    return proc_pidpath(pid, path, sizeof(path)) > 0 && strcmp(path, expected) == 0;
}

#import <AuthenticationServices/AuthenticationServices.h>
extern void shiftboxAuthCompleted(uintptr_t request, char *callback, int status);

@interface ShiftBoxAuthentication : NSObject <ASWebAuthenticationPresentationContextProviding>
@property(nonatomic, retain) ASWebAuthenticationSession *authSession;
@property(nonatomic, retain) NSPanel *authWindow;
@property(nonatomic) uintptr_t authRequest;
@end

@implementation ShiftBoxAuthentication
- (ASPresentationAnchor)presentationAnchorForWebAuthenticationSession:(ASWebAuthenticationSession *)session {
    return self.authWindow;
}

- (void)dealloc {
    [_authSession release];
    [_authWindow release];
    [super dealloc];
}
@end

static ShiftBoxAuthentication *activeAuth;
// AppKit and AuthenticationServices state is owned exclusively by the main queue.
static void endAuth(BOOL cancel) {
    activeAuth.authRequest = 0;
    if (cancel) [activeAuth.authSession cancel];
    activeAuth.authSession = nil;
    [activeAuth.authWindow close];
    [activeAuth release];
    activeAuth = nil;
}

int shiftbox_begin_auth(uintptr_t request, const char *target) {
    __block BOOL started = NO;
    dispatch_sync(dispatch_get_main_queue(), ^{
        if (!NSApp.running || activeAuth) return;
        NSURL *url = [NSURL URLWithString:[NSString stringWithUTF8String:target]];
        if (!url) return;
        NSPanel *panel = [[[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, 360, 70)
            styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO] autorelease];
        panel.title = @"Pair ShiftBox Local Helper";
        panel.releasedWhenClosed = NO;
        panel.hidesOnDeactivate = NO;
        NSTextField *label = [NSTextField labelWithString:@"Approve pairing in the sign-in window."];
        label.frame = NSMakeRect(20, 22, 320, 24);
        [panel.contentView addSubview:label];
        activeAuth = [[ShiftBoxAuthentication alloc] init];
        activeAuth.authWindow = panel;
        // The scheme-based initializer supports all supported versions, including macOS 13.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
        ASWebAuthenticationSession *session = [[[ASWebAuthenticationSession alloc]
            initWithURL:url callbackURLScheme:@"com.shiftbox.local-helper"
            completionHandler:^(NSURL *callback, NSError *error) {
                dispatch_async(dispatch_get_main_queue(), ^{
                    if (activeAuth.authRequest != request) return;
                    int status = 0;
                    if (error || !callback) status = [error.domain isEqualToString:ASWebAuthenticationSessionErrorDomain] &&
                        error.code == ASWebAuthenticationSessionErrorCodeCanceledLogin ? 1 : 2;
                    endAuth(NO);
                    shiftboxAuthCompleted(request, (char *)callback.absoluteString.UTF8String, status);
                });
            }] autorelease];
#pragma clang diagnostic pop
        activeAuth.authRequest = request;
        activeAuth.authSession = session;
        session.presentationContextProvider = activeAuth;
        [panel center];
        [NSApp activateIgnoringOtherApps:YES];
        [panel makeKeyAndOrderFront:nil];
        started = [session start];
        if (!started) endAuth(NO);
    });
    return started;
}

void shiftbox_cancel_auth(uintptr_t request) {
    dispatch_sync(dispatch_get_main_queue(), ^{
        if (activeAuth.authRequest == request) endAuth(YES);
    });
}

int shiftbox_auth_active(void) {
    return activeAuth != nil;
}

void shiftbox_auth_stop(void) {
    uintptr_t request = activeAuth.authRequest;
    if (request) {
        endAuth(YES);
        shiftboxAuthCompleted(request, NULL, 1);
    }
}
