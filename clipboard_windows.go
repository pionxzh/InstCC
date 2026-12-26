package main

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel         = windows.NewLazySystemDLL("kernel32.dll")
	user           = windows.NewLazySystemDLL("user32.dll")
	globalAlloc    = kernel.NewProc("GlobalAlloc")
	globalFree     = kernel.NewProc("GlobalFree")
	globalLock     = kernel.NewProc("GlobalLock")
	globalUnlock   = kernel.NewProc("GlobalUnlock")
	globalSize     = kernel.NewProc("GlobalSize")
	moveMemory     = kernel.NewProc("RtlMoveMemory")
	openClipboard  = user.NewProc("OpenClipboard")
	closeClipboard = user.NewProc("CloseClipboard")
	getData        = user.NewProc("GetClipboardData")
	setData        = user.NewProc("SetClipboardData")
	enumerate      = user.NewProc("EnumClipboardFormats")
	emptyClipboard = user.NewProc("EmptyClipboard")
	getSeq         = user.NewProc("GetClipboardSequenceNumber")
	getOwner       = user.NewProc("GetClipboardOwner")
	registerFormat = user.NewProc("RegisterClipboardFormatW")
	errChanged     = errors.New("剪貼簿已變更，已取消貼上")
	errFormat      = errors.New("無法讀取剪貼簿內容")
)

const (
	unicodeText = 13
	maxBackup   = 64 << 20
	maxText     = 2 << 20
)

func sequence() uintptr { n, _, _ := getSeq.Call(); return n }

func withClipboard(hwnd uintptr, fn func() error) error {
	for i := 0; i < 30; i++ {
		if ok, _, _ := openClipboard.Call(hwnd); ok != 0 {
			defer closeClipboard.Call()
			return fn()
		}
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("剪貼簿忙碌，請重試")
}

// HGLOBALs are owned by us until a successful SetClipboardData.
type block struct{ format, handle uintptr }
type snapshot []block

func (s snapshot) free() {
	for i, b := range s {
		if b.handle != 0 {
			globalFree.Call(b.handle)
			s[i].handle = 0
		}
	}
}
func clone(format uintptr, data []byte) (block, error) {
	h, _, _ := globalAlloc.Call(0x42, uintptr(len(data)))
	if h == 0 {
		return block{}, errFormat
	}
	ptr, _, _ := globalLock.Call(h)
	if ptr == 0 {
		globalFree.Call(h)
		return block{}, errFormat
	}
	moveMemory.Call(ptr, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	globalUnlock.Call(h)
	return block{format, h}, nil
}
func formats() []uintptr {
	var result []uintptr
	var id uintptr
	for {
		id, _, _ = enumerate.Call(id)
		if id == 0 {
			break
		}
		result = append(result, id)
	}
	return result
}
func readBlock(format uintptr, limit int, read func([]byte) error) error {
	h, _, _ := getData.Call(format)
	if h == 0 {
		return errFormat
	}
	size, _, _ := globalSize.Call(h)
	if size == 0 || size > uintptr(limit) {
		return errFormat
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return errFormat
	}
	defer globalUnlock.Call(h)
	data := make([]byte, int(size))
	moveMemory.Call(uintptr(unsafe.Pointer(&data[0])), p, size)
	return read(data)
}

// backup saves what it can. A format that can't be saved is dropped rather than
// blocking the conversion, so the snapshot may be partial or empty. Installing
// an empty snapshot clears the clipboard.
func backup(hwnd uintptr) (snapshot, uintptr, error) {
	var result snapshot
	var seq uintptr
	err := withClipboard(hwnd, func() error {
		left := maxBackup
		var image bool
		for _, id := range formats() {
			switch id {
			case 1, 7, 13, 15, 16: // Text, file lists and locale.
			case 2:
				continue // Windows regenerates CF_BITMAP from a DIB.
			case 8, 17:
				// Windows derives each DIB version from the other. The
				// source's own version is enumerated first.
				if image {
					continue
				}
			default:
				if id < 0xc000 {
					dropped(id)
					continue
				}
			}
			err := readBlock(id, left, func(data []byte) error {
				b, err := clone(id, data)
				if err == nil {
					result = append(result, b)
					left -= len(data)
				}
				return err
			})
			if err != nil {
				dropped(id)
			} else if id == 8 || id == 17 {
				image = true
			}
		}
		seq = sequence()
		return nil
	})
	if err != nil {
		result.free()
	}
	return result, seq, err
}

func dropped(format uintptr) {
	if *debug {
		trace(fmt.Sprintf("clipboard format %d not saved", format))
	}
}

func (s snapshot) install() error {
	if ok, _, _ := emptyClipboard.Call(); ok == 0 {
		return errors.New("無法更新剪貼簿")
	}
	var err error
	for i, b := range s {
		if ok, _, _ := setData.Call(b.format, b.handle); ok != 0 {
			s[i].handle = 0
		} else {
			err = errors.New("無法寫入部分剪貼簿格式")
		}
	}
	return err
}

// Delay the format that the target reads last until Windows asks for it, which
// shows that the paste is done. The window thread services WM_RENDERFORMAT
// while the worker owns the rest of the transaction.
type delivery struct {
	last block
	read chan uint32
}

var render struct {
	sync.Mutex
	pending *delivery
}

func (d *delivery) close() {
	render.Lock()
	defer render.Unlock()
	if render.pending == d {
		render.pending = nil
	}
	if d.last.handle != 0 {
		globalFree.Call(d.last.handle)
		d.last.handle = 0
	}
}

// Caller has opened the clipboard. Offer everything immediately except the
// first block, which is available only when the recipient requests it.
func (d *delivery) offer(s snapshot) error {
	if ok, _, _ := emptyClipboard.Call(); ok == 0 {
		return errors.New("無法更新剪貼簿")
	}
	render.Lock()
	defer render.Unlock()
	d.last = s[0]
	s[0].handle = 0
	render.pending = d
	setData.Call(d.last.format, 0)
	if ok, _, _ := user.NewProc("IsClipboardFormatAvailable").Call(d.last.format); ok == 0 {
		return errors.New("無法提供貼上文字")
	}
	for i := 1; i < len(s); i++ {
		if ok, _, _ := setData.Call(s[i].format, s[i].handle); ok != 0 {
			s[i].handle = 0
		}
	}
	return nil
}

func renderLast(hwnd, format uintptr) {
	render.Lock()
	defer render.Unlock()
	d := render.pending
	if d == nil || d.last.handle == 0 || d.last.format != format {
		return
	}
	if owner, _, _ := getOwner.Call(); owner != hwnd {
		return
	}
	reader, _, _ := user.NewProc("GetOpenClipboardWindow").Call()
	if ok, _, _ := setData.Call(format, d.last.handle); ok != 0 {
		d.last.handle = 0
		d.read <- pidOf(reader)
	}
}

func (d *delivery) await(pid uint32) {
	// Some readers open the clipboard without associating a window.
	// Never treat a clipboard manager's read as the editor's receipt.
	timer := time.NewTimer(280 * time.Millisecond)
	defer timer.Stop()
	select {
	case reader := <-d.read:
		if reader == pid {
			trace("paste read by target")
			return
		}
		<-timer.C
	case <-timer.C:
	}
	trace("paste grace elapsed")
}
func utfBytes(text string) []byte {
	units := utf16.Encode([]rune(text))
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(units))), 2*len(units))
}

