package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmHotkey  = 0x312
	wmTray    = 0x8001
	wmClose   = 0x10
	wmDestroy = 2
	class     = "InstCC.TrayWindow"
	help      = "Ctrl + ↑　繁轉簡\r\nCtrl + ↓　簡轉繁\r\n\r\n有選取時只轉換選取範圍。未選取時會嘗試全選。\r\n請在文字輸入框中使用。復原由原應用程式處理。"
)

var (
	wndProc        = user.NewProc("DefWindowProcW")
	post           = user.NewProc("PostMessageW")
	registerKey    = user.NewProc("RegisterHotKey")
	unregisterKey  = user.NewProc("UnregisterHotKey")
	notify         = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	taskbarCreated uintptr
	debug          = flag.Bool("debug", false, "Print status without recording text")
	exit           = flag.Bool("exit", false, "Exit a running instance of InstCC")
)

func wide(s string) *uint16      { return windows.StringToUTF16Ptr(s) }
func str(dst []uint16, s string) { copy(dst, windows.StringToUTF16(s)) }
func trace(s string) {
	if *debug {
		fmt.Fprintln(os.Stderr, s)
	}
}

type windowClass struct {
	style                              uint32
	proc                               uintptr
	classExtra, winExtra               int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
}
type point struct{ x, y int32 }
type message struct {
	hwnd    uintptr
	id      uint32
	wp, lp  uintptr
	stamp   uint32
	pt      point
	private uint32
}
type trayData struct {
	size                uint32
	hwnd                uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	timeout             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                windows.GUID
	balloon             uintptr
}

var tray trayData

