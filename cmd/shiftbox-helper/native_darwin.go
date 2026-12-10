//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Foundation -framework Security -framework ServiceManagement -framework LocalAuthentication -framework AuthenticationServices
#include <Security/Security.h>
#include <stdint.h>
#include <stdlib.h>

int shiftbox_begin_auth(uintptr_t handle, const char *target);
void shiftbox_cancel_auth(uintptr_t handle);
int32_t shiftbox_keychain_read(const char *origin, void **value, size_t *length);
int32_t shiftbox_keychain_add_slot(const char *slot, const void *value, size_t length);
int shiftbox_unregister_login(void);
int shiftbox_pid_maps_executable(int pid, const char *expected);
int shiftbox_pid_bundle(int pid, const char *expected);
int shiftbox_pid_executable(int pid, const char *expected);
int32_t shiftbox_keychain_save(const char *origin, const void *value, size_t length);
int32_t shiftbox_keychain_remove(const char *origin);
int shiftbox_login_item(int supervised, int repair, char **message);
void shiftbox_open_login_settings(void);
void shiftbox_installed_release(char **release, int *build, int *protocol, char **osVersion);
void shiftbox_install_guide(const char *destination);
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime/cgo"
	"unsafe"
)

type nativeHelperStore struct{}

func (nativeHelperStore) Load(origin string) (helperSession, error) {
	return readMacKeychain(origin)
}

func macKeychainError(operation string, status C.int32_t) error {
	switch status {
	case C.errSecInteractionNotAllowed, C.errSecAuthFailed, C.errSecUserCanceled:
		return fmt.Errorf("%s: %w (status %d)", operation, errMacKeychainAccess, status)
	default:
		return fmt.Errorf("%s (status %d)", operation, status)
	}
}

func readMacKeychain(origin string) (helperSession, error) {
	account := C.CString(origin)
	defer C.free(unsafe.Pointer(account))
	var value unsafe.Pointer
	var length C.size_t
	status := C.shiftbox_keychain_read(account, &value, &length)
	if status == C.errSecItemNotFound {
		return helperSession{}, errNoHelperCredential
	}
	if status != C.errSecSuccess {
		return helperSession{}, macKeychainError("read workspace credential from macOS Keychain", status)
	}
	defer C.free(value)
	// The native bridge rejects oversized values and returns owned memory.
	data := unsafe.Slice((*byte)(value), int(length))
	defer clear(data)
	var session helperSession
	if err := json.Unmarshal(data, &session); err != nil {
		return helperSession{}, errors.New("invalid scoped workspace credential in macOS Keychain")
	}
	return session, nil
}

func (nativeHelperStore) Save(origin string, session helperSession) error {
	data, err := json.Marshal(session)
	if err != nil {
		return err
	}
	defer clear(data)
	account := C.CString(origin)
	defer C.free(unsafe.Pointer(account))
	status := C.shiftbox_keychain_save(account, unsafe.Pointer(unsafe.SliceData(data)), C.size_t(len(data)))
	if status != C.errSecSuccess {
		return macKeychainError("save workspace credential in macOS Keychain", status)
	}
	return nil
}

func (nativeHelperStore) Remove(origin string) error {
	account := C.CString(origin)
	defer C.free(unsafe.Pointer(account))
	status := C.shiftbox_keychain_remove(account)
	if status != C.errSecSuccess && status != C.errSecItemNotFound {
		return macKeychainError("remove workspace credential from macOS Keychain", status)
	}
	return nil
}

var errMacLoginApproval = errors.New("Enable ShiftBox Local Helper in System Settings → General → Login Items.")

func registerHelperLogin() error {
	return macLoginRegistration(false)
}

func macLoginRegistration(supervised bool) error {
	if supervised {
		return manageMacLoginRegistration(1, 0)
	}
	return manageMacLoginRegistration(0, 0)
}

func repairMacLoginRegistration() error {
	return manageMacLoginRegistration(0, 1)
}

func manageMacLoginRegistration(supervised, repair C.int) error {
	var message *C.char
	result := C.shiftbox_login_item(supervised, repair, &message)
	if result == 2 {
		return errMacLoginApproval
	}
	if message != nil {
		defer C.free(unsafe.Pointer(message))
		return errors.New(C.GoString(message))
	}
	if result != 0 {
		return errors.New("macOS did not register the ShiftBox login item")
	}
	return nil
}

