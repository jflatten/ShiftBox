//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework AppKit
#include <stdint.h>
#include <stdlib.h>
void shiftbox_first_connect(const char *origin);
int shiftbox_menu_run(uintptr_t handle);
void shiftbox_menu_refresh(uintptr_t handle);
void shiftbox_menu_stop(uintptr_t handle);
int shiftbox_menu_confirm(uintptr_t request, int move, const char *from, const char *to);
void shiftbox_menu_cancel_confirm(uintptr_t request);
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"runtime/cgo"
	"strings"
	"unsafe"
)

// AppKit must run on the OS startup thread. Headless commands never initialize NSApplication.
func init() { runtime.LockOSThread() }

type macMenuCommand string

type macMenu struct {
	ctx     context.Context
	model   *helperMenuState
	actions func(context.Context, macMenuCommand, string)
	ready   func()
}

// Darwin's coordinator starts the full menu after loading per-user state.
func startHelperTray(string) (func(), error) { return func() {}, nil }

func runMacHelperUI(ctx context.Context, model *helperMenuState, actions func(context.Context, macMenuCommand, string), ready func()) error {
	menu := macMenu{ctx: ctx, model: model, actions: actions, ready: ready}
	handle := cgo.NewHandle(&menu)
	defer handle.Delete()
	id := C.uintptr_t(handle)
	model.setNotify(func() { C.shiftbox_menu_refresh(id) })
	defer model.setNotify(nil)
	stop := context.AfterFunc(ctx, func() { C.shiftbox_menu_stop(id) })
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	if C.shiftbox_menu_run(id) == 0 {
		return errors.New("ShiftBox could not create its macOS menu bar item")
	}
	return ctx.Err()
}

//export shiftboxMenuSnapshot
func shiftboxMenuSnapshot(id C.uintptr_t) *C.char {
	snapshot := cgo.Handle(id).Value().(*macMenu).model.snapshot()
	display := struct {
		helperMenuSnapshot
		LastSeenLabel string
	}{helperMenuSnapshot: snapshot}
	if !snapshot.LastSeen.IsZero() {
		display.LastSeenLabel = snapshot.LastSeen.Local().Format("Jan 2, 2006 at 3:04 PM MST")
	}
	data, err := json.Marshal(display)
	if err != nil {
		return nil
	}
	return C.CString(string(data))
}

//export shiftboxMenuAction
func shiftboxMenuAction(id C.uintptr_t, action, argument *C.char) {
	menu := cgo.Handle(id).Value().(*macMenu)
	if menu.ctx.Err() == nil {
		go menu.actions(menu.ctx, macMenuCommand(C.GoString(action)), C.GoString(argument))
	}
}

//export shiftboxMenuOriginValid
func shiftboxMenuOriginValid(value *C.char) C.int {
	if _, err := canonicalSSHOrigin(strings.TrimSpace(C.GoString(value))); err != nil {
		return 0
	}
	return 1
}

//export shiftboxMenuConfirmAllowed
func shiftboxMenuConfirmAllowed(id C.uintptr_t) C.int {
	if cgo.Handle(id).Value().(context.Context).Err() != nil {
		return 0
	}
	return 1
}

func confirmMacSwitch(ctx context.Context, from, to string) bool {
	return confirmMacMenu(ctx, 0, from, to)
}

func confirmMacMove(ctx context.Context, from, to string) bool {
	return confirmMacMenu(ctx, 1, from, to)
}

func confirmMacMenu(ctx context.Context, move C.int, from, to string) bool {
	if ctx.Err() != nil {
		return false
	}
	request := cgo.NewHandle(ctx)
	defer request.Delete()
	id := C.uintptr_t(request)
	stop := context.AfterFunc(ctx, func() { C.shiftbox_menu_cancel_confirm(id) })
	defer stop()
	a, b := C.CString(from), C.CString(to)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(b))
	return C.shiftbox_menu_confirm(id, move, a, b) != 0 && ctx.Err() == nil
}

//export shiftboxMenuReady
func shiftboxMenuReady(id C.uintptr_t) {
	menu := cgo.Handle(id).Value().(*macMenu)
	if menu.ready != nil {
		go menu.ready()
	}
}

func showMacFirstConnect(origin string) {
	value := C.CString(origin)
	defer C.free(unsafe.Pointer(value))
	C.shiftbox_first_connect(value)
}
