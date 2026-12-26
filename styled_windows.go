package main

import (
	"unicode/utf16"
	"unsafe"
)

// Telegram Desktop puts formatted text on the clipboard in two formats of its
// own: the text as UTF-8, and a list of tags for custom emoji, bold, links and
// so on. Each tag has a UTF-16 offset and length into that text. They are only
// present when the text has formatting. On paste, Telegram prefers them to
// plain text, and reads the tags last.
var (
	styledTextFormat = clipboardFormat("application/x-td-field-text")
	styledTagsFormat = clipboardFormat("application/x-td-field-tags")
)

type styledText struct {
	text string
	tags []byte
}

func clipboardFormat(name string) uintptr {
	id, _, _ := registerFormat.Call(uintptr(unsafe.Pointer(wide(name))))
	return id
}

// Caller has opened the clipboard.
func readStyled() styledText {
	var s styledText
	available := user.NewProc("IsClipboardFormatAvailable")
	for _, id := range []uintptr{styledTextFormat, styledTagsFormat} {
		if ok, _, _ := available.Call(id); id == 0 || ok == 0 {
			return styledText{}
		}
	}
	if readBlock(styledTextFormat, maxText, func(data []byte) error { s.text = string(data); return nil }) != nil ||
		readBlock(styledTagsFormat, maxText, func(data []byte) error { s.tags = data; return nil }) != nil {
		return styledText{}
	}
	return s
}

// convertStyled reuses the tags unchanged, so it gives up if any character
// would move. The caller then pastes plain text.
func (c *converter) convertStyled(s styledText, dir direction) styledText {
	if len(s.tags) == 0 {
		return styledText{}
	}
	out, err := c.convert(s.text, dir)
	if err != nil || !sameOffsets(s.text, out) {
		trace("formatting dropped")
		return styledText{}
	}
	return styledText{out, s.tags}
}

// Some characters take one UTF-16 unit and their counterparts two, so equal
// character counts are not enough.
func sameOffsets(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if utf16.RuneLen(x[i]) != utf16.RuneLen(y[i]) {
			return false
		}
	}
	return true
}
