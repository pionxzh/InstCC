package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	guiInfo   = user.NewProc("GetGUIThreadInfo")
	asyncKey  = user.NewProc("GetAsyncKeyState")
	sendInput = user.NewProc("SendInput")
	className = user.NewProc("GetClassNameW")
	getStyle  = user.NewProc("GetWindowLongW")
	errFocus  = errors.New("輸入焦點已變更，已取消轉換")
)

type guiThread struct {
	size, flags                               uint32
	active, focus, capture, menu, move, caret uintptr
	rect                                      [4]int32
}
type focus struct {
	window, control            uintptr
	pid                        uint32
	code, edit, plainEdit, web bool
}

func pidOf(hwnd uintptr) uint32 {
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid)
	return pid
}
func currentFocus() focus {
	var g guiThread
	g.size = uint32(unsafe.Sizeof(g))
	if ok, _, _ := guiInfo.Call(0, uintptr(unsafe.Pointer(&g))); ok == 0 || g.focus == 0 || g.flags&0x1e != 0 {
		return focus{}
	}
	return focus{window: g.active, control: g.focus, pid: pidOf(g.active)}
}
func (f focus) valid() bool {
	now := currentFocus()
	return f.window != 0 && f.window == now.window && f.control == now.control && f.pid == now.pid
}
func (f *focus) check() error {
	blocked := errors.New("請先將游標放在可編輯的文字輸入框")
	if f.window == 0 || f.pid == 0 {
		return blocked
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, f.pid)
	if err != nil {
		return blocked
	}
	defer windows.CloseHandle(handle)
	buf := make([]uint16, windows.MAX_PATH*2)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(handle, 0, &buf[0], &n) != nil {
		return blocked
	}
	app := strings.ToLower(filepath.Base(windows.UTF16ToString(buf)))
	switch app {
	case "cmd.exe", "powershell.exe", "pwsh.exe", "windowsterminal.exe", "conhost.exe", "wezterm-gui.exe", "mintty.exe", "alacritty.exe", "1password.exe", "keepass.exe", "keepassxc.exe", "bitwarden.exe", "credentialuibroker.exe", "logonui.exe":
		return blocked
	case "code.exe", "code - insiders.exe", "cursor.exe", "vscodium.exe", "windsurf.exe":
		f.code = true
	}
	if ok, _, _ := className.Call(f.control, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); ok == 0 {
		return blocked
	}
	name := strings.ToLower(windows.UTF16ToString(buf))
	f.web = webClass(name)
	if strings.HasPrefix(name, "edit") || strings.HasPrefix(name, "richedit") {
		f.edit = name == "edit" || strings.HasPrefix(name, "richedit")
		if name == "edit" {
			unicode, _, _ := user.NewProc("IsWindowUnicode").Call(f.control)
			f.plainEdit = unicode != 0
		}
		style, _, _ := getStyle.Call(f.control, 0xfffffff0)
		if style&(0x20|0x800) != 0 {
			return blocked
		}
	}
	if name == "consolewindowclass" || name == "syslistview32" || name == "systreeview32" || name == "directuihwnd" || name == "shell_traywnd" {
		return blocked
	}
	return nil
}

// webClass matches Chromium, including Electron and WebView2, and Firefox.
func webClass(name string) bool {
	return strings.HasPrefix(name, "chrome_") || name == "mozillawindowclass"
}

// settle is how long to wait between the copy and the paste. Some web editors
// track the selection themselves and update it on a timer after Ctrl+A. A paste
// before that goes to the old caret position and leaves the original text in
// place. Bilibili's comment box takes 20 ms.
// The VS Code editor needs no wait.
func (f focus) settle(whole, editor bool) time.Duration {
	if f.web && whole && !editor {
		return 60 * time.Millisecond
	}
	return 0
}

func keyDown(vk uintptr) bool {
	s, _, _ := asyncKey.Call(vk)
	return s&0x8000 != 0
}

