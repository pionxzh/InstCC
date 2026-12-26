package main

import (
	"errors"
	"strings"
	"unicode/utf16"
	"unsafe"
)

// Standard Unicode EDIT controls implement synchronous, undoable editing.
// Offsets (including both units of a CRLF or a surrogate pair) are UTF-16.
type editValue struct {
	start, end, length uint32
	text               string
}

var editMessage = user.NewProc("SendMessageTimeoutW")
var errEdit = errors.New("輸入框未回應，或文字超過可轉換的長度")

func (f focus) readEdit() (editValue, error) {
	var v editValue
	var n uintptr
	ok, _, _ := editMessage.Call(f.control, 0xe, 0, 0, 2, 120, uintptr(unsafe.Pointer(&n))) // WM_GETTEXTLENGTH
	if ok == 0 || n >= maxText/2 {
		return v, errEdit
	}
	if n == 0 {
		return v, nil
	}
	buf := make([]uint16, n+1)
	var read uintptr
	ok, _, _ = editMessage.Call(f.control, 0xd, n+1, uintptr(unsafe.Pointer(&buf[0])), 2, 120, uintptr(unsafe.Pointer(&read))) // WM_GETTEXT
	if ok == 0 || read != n {
		return v, errEdit
	}
	ok, _, _ = editMessage.Call(f.control, 0xb0, uintptr(unsafe.Pointer(&v.start)), uintptr(unsafe.Pointer(&v.end)), 2, 120, 0) // EM_GETSEL
	if ok == 0 || v.start > v.end || uintptr(v.end) > n {
		return v, errEdit
	}
	v.length = uint32(n)
	a, b := v.start, v.end
	if a == b {
		a, b = 0, v.length
	}
	v.text = string(utf16.Decode(buf[a:b]))
	if strings.ContainsAny(v.text, "\x00\ufffd") {
		return v, errEdit
	}
	return v, nil
}
func (c *converter) convertEdit(f focus, dir direction) error {
	if !f.valid() {
		return errFocus
	}
	v, err := f.readEdit()
	if err != nil || v.length == 0 {
		return err
	}
	out, err := c.convert(v.text, dir)
	if err != nil || out == v.text {
		return err
	}
	check, err := f.readEdit()
	if err != nil {
		return err
	}
	if v != check || !f.valid() || !compatibleKeys() {
		return errFocus
	}
	if v.start == v.end {
		ok, _, _ := editMessage.Call(f.control, 0xb1, 0, ^uintptr(0), 2, 120, 0) // EM_SETSEL
		if ok == 0 {
			return errEdit
		}
	}
	ok, _, _ := editMessage.Call(f.control, 0xc2, 1, uintptr(unsafe.Pointer(wide(out))), 2, 250, 0) // EM_REPLACESEL, allow undo
	if ok == 0 {
		return errEdit
	}
	return nil
}
