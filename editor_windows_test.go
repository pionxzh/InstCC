package main

import (
	"os"
	"testing"
)

func TestEditorMarker(t *testing.T) {
	hwnd := isolatedClipboard(t)
	custom := clipboardFormat("Chromium Web Custom MIME Data Format")
	native := clipboardFormat(editorFormat)
	wrapped := func(name, data string) []byte { return utfBytes("\x01" + name + "\x02" + data) }
	for _, tc := range []struct {
		name          string
		format        uintptr
		data          []byte
		editor, empty bool
		fails         bool
	}{
		{"plain text", 0, nil, false, false, false},
		{"editor, selected text", custom, wrapped(editorFormat, `{"version":1,"isFromEmptySelection":false,"multicursorText":null}`), true, false, false},
		{"editor, no selection", custom, wrapped(editorFormat, `{"version":1,"isFromEmptySelection":true,"multicursorText":null}`), true, true, false},
		{"editor, two cursors", custom, wrapped(editorFormat, `{"version":1,"multicursorText":["a","b"]}`), true, false, true},
		{"unwrapped editor data", native, []byte(`{"isFromEmptySelection":true}`), true, true, false},
		// Same field names from an unrelated site.
		{"other web app", custom, wrapped("text/_notes-app", `{"isBlock":true,"isFromEmptySelection":true}`), false, false, false},
	} {
		err := withClipboard(hwnd, func() error {
			emptyClipboard.Call()
			b, err := clone(unicodeText, utfBytes("整行文字\x00"))
			if err != nil {
				return err
			}
			setData.Call(b.format, b.handle)
			if tc.data != nil {
				if b, err = clone(tc.format, tc.data); err != nil {
					return err
				}
				setData.Call(b.format, b.handle)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		// The target has no known name, as for a fork.
		var seq uintptr
		got, err := copiedText(hwnd, focus{pid: uint32(os.Getpid())}, &seq)
		if (err != nil) != tc.fails {
			t.Errorf("%s: error %v", tc.name, err)
		}
		if got.editor != tc.editor || got.emptySelection != tc.empty {
			t.Errorf("%s: editor %t, empty selection %t", tc.name, got.editor, got.emptySelection)
		}
		if !tc.fails && !tc.empty && got.text != "整行文字" {
			t.Errorf("%s: text %q", tc.name, got.text)
		}
	}
}
