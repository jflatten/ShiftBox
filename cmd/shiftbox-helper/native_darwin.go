//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Foundation -framework Security -framework ServiceManagement -framework LocalAuthentication
#include <Security/Security.h>
#include <stdint.h>
#include <stdlib.h>

int32_t shiftbox_keychain_read(const char *origin, int quiet, void **value, size_t *length);
int32_t shiftbox_keychain_add_slot(const char *slot, const void *value, size_t length);
int shiftbox_unregister_login(void);
int shiftbox_pid_executable(int pid, const char *expected);
int32_t shiftbox_keychain_save(const char *origin, const void *value, size_t length);
int32_t shiftbox_keychain_remove(const char *origin);
int32_t shiftbox_keychain_remove_quiet(const char *origin);
int shiftbox_login_item(int supervised, char **message);
void shiftbox_open_login_settings(void);
void shiftbox_installed_release(char **release, int *build, int *protocol, char **osVersion);
int shiftbox_offer_install(const char *destination);
void shiftbox_install_guide(const char *destination);
void shiftbox_show_install_error(const char *message);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"unsafe"
)

type nativeHelperStore struct{}

func (nativeHelperStore) Load(origin string) (helperSession, error) {
	return readMacKeychain(origin, false)
}

func readMacKeychain(origin string, quiet bool) (helperSession, error) {
	var flag C.int
	if quiet {
		flag = 1
	}
	account := C.CString(origin)
	defer C.free(unsafe.Pointer(account))
	var value unsafe.Pointer
	var length C.size_t
	status := C.shiftbox_keychain_read(account, flag, &value, &length)
	if status == C.errSecItemNotFound {
		return helperSession{}, errNoHelperCredential
	}
	if status != C.errSecSuccess {
		return helperSession{}, fmt.Errorf("read workspace credential from macOS Keychain (status %d)", status)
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
		return fmt.Errorf("save workspace credential in macOS Keychain (status %d)", status)
	}
	return nil
}

func (nativeHelperStore) Remove(origin string) error {
	account := C.CString(origin)
	defer C.free(unsafe.Pointer(account))
	status := C.shiftbox_keychain_remove(account)
	if status != C.errSecSuccess && status != C.errSecItemNotFound {
		return fmt.Errorf("remove workspace credential from macOS Keychain (status %d)", status)
	}
	return nil
}

func registerHelperLogin() error {
	return macLoginRegistration(false)
}

func macLoginRegistration(supervised bool) error {
	var flag C.int
	if supervised {
		flag = 1
	}
	var message *C.char
	result := C.shiftbox_login_item(flag, &message)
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

func offerMacInstall(destination string) bool {
	text := C.CString(destination)
	defer C.free(unsafe.Pointer(text))
	return C.shiftbox_offer_install(text) != 0
}

func showMacInstallError(err error) {
	text := C.CString(err.Error())
	defer C.free(unsafe.Pointer(text))
	C.shiftbox_show_install_error(text)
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
		return fmt.Errorf("create successor Keychain item (status %d)", status)
	}
	result, err := readMacKeychain(slot, true)
	if err != nil || result.Credential != session.Credential || result.AccountID != session.AccountID || !result.ExpiresAt.Equal(session.ExpiresAt) {
		return errors.Join(errors.New("the updated helper could not read its pairing without Keychain interaction"), removeMacUpdateSlot(slot))
	}
	return nil
}

func unregisterMacUpdateLogin() error {
	if C.shiftbox_unregister_login() != 0 {
		return errors.New("could not move the registered ShiftBox login item")
	}
	return nil
}

func macPIDHasExecutable(pid int, path string) bool {
	target := C.CString(path)
	defer C.free(unsafe.Pointer(target))
	return C.shiftbox_pid_executable(C.int(pid), target) != 0
}

func removeMacUpdateSlot(slot string) error {
	account := C.CString(slot)
	defer C.free(unsafe.Pointer(account))
	status := C.shiftbox_keychain_remove_quiet(account)
	if status != C.errSecSuccess && status != C.errSecItemNotFound {
		return fmt.Errorf("remove retired Keychain item (status %d)", status)
	}
	return nil
}
