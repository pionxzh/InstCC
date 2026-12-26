package main

import (
	"bytes"
	"testing"
	"unsafe"
)

func TestWindowsABI(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit ABI")
	}
	for _, v := range []struct {
		name       string
		size, want uintptr
	}{
		{"INPUT", unsafe.Sizeof(input{}), 40},
		{"MSG", unsafe.Sizeof(message{}), 48},
		{"GUITHREADINFO", unsafe.Sizeof(guiThread{}), 72},
		{"NOTIFYICONDATAW", unsafe.Sizeof(trayData{}), 976},
	} {
		if v.size != v.want {
			t.Errorf("%s size %d, want %d", v.name, v.size, v.want)
		}
	}
}

func TestEditorMetadata(t *testing.T) {
	for _, tc := range []struct {
		data         string
		empty, multi bool
	}{
		{"{\"isFromEmptySelection\":false,\"multicursorText\":null}", false, false},
		{"{\"isFromEmptySelection\":true}", true, false},
		{"{\"multicursorText\":[\"a\",\"b\"]}", false, true},
		{"{\"isBlock\":true}", false, true},
	} {
		for _, encoding := range [][]byte{[]byte(tc.data), utfBytes(tc.data)} {
			buf := append([]byte{27, 0, 0, 0, 1, 0}, encoding...)
			var r copyResult
			r.metadata(buf)
			if r.emptySelection != tc.empty || r.multiple != tc.multi {
				t.Errorf("metadata %s = %+v", tc.data, r)
			}
		}
	}
}

// Exercise allocations without replacing the interactive user's clipboard.
func TestPasteAllocation(t *testing.T) {
	s, err := replacement("第一行\n\n測試😀\r\n", styledText{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.free()
	if s[0].format != unicodeText {
		t.Fatal("missing Unicode text")
	}
	p, _, _ := globalLock.Call(s[0].handle)
	if p == 0 {
		t.Fatal("lock failed")
	}
	defer globalUnlock.Call(s[0].handle)
	expected := utfBytes("第一行\r\n\r\n測試😀\r\n\x00")
	size, _, _ := globalSize.Call(s[0].handle)
	if size < uintptr(len(expected)) {
		t.Fatal("allocation too small")
	}
	data := make([]byte, len(expected))
	moveMemory.Call(uintptr(unsafe.Pointer(&data[0])), p, uintptr(len(data)))
	if !bytes.Equal(data, expected) {
		t.Errorf("unexpected data: %x", data)
	}
}