// replacement puts the format that the target reads last first.
func replacement(text string, styled styledText) (snapshot, error) {
	b, err := clone(unicodeText, utfBytes(forClipboard(text)+"\x00"))
	if err != nil {
		return nil, err
	}
	s := snapshot{b}
	if len(styled.tags) > 0 {
		tags, err := clone(styledTagsFormat, styled.tags)
		if err != nil {
			s.free()
			return nil, err
		}
		s = snapshot{tags, b}
		body, err := clone(styledTextFormat, []byte(styled.text))
		if err != nil {
			s.free()
			return nil, err
		}
		s = append(s, body)
	}
	// Ask the Windows clipboard service not to retain the temporary paste.
	id, _, _ := registerFormat.Call(uintptr(unsafe.Pointer(wide("ExcludeClipboardContentFromMonitorProcessing"))))
	if id != 0 {
		if flag, e := clone(id, []byte{1, 0, 0, 0}); e == nil {
			s = append(s, flag)
		}
	}
	return s, nil
}

// Electron serializes custom MIME data in a Chromium pickle. Read only
// metadata flags, never interpret HTML or JSON inside the copied text.
type copyResult struct {
	text                     string
	styled                   styledText
	editor                   bool // Copied from VS Code, a fork or its editor in a web page.
	emptySelection, multiple bool
}

const editorFormat = "vscode-editor-data"

// readEditor looks for the data that the VS Code editor adds to every copy.
// Browsers and Electron wrap it, together with any other custom formats, in one
// clipboard format. Caller has opened the clipboard.
func (c *copyResult) readEditor() {
	_ = readBlock(clipboardFormat("Chromium Web Custom MIME Data Format"), maxBackup, func(data []byte) error {
		// Other sites use this format too, so their fields mean nothing here.
		if bytes.Contains(data, utfBytes(editorFormat)) {
			c.metadata(data)
		}
		return nil
	})
	_ = readBlock(clipboardFormat(editorFormat), maxBackup, func(data []byte) error { c.metadata(data); return nil })
}

func (c *copyResult) metadata(data []byte) {
	c.editor = true
	for _, marker := range []struct {
		s    string
		flag *bool
	}{
		{"\"isFromEmptySelection\":true", &c.emptySelection},
		{"\"multicursorText\":[", &c.multiple},
		{"\"isBlock\":true", &c.multiple},
	} {
		if bytes.Contains(data, utfBytes(marker.s)) || bytes.Contains(data, []byte(marker.s)) {
			*marker.flag = true
		}
	}
}

func copiedText(hwnd uintptr, target focus, seq *uintptr) (copyResult, error) {
	var result copyResult
	err := withClipboard(hwnd, func() error {
		owner, _, _ := getOwner.Call()
		if owner == 0 || pidOf(owner) != target.pid {
			trace("other owner")
			return errChanged
		}
		defer func() { *seq = sequence() }()
		result.readEditor()
		if result.multiple {
			return errors.New("請只選取一個連續範圍")
		}
		if result.emptySelection {
			trace("empty selection flag")
			return nil
		}
		result.styled = readStyled()
		return readBlock(unicodeText, maxText, func(data []byte) error {
			units := unsafe.Slice((*uint16)(unsafe.Pointer(&data[0])), len(data)/2)
			for i, ch := range units {
				if ch == 0 {
					result.text = string(utf16.Decode(units[:i]))
					if !bytes.Equal(utfBytes(result.text), data[:i*2]) {
						return errors.New("文字格式不完整，已取消轉換")
					}
					return nil
				}
			}
			return errFormat
		})
	})
	return result, err
}
