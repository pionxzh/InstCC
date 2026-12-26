package main

import (
	"bytes"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// isolatedClipboard moves the process to a private window station, which has
// its own clipboard, so the interactive user's clipboard is never touched.
func isolatedClipboard(t *testing.T) uintptr {
	t.Helper()
	runtime.LockOSThread() // Never unlocked: the thread stays bound to the private desktop.
	// Windows gives every unnamed station of a sign-in session the same name,
	// so test processes running at the same time share one. Take turns.
	turn, err := windows.CreateMutex(nil, false, wide(`Local\InstCC.TestClipboard`))
	if turn == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(turn) })
	switch state, err := windows.WaitForSingleObject(turn, 30_000); state {
	case windows.WAIT_OBJECT_0, windows.WAIT_ABANDONED:
	default:
		t.Fatalf("another test is using the clipboard: %v", err)
	}
	t.Cleanup(func() { windows.ReleaseMutex(turn) })
	getStation := user.NewProc("GetProcessWindowStation")
	setStation := user.NewProc("SetProcessWindowStation")
	const allAccess = 0x10000000 // GENERIC_ALL
	original, _, _ := getStation.Call()
	station, _, err := user.NewProc("CreateWindowStationW").Call(0, 0, allAccess, 0)
	if station == 0 || station == original {
		t.Skipf("no private window station: %v", err)
	}
	if ok, _, err := setStation.Call(station); ok == 0 {
		t.Skipf("cannot enter private window station: %v", err)
	}
	t.Cleanup(func() { setStation.Call(original) })
	if now, _, _ := getStation.Call(); now != station {
		t.Fatal("still on the interactive window station")
	}
	desktop, _, err := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(wide("InstCCTest"))), 0, 0, 0, allAccess, 0)
	if desktop == 0 {
		t.Fatal(err)
	}
	if ok, _, err := user.NewProc("SetThreadDesktop").Call(desktop); ok == 0 {
		t.Fatal(err)
	}
	// The real window procedure, so that delayed formats are rendered.
	wc := windowClass{proc: syscall.NewCallback(callback), name: wide("InstCC.Test")}
	user.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc)))
	const messageOnly = ^uintptr(2) // HWND_MESSAGE
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(wide("InstCC.Test"))), 0, 0, 0, 0, 0, 0, messageOnly, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { user.NewProc("DestroyWindow").Call(hwnd) })
	return hwnd
}

func bitmapData(width, height int) []byte {
	data := make([]byte, 40+width*height*4)
	header := (*[10]uint32)(unsafe.Pointer(&data[0]))
	header[0], header[1], header[2], header[3] = 40, uint32(width), uint32(height), 1|32<<16
	for i := 40; i < len(data); i += 997 {
		data[i] = byte(i)
	}
	return data
}

func TestBackupKeepsWhatItCan(t *testing.T) {
	hwnd := isolatedClipboard(t)
	const (
		dib      = 8
		enhanced = 14
		private  = 0x201
	)
	text := utfBytes("原本的內容\x00")
	name, _, _ := registerFormat.Call(uintptr(unsafe.Pointer(wide("InstCC.TestFormat"))))
	type item struct {
		format uintptr
		data   []byte // Nil offers the format without being able to render it.
	}
	for _, tc := range []struct {
		name  string
		items []item
		keep  []uintptr // Formats whose bytes must survive. None means an empty clipboard.
	}{
		{"text", []item{{unicodeText, text}}, []uintptr{unicodeText}},
		{"empty", nil, nil},
		{"metafile", []item{{enhanced, nil}}, nil},
		{"metafile and text", []item{{enhanced, nil}, {unicodeText, text}}, []uintptr{unicodeText}},
		{"private format and text", []item{{private, text}, {unicodeText, text}}, []uintptr{unicodeText}},
		{"unavailable format and text", []item{{name, nil}, {unicodeText, text}}, []uintptr{unicodeText}},
		{"two-screen image", []item{{dib, bitmapData(5120, 1440)}}, []uintptr{dib}},
		{"oversized image", []item{{dib, bitmapData(5120, 4320)}}, nil},
		{"oversized image and text", []item{{dib, bitmapData(5120, 4320)}, {unicodeText, text}}, []uintptr{unicodeText}},
	} {
		// No t.Run: it switches threads, and only this one can answer the
		// clipboard messages sent to hwnd.
		func() {
			err := withClipboard(hwnd, func() error {
				emptyClipboard.Call()
				for _, it := range tc.items {
					var h uintptr
					if it.format == enhanced {
						gdi := windows.NewLazySystemDLL("gdi32.dll")
						dc, _, _ := gdi.NewProc("CreateEnhMetaFileW").Call(0, 0, 0, 0)
						h, _, _ = gdi.NewProc("CloseEnhMetaFile").Call(dc)
					} else if it.data != nil {
						b, err := clone(it.format, it.data)
						if err != nil {
							return err
						}
						h = b.handle
					}
					setData.Call(it.format, h)
				}
				return nil
			})
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			saved, seq, err := backup(hwnd)
			if err != nil {
				t.Fatalf("%s: backup blocked the conversion: %v", tc.name, err)
			}
			defer saved.free()
			if seq != sequence() {
				t.Errorf("%s: stale sequence number", tc.name)
			}
			err = withClipboard(hwnd, func() error {
				// Stand in for the text that a conversion leaves behind.
				emptyClipboard.Call()
				b, err := clone(unicodeText, utfBytes("轉換用\x00"))
				if err != nil {
					return err
				}
				setData.Call(b.format, b.handle)
				if err := saved.install(); err != nil {
					return err
				}
				got := formats()
				if len(tc.keep) == 0 && len(got) != 0 {
					t.Errorf("%s: clipboard not cleared: %v", tc.name, got)
				}
				for _, it := range tc.items {
					if !slices.Contains(tc.keep, it.format) {
						if slices.Contains(got, it.format) {
							t.Errorf("%s: format %d unexpectedly present", tc.name, it.format)
						}
						continue
					}
					if err := readBlock(it.format, maxBackup, func(data []byte) error {
						if !bytes.HasPrefix(data, it.data) {
							t.Errorf("%s: format %d changed", tc.name, it.format)
						}
						return nil
					}); err != nil {
						t.Errorf("%s: format %d lost: %v", tc.name, it.format, err)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
		}()
	}
}