func openMacLoginSettings() { C.shiftbox_open_login_settings() }

func showMacInstallGuide(destination string) {
	text := C.CString(filepath.Dir(destination))
	defer C.free(unsafe.Pointer(text))
	C.shiftbox_install_guide(text)
}

func installedMacHelperRelease() (release string, build, protocol int, osVersion string) {
	var label, version *C.char
	var b, p C.int
	C.shiftbox_installed_release(&label, &b, &p, &version)
	defer C.free(unsafe.Pointer(label))
	defer C.free(unsafe.Pointer(version))
	return C.GoString(label), int(b), int(p), C.GoString(version)
}

// The successor creates its own item under its default Keychain ACL. An
// existing item, even one with the same random slot, is never overwritten.
func saveMacUpdateSlot(slot string, session helperSession) error {
	data, err := json.Marshal(session)
	if err != nil {
		return err
	}
	defer clear(data)
	name := C.CString(slot)
	defer C.free(unsafe.Pointer(name))
	status := C.shiftbox_keychain_add_slot(name, unsafe.Pointer(unsafe.SliceData(data)), C.size_t(len(data)))
	if status != C.errSecSuccess {
		return macKeychainError("create successor Keychain item", status)
	}
	result, err := readMacKeychain(slot)
	if err != nil || result.Credential != session.Credential || result.DeviceID != session.DeviceID || result.RefreshToken != session.RefreshToken || result.PendingRefreshToken != session.PendingRefreshToken || result.AccountID != session.AccountID || !result.ExpiresAt.Equal(session.ExpiresAt) {
		return errors.Join(errors.New("the updated helper could not read its pairing without Keychain interaction"), removeMacUpdateSlot(slot))
	}
	return nil
}

func unregisterMacUpdateLogin() error {
	switch C.shiftbox_unregister_login() {
	case 0:
		return nil
	case 2:
		return errMacLoginApproval
	default:
		return errors.New("could not move the registered ShiftBox login item")
	}
}

func macPIDHasExecutable(pid int, path string) bool {
	target := C.CString(path)
	defer C.free(unsafe.Pointer(target))
	return C.shiftbox_pid_executable(C.int(pid), target) != 0
}

func macPIDMapsExecutable(pid int, path string) bool {
	target := C.CString(path)
	defer C.free(unsafe.Pointer(target))
	return C.shiftbox_pid_maps_executable(C.int(pid), target) != 0
}

func macPIDHasBundle(pid int, path string) bool {
	target := C.CString(path)
	defer C.free(unsafe.Pointer(target))
	return C.shiftbox_pid_bundle(C.int(pid), target) != 0
}

func removeMacUpdateSlot(slot string) error {
	return (nativeHelperStore{}).Remove(slot)
}

// macWebAuthenticate gives the active OS session sole ownership of its callback.
// Synchronous cancellation releases the native request before deleting its Go handle.
func macWebAuthenticate(ctx context.Context, target string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	done := make(chan macAuthResult, 1)
	handle := cgo.NewHandle(done)
	defer handle.Delete()
	id := C.uintptr_t(handle)
	link := C.CString(target)
	defer C.free(unsafe.Pointer(link))
	if C.shiftbox_begin_auth(id, link) == 0 {
		return "", errors.New("macOS could not open the pairing window; try pairing again")
	}
	select {
	case result := <-done:
		return result.callback, result.err
	case <-ctx.Done():
		C.shiftbox_cancel_auth(id)
		return "", ctx.Err()
	}
}

type macAuthResult struct {
	callback string
	err      error
}

//export shiftboxAuthCompleted
func shiftboxAuthCompleted(id C.uintptr_t, callback *C.char, status C.int) {
	result := macAuthResult{}
	switch status {
	case 0:
		result.callback = C.GoString(callback)
	case 1:
		result.err = context.Canceled
	default:
		result.err = errors.New("macOS could not complete pairing; try pairing again")
	}
	cgo.Handle(id).Value().(chan macAuthResult) <- result
}
