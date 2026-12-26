package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

// tagsFor encodes tags the way Telegram does: a big-endian count, then the
// offset, length and UTF-16 ID of each tag.
func tagsFor(text string, spans map[string]string) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(spans)))
	for span, id := range spans {
		offset := len(utfBytes(text[:strings.Index(text, span)])) / 2
		out = binary.BigEndian.AppendUint32(out, uint32(offset))
		out = binary.BigEndian.AppendUint32(out, uint32(len(utfBytes(span))/2))
		out = binary.BigEndian.AppendUint32(out, uint32(2*len(id)))
		for _, unit := range id {
			out = binary.BigEndian.AppendUint16(out, uint16(unit))
		}
	}
	return out
}

func TestSameOffsets(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"🚀發☀️發", "🚀发☀️发", true},
		{"", "", true},
		{"㑮", "𫝈", false}, // One UTF-16 unit becomes two.
		{"㑮𫝈", "𫝈㑮", false},
		{"甲乙", "甲", false},
	} {
		if got := sameOffsets(tc.a, tc.b); got != tc.want {
			t.Errorf("sameOffsets(%q, %q) = %t", tc.a, tc.b, got)
		}
	}
}

func TestStyledRoundTrip(t *testing.T) {
	c, err := newConverter()
	if err != nil {
		t.Fatal(err)
	}
	hwnd := isolatedClipboard(t)
	self := focus{pid: uint32(os.Getpid())}
	for _, tc := range []struct {
		name, text, want string
		spans            map[string]string
		styled           bool
	}{
		{"custom emoji", "🚀發💥發☀\ufe0f發", "🚀发💥发☀\ufe0f发", map[string]string{"💥": "custom-emoji://1?2"}, true},
		{"bold and link", "第一行\n\n連結發圖", "第一行\n\n连结发图", map[string]string{"連結": "https://example.com/", "發圖": "**"}, true},
		{"length changes", "㑮發💥", "𫝈发💥", map[string]string{"💥": "custom-emoji://1?2"}, false},
		{"no formatting", "發圖", "发图", nil, false},
	} {
		var tags []byte
		if tc.spans != nil {
			tags = tagsFor(tc.text, tc.spans)
		}
		// Stand in for Telegram copying its selection.
		err := withClipboard(hwnd, func() error {
			emptyClipboard.Call()
			items := []struct {
				format uintptr
				data   []byte
			}{{unicodeText, utfBytes(forClipboard(tc.text) + "\x00")}}
			if tags != nil {
				items = append(items, struct {
					format uintptr
					data   []byte
				}{styledTextFormat, []byte(tc.text)}, struct {
					format uintptr
					data   []byte
				}{styledTagsFormat, tags})
			}
			for _, it := range items {
				b, err := clone(it.format, it.data)
				if err != nil {
					return err
				}
				setData.Call(b.format, b.handle)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var seq uintptr
		copied, err := copiedText(hwnd, self, &seq)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		plain, err := c.convert(copied.text, simplify)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		paste, err := replacement(plain, c.convertStyled(copied.styled, simplify))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		d := &delivery{read: make(chan uint32, 1)}
		if err := withClipboard(hwnd, func() error { return d.offer(paste) }); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		// Read in Telegram's order. Only the last read may report the paste as
		// done, because the original clipboard is restored right after it.
		read := func(format uintptr) (data []byte) {
			withClipboard(hwnd, func() error {
				return readBlock(format, maxText, func(b []byte) error { data = b; return nil })
			})
			return data
		}
		done := func() bool {
			select {
			case <-d.read:
				return true
			default:
				return false
			}
		}
		if tc.styled {
			if got := read(styledTextFormat); string(got) != tc.want || done() {
				t.Errorf("%s: styled text %q, want %q", tc.name, got, tc.want)
			}
			if got := read(unicodeText); !bytes.Equal(got, utfBytes(forClipboard(tc.want)+"\x00")) || done() {
				t.Errorf("%s: wrong plain text or finished early", tc.name)
			}
			if got := read(styledTagsFormat); !bytes.Equal(got, tags) || !done() {
				t.Errorf("%s: tags changed or read not reported", tc.name)
			}
		} else {
			if read(styledTextFormat) != nil || read(styledTagsFormat) != nil {
				t.Errorf("%s: unexpected formatting", tc.name)
			}
			if got := read(unicodeText); !bytes.Equal(got, utfBytes(forClipboard(tc.want)+"\x00")) || !done() {
				t.Errorf("%s: wrong plain text or read not reported", tc.name)
			}
		}
		d.close()
		paste.free()
	}
}