func showTray() bool {
	tray.flags = 1 | 2 | 4
	ok, _, _ := notify.Call(0, uintptr(unsafe.Pointer(&tray)))
	return ok != 0
}
func warn(err error) {
	trace(err.Error())
	n := tray
	n.flags = 0x10
	n.infoFlags = 2 | 0x10
	str(n.title[:], "InstCC")
	str(n.info[:], err.Error())
	notify.Call(1, uintptr(unsafe.Pointer(&n)))
}
func makeIcon() uintptr {
	// The two arrows match the hotkeys. Use a 32-bit premultiplied DIB.
	var pixels [32 * 32]uint32
	var mask [128]byte
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			dx, dy := max(0, 6-min(x, 31-x)), max(0, 6-min(y, 31-y))
			if dx*dx+dy*dy > 36 {
				continue
			}
			color := uint32(0xff13354a)
			u, v := x, y
			fg := uint32(0xff68e6c2)
			if x >= 16 {
				u, v = 31-x, 31-y
				fg = 0xfff3f8ff
			}
			if (v >= 6 && v <= 12 && max(u-9, 9-u) <= v-6) || (u >= 8 && u <= 10 && v > 12 && v <= 24) {
				color = fg
			}
			pixels[(31-y)*32+x] = color
		}
	}
	icon, _, _ := user.NewProc("CreateIcon").Call(0, 32, 32, 1, 32, uintptr(unsafe.Pointer(&mask[0])), uintptr(unsafe.Pointer(&pixels[0])))
	return icon
}
func menu(hwnd uintptr) {
	var pt point
	user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
	m, _, _ := user.NewProc("CreatePopupMenu").Call()
	defer user.NewProc("DestroyMenu").Call(m)
	add := user.NewProc("AppendMenuW")
	add.Call(m, 1, 0, uintptr(unsafe.Pointer(wide("InstCC　繁簡轉換"))))
	add.Call(m, 0, 1, uintptr(unsafe.Pointer(wide("快捷鍵說明"))))
	startup, startupErr := newStartupEntry()
	starts := startupErr == nil && startup.enabled()
	flags := uintptr(0)
	if starts {
		flags = 8 // MF_CHECKED
	}
	add.Call(m, flags, 3, uintptr(unsafe.Pointer(wide("開機時自動啟動"))))
	add.Call(m, 0x800, 0, 0)
	add.Call(m, 0, 2, uintptr(unsafe.Pointer(wide("結束 InstCC"))))
	user.NewProc("SetForegroundWindow").Call(hwnd)
	cmd, _, _ := user.NewProc("TrackPopupMenu").Call(m, 0x102, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	post.Call(hwnd, 0, 0, 0)
	switch cmd {
	case 1:
		windows.MessageBox(windows.HWND(hwnd), wide(help), wide("InstCC"), 0x40)
	case 2:
		post.Call(hwnd, wmClose, 0, 0)
	case 3:
		if startupErr == nil {
			startupErr = startup.set(!starts)
		}
		if startupErr != nil {
			warn(fmt.Errorf("無法變更開機啟動設定：%w", startupErr))
		}
	}
}

func callback(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
	switch msg {
	case 0x0305: // WM_RENDERFORMAT
		if w == unicodeText {
			renderText(hwnd)
		}
		return 0
	case 0x031d: // WM_CLIPBOARDUPDATE
		select {
		case clipboardUpdate <- struct{}{}:
		default:
		}
		return 0
	case wmTray:
		if l == 0x205 || l == 0x202 {
			menu(hwnd)
		}
		return 0
	case wmDestroy:
		user.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	if uintptr(msg) == taskbarCreated && taskbarCreated != 0 {
		showTray()
		return 0
	}
	v, _, _ := wndProc.Call(hwnd, uintptr(msg), w, l)
	return v
}
func run() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if *exit {
		h, _, _ := user.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(wide(class))), 0)
		if h != 0 {
			post.Call(h, wmClose, 0, 0)
		}
		return nil
	}
	c, err := newConverter()
	if err != nil {
		return err
	}
	instance, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	wc := windowClass{proc: syscall.NewCallback(callback), instance: instance, name: wide(class)}
	atom, _, e := user.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return e
	}
	hwnd, _, e := user.NewProc("CreateWindowExW").Call(0, atom, uintptr(unsafe.Pointer(wide("InstCC"))), 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		return e
	}
	defer user.NewProc("DestroyWindow").Call(hwnd)
	for i, key := range []uintptr{0x26, 0x28} {
		id := uintptr(i + 1)
		if ok, _, _ := registerKey.Call(hwnd, id, 0x4002, key); ok == 0 {
			return errors.New("Ctrl + ↑ 或 Ctrl + ↓ 已被占用。請先結束 InstGB5 或其他使用相同快捷鍵的程式。")
		}
		defer unregisterKey.Call(hwnd, id)
	}
	taskbarCreated, _, _ = user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	tray = trayData{size: uint32(unsafe.Sizeof(tray)), hwnd: hwnd, id: 1, callback: wmTray, icon: makeIcon()}
	str(tray.tip[:], "InstCC　Ctrl + ↑ 繁轉簡　Ctrl + ↓ 簡轉繁")
	defer user.NewProc("DestroyIcon").Call(tray.icon)
	if tray.icon == 0 || !showTray() {
		return errors.New("無法建立 InstCC 系統匣圖示")
	}
	defer notify.Call(2, uintptr(unsafe.Pointer(&tray)))
	startAutomation()
	user.NewProc("AddClipboardFormatListener").Call(hwnd)
	defer user.NewProc("RemoveClipboardFormatListener").Call(hwnd)
	trace("ready")
	var m message
	get := user.NewProc("GetMessageW")
	dispatch := user.NewProc("DispatchMessageW")
	// Windows synchronously notifies the previous owner on EmptyClipboard.
	// Keep pumping messages while the editor copies into our clipboard.
	const finished = 0x8002
	result := make(chan error, 1)
	var queue hotkeyQueue
	quitting := false
	start := func(job press) {
		trace("hotkey")
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			result <- c.apply(hwnd, job.dir, job.target, job.at)
			post.Call(hwnd, finished, 0, 0)
		}()
	}
	for {
		r, _, e := get.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) < 0 {
			return e
		}
		if r == 0 {
			return nil
		}
		if m.id == wmHotkey && (m.wp == 1 || m.wp == 2) {
			if !quitting {
				job := press{direction(m.wp), currentFocus(), time.Now()}
				if queue.push(job) {
					start(job)
				}
			}
			continue
		}
		if m.id == wmClose && queue.busy() {
			quitting = true
			continue
		}
		if m.id == finished {
			select {
			case err := <-result:
				if quitting {
					return nil
				}
				if err != nil {
					warn(err)
				} else {
					trace("done")
				}
				if queue.finish(err == nil, currentFocus(), time.Now()) {
					start(queue.active)
				}
			default:
			}
			continue
		}
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}
func main() {
	flag.Parse()
	if err := run(); err != nil {
		if *debug {
			trace(err.Error())
		} else {
			windows.MessageBox(0, wide(err.Error()), wide("InstCC"), 0x10)
		}
		os.Exit(1)
	}
}