func compatibleKeys() bool {
	for _, vk := range []uintptr{0x10, 0x12, 0x5b, 0x5c, 1, 2} {
		if keyDown(vk) {
			return false
		}
	}
	return true
}

// INPUT is a tagged union. Its payload must fit MOUSEINPUT even for keyboard events.
type keyboard struct {
	vk, scan     uint16
	flags, stamp uint32
	extra        uintptr
}
type input struct {
	kind    uint32
	key     keyboard
	padding [8]byte
}

func chords(keys string) []input {
	ctrl := keyboard{vk: 0xa2}
	batch := make([]input, 1, 2+2*len(keys))
	batch[0] = input{kind: 1, key: ctrl}
	for _, key := range keys {
		batch = append(batch, input{kind: 1, key: keyboard{vk: uint16(key)}}, input{kind: 1, key: keyboard{vk: uint16(key), flags: 2}})
	}
	ctrl.flags |= 2
	return append(batch, input{kind: 1, key: ctrl})
}

// A synthetic Ctrl-up on either side can interrupt Windows hotkey recognition
// even when the user's other Ctrl is still down. Borrow the held modifier.
func withCtrlState(batch []input, held bool) []input {
	if held && len(batch) >= 4 && batch[0].key.vk == 0xa2 {
		return batch[1 : len(batch)-1]
	}
	return batch
}

func (f focus) chord(keys string, seq uintptr) error {
	if *debug {
		trace("command=" + keys)
	}
	return f.send(seq, chords(keys))
}

// An unchanged document must not be left fully selected by our own Ctrl+A:
// the next keystroke could overwrite it. Right collapses the selection.
func (f focus) collapse(seq uintptr) error {
	return f.send(seq, []input{
		{kind: 1, key: keyboard{vk: 0x27, flags: 1}},
		{kind: 1, key: keyboard{vk: 0x27, flags: 3}},
	})
}

func (f focus) send(seq uintptr, batch []input) error {
	if len(batch) == 0 || !f.valid() || !compatibleKeys() {
		return errFocus
	}
	if sequence() != seq {
		return errChanged
	}
	// Sample at dispatch, after all focus and clipboard calls. Ctrl may have
	// been released between copy and paste.
	batch = withCtrlState(batch, keyDown(0x11))
	n, _, _ := sendInput.Call(uintptr(len(batch)), uintptr(unsafe.Pointer(&batch[0])), unsafe.Sizeof(batch[0]))
	if n != uintptr(len(batch)) {
		if n > 0 {
			for i := int(n); i < len(batch); i++ {
				if batch[i].key.flags&2 != 0 {
					sendInput.Call(1, uintptr(unsafe.Pointer(&batch[i])), unsafe.Sizeof(batch[0]))
				}
			}
		}
		return errors.New("應用程式未接受鍵盤輸入")
	}
	return nil
}

var clipboardUpdate = make(chan struct{}, 1)

func (f focus) copyText(hwnd uintptr, seq *uintptr, whole, probe bool) (copyResult, error) {
	t0 := time.Now()
	keys := "C"
	if whole && f.edit {
		// Some native EDIT controls ignore Ctrl+A, even in multiline mode.
		if !f.valid() || !compatibleKeys() {
			return copyResult{}, errFocus
		}
		if sequence() != *seq {
			return copyResult{}, errChanged
		}
		const emSetSel = 0xb1
		ok, _, _ := user.NewProc("SendMessageTimeoutW").Call(f.control, emSetSel, 0, ^uintptr(0), 2, 100, 0)
		if ok == 0 {
			return copyResult{}, errors.New("無法選取輸入框文字")
		}
	} else if whole {
		keys = "AC"
	}
	if err := f.chord(keys, *seq); err != nil {
		return copyResult{}, err
	}
	if *debug {
		trace(fmt.Sprintf("copy input took %v", time.Since(t0)))
	}
	limit := 600 * time.Millisecond
	if probe {
		limit = 110 * time.Millisecond
	}
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	poll := time.NewTicker(12 * time.Millisecond)
	defer poll.Stop()
	for {
		if sequence() != *seq {
			if *debug {
				trace(fmt.Sprintf("clipboard changed after %v", time.Since(t0)))
			}
			return copiedText(hwnd, f, seq)
		}
		if !f.valid() {
			return copyResult{}, errFocus
		}
		select {
		case <-clipboardUpdate:
		case <-poll.C:
		case <-deadline.C:
			if sequence() != *seq {
				return copiedText(hwnd, f, seq)
			}
			if !probe {
				return copyResult{}, errors.New("未收到複製結果，已取消轉換")
			}
			return copyResult{}, nil
		}
	}
}

