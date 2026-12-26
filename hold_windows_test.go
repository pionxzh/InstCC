package main

import (
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Opt-in black-box test of the running InstCC instance. Only inject keys
// into our own native EDIT control. Never launch this test in unattended CI.
func TestHeldCtrlInEdit(t *testing.T) {
	if os.Getenv("INSTCC_DESKTOP_TEST") != "1" {
		t.Skip("requires InstCC and an interactive desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst, _, _ := user.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(wide(class))), 0)
	if inst == 0 {
		t.Fatal("start InstCC first")
	}
	if !compatibleKeys() || keyDown(0x11) || keyDown(0x26) || keyDown(0x28) {
		t.Fatal("keyboard in use")
	}
	instance, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	const original = "繁體中文測試"
	const simplified = "繁体中文测试"
	create := user.NewProc("CreateWindowExW")
	h, _, e := create.Call(0x40000, uintptr(unsafe.Pointer(wide("EDIT"))), uintptr(unsafe.Pointer(wide(original))), 0x90c00004, 110, 110, 350, 94, 0, 0, instance, 0)
	if h == 0 {
		t.Fatal(e)
	}
	defer user.NewProc("DestroyWindow").Call(h)
	user.NewProc("ShowWindow").Call(h, 5)
	user.NewProc("SetForegroundWindow").Call(h)
	user.NewProc("SetFocus").Call(h)
	peek := user.NewProc("PeekMessageW")
	translate := user.NewProc("TranslateMessage")
	dispatch := user.NewProc("DispatchMessageW")
	getText := user.NewProc("GetWindowTextW")
	var buf [64]uint16
	text := func() string {
		getText.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		return windows.UTF16ToString(buf[:])
	}
	// Both synchronous replacements can arrive inside one PeekMessage call.
	// Capture them in the test control's own window procedure.
	var changes []string
	var previous uintptr
	setProc := user.NewProc("SetWindowLongPtrW")
	callProc := user.NewProc("CallWindowProcW")
	proc := syscall.NewCallback(func(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
		r, _, _ := callProc.Call(previous, hwnd, uintptr(msg), w, l)
		if msg == 0xc2 {
			changes = append(changes, text())
		}
		return r
	})
	previous, _, _ = setProc.Call(h, ^uintptr(3), proc)
	if previous == 0 {
		t.Fatal("test edit procedure unavailable")
	}
	defer setProc.Call(h, ^uintptr(3), previous)
	pump := func() {
		var m message
		for {
			more, _, _ := peek.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
			if more == 0 {
				break
			}
			translate.Call(uintptr(unsafe.Pointer(&m)))
			dispatch.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	wait := func(ms int) {
		deadline := time.Now().Add(time.Duration(ms) * time.Millisecond)
		for time.Now().Before(deadline) {
			pump()
			time.Sleep(time.Millisecond)
		}
		pump()
	}
	wait(60)
	if currentFocus().control != h && os.Getenv("INSTCC_FOCUS_WAIT") == "1" {
		t.Log("waiting for test window activation")
		end := time.Now().Add(35 * time.Second)
		for currentFocus().control != h && time.Now().Before(end) {
			wait(40)
		}
	}
	target := currentFocus()
	if target.control != h || target.pid != uint32(os.Getpid()) || text() != original {
		t.Fatal("test edit not focused")
	}
	send := func(events ...input) {
		if !target.valid() || !compatibleKeys() {
			t.Fatal("lost focus")
		}
		n, _, _ := sendInput.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(events[0]))
		if n != uintptr(len(events)) {
			t.Fatal("incomplete test input")
		}
	}
	key := func(vk uint16, flags uint32) input { return input{kind: 1, key: keyboard{vk: vk, flags: flags}} }
	up := []input{key(0x26, 1), key(0x26, 3)}
	down := []input{key(0x28, 1), key(0x28, 3)}
	for _, ctrl := range []uint16{0xa2, 0xa3} {
		for _, mode := range []string{"spaced", "back-to-back", "release-after-down"} {
			fast := mode != "spaced"
			earlyRelease := mode == "release-after-down"
			func() {
				if keyDown(0x11) || text() != original {
					t.Fatal("unexpected initial state")
				}
				flags := uint32(0)
				if ctrl == 0xa3 {
					flags = 1
				}
				send(key(ctrl, flags))
				release := key(ctrl, flags|2)
				released := false
				defer func() {
					if !released {
						sendInput.Call(1, uintptr(unsafe.Pointer(&release)), unsafe.Sizeof(release))
					}
				}()
				wait(16)
				held := func() bool { return keyDown(0x11) && keyDown(uintptr(ctrl)) }
				if !held() {
					t.Fatal("Ctrl down not registered")
				}
				// Also exercise the clipboard shortcut path used by other apps.
				// The test edit has no selection, so Ctrl+C must leave it alone
				// and Windows must still recognize the following two hotkeys.
				if err := target.chord("C", sequence()); err != nil {
					t.Fatal(err)
				}
				wait(15)
				if !held() || text() != original {
					t.Fatal("shortcut interrupted held Ctrl")
				}
				changes = nil
				seen := false
				start := time.Now()
				if earlyRelease {
					send(append(append(up, down...), release)...)
					released = true
				} else if fast {
					send(append(up, down...)...)
				} else {
					send(up...)
				}
				// Observe each dispatched paste, including two very closely spaced edits.
				for time.Since(start) < 1600*time.Millisecond {
					pump()
					if !earlyRelease && !held() {
						t.Fatalf("Ctrl %x released by conversion", ctrl)
					}
					if !target.valid() {
						t.Fatal("lost test edit")
					}
					if !seen && len(changes) > 0 && changes[0] == simplified {
						seen = true
						if !fast {
							wait(380)
							if !held() {
								t.Fatal("Ctrl lost before second arrow")
							}
							send(down...)
						}
					}
					if seen && text() == original {
						break
					}
					time.Sleep(time.Millisecond)
				}
				wait(320)
				t.Logf("ctrl=%x mode=%s first=%t final=%t held=%t", ctrl, mode, seen, text() == original, held())
				if !seen || len(changes) != 2 || changes[1] != original || text() != original || held() == earlyRelease {
					t.Fatal("held Ctrl round trip failed")
				}
			}()
			wait(60)
			if keyDown(0x11) {
				t.Fatal("Ctrl remained down")
			}
		}
	}
}
