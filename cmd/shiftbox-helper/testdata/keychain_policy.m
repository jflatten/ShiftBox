// Check the real Security.framework policy in a disposable process. Building
// a query must disable UI before the first call that could access a credential.
#import "../native_darwin.m"

// A Keychain policy probe must never enter the interactive pairing bridge.
void shiftboxAuthCompleted(uintptr_t request, char *callback, int status) {
    abort();
}

int main(void) {
    @autoreleasepool {
        NSDictionary *query = helper_query("unit-test-slot");
        if (query == nil) {
            // A sandbox can deny the process policy call. The helper must then
            // refuse the query before reaching SecItemCopyMatching.
            void *unused = NULL;
            size_t size = 0;
            return shiftbox_keychain_read("unit-test-slot", &unused, &size) == errSecInteractionNotAllowed ? 0 : 1;
        }
        Boolean allowed = true;
        if (SecKeychainGetUserInteractionAllowed(&allowed) != errSecSuccess || allowed) {
            fprintf(stderr, "file-based login Keychain interaction is enabled\n");
            return 1;
        }
        LAContext *context = query[(__bridge id)kSecUseAuthenticationContext];
        if (!context.interactionNotAllowed) {
            fprintf(stderr, "Keychain query allows authentication UI\n");
            return 1;
        }
        return 0;
    }
}
