//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import <LocalAuthentication/LocalAuthentication.h>
#import <ServiceManagement/ServiceManagement.h>

#include <stdint.h>
#include <libproc.h>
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
        alert.messageText = @"Install ShiftBox Local Helper with Finder";
        alert.informativeText = [NSString stringWithFormat:@"In Finder, drag ShiftBox Local Helper from the disk image into %@. Create the Applications folder in your home folder if needed. Eject the disk image, then open the app from Applications.", [NSString stringWithUTF8String:directory]];
        [alert addButtonWithTitle:@"OK"];
        [NSApp activateIgnoringOtherApps:YES];
        [alert runModal];
    }
}

int shiftbox_offer_install(const char *destination) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSAlert *alert = [[NSAlert alloc] init];
        alert.messageText = @"Upgrade your previous ShiftBox Local Helper?";
        alert.informativeText = [NSString stringWithFormat:@"Replace the previous helper at %@ and open the updated app.",
                                 [NSString stringWithUTF8String:destination]];
        [alert addButtonWithTitle:@"Upgrade"];
        [[alert addButtonWithTitle:@"Cancel"] setKeyEquivalent:@"\e"];
        [NSApp activateIgnoringOtherApps:YES];
        return [alert runModal] == NSAlertFirstButtonReturn;
    }
}

void shiftbox_show_install_error(const char *message) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSAlert *alert = [[NSAlert alloc] init];
        alert.messageText = @"ShiftBox could not start the installed helper";
        alert.informativeText = [NSString stringWithUTF8String:message];
        [alert addButtonWithTitle:@"OK"];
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

int shiftbox_pid_executable(int pid, const char *expected) {
    char path[PROC_PIDPATHINFO_MAXSIZE] = {0};
    return proc_pidpath(pid, path, sizeof(path)) > 0 && strcmp(path, expected) == 0;
}