func (c *converter) apply(hwnd uintptr, dir direction, f focus, started time.Time) (err error) {
	if err = f.check(); err != nil {
		return err
	}
	if !compatibleKeys() {
		return errFocus
	}
	if f.plainEdit {
		return c.convertEdit(f, dir)
	}
	mode := f.selection()
	if *debug {
		trace(fmt.Sprintf("selection=%d after %v", mode, time.Since(started)))
	}
	switch mode {
	case protected:
		return errors.New("密碼欄不支援轉換")
	case multiple:
		return errors.New("請只選取一個連續範圍")
	}
	if !f.valid() {
		return errFocus
	}
	original, seq, err := backup(hwnd)
	if *debug {
		trace(fmt.Sprintf("backup complete after %v", time.Since(started)))
	}
	if err != nil {
		return err
	}
	defer original.free()
	first := seq
	d := &delivery{read: make(chan uint32, 1)}
	defer d.close()
	offered := false
	defer func() {
		if seq == first {
			return
		}
		restoreErr := withClipboard(hwnd, func() error {
			// Rendering delayed text changes the sequence but not ownership.
			// Never restore over data copied by someone else.
			if offered {
				if owner, _, _ := getOwner.Call(); owner != hwnd {
					return nil
				}
			} else if sequence() != seq {
				return nil
			}
			return original.install()
		})
		if restoreErr != nil {
			err = fmt.Errorf("剪貼簿還原失敗：%w", restoreErr)
		}
	}()
	whole := mode == caret
	result, err := f.copyText(hwnd, &seq, whole, mode == unknown)
	if err != nil {
		return err
	}
	// The editor knows best whether anything was selected.
	if !whole && (result.emptySelection || mode == unknown && result.text == "") {
		whole = true
		result, err = f.copyText(hwnd, &seq, true, false)
		if err != nil {
			return err
		}
	}
	copied := time.Now()
	if result.emptySelection || result.text == "" {
		return errors.New("沒有可轉換的文字")
	}
	out, err := c.convert(result.text, dir)
	if *debug {
		trace(fmt.Sprintf("converted after %v", time.Since(started)))
	}
	if err == nil && out == result.text {
		trace("unchanged")
		if whole {
			return f.collapse(seq)
		}
		return nil
	}
	if err != nil {
		return err
	}
	paste, err := replacement(out, c.convertStyled(result.styled, dir))
	if err != nil {
		return err
	}
	defer paste.free()
	// Focus and clipboard are checked again after the wait.
	time.Sleep(f.settle(whole, result.editor) - time.Since(copied))
	err = withClipboard(hwnd, func() error {
		if !f.valid() {
			return errFocus
		}
		if sequence() != seq {
			trace("changed before replacement")
			return errChanged
		}
		e := d.offer(paste)
		offered = true
		seq = sequence()
		return e
	})
	if err != nil {
		return err
	}
	// Windows can synthesize ANSI text and locale formats on CloseClipboard.
	// Only adopt that new sequence while our window still owns the data.
	seq = sequence()
	if owner, _, _ := getOwner.Call(); owner != hwnd {
		seq = first
		return errChanged
	}
	if err = f.chord("V", seq); err != nil {
		return err
	}
	if *debug {
		trace(fmt.Sprintf("paste dispatched after %v", time.Since(started)))
	}
	d.await(f.pid)
	if *debug {
		trace(fmt.Sprintf("paste wait complete after %v", time.Since(started)))
	}
	return nil
}
