package main

import (
	"testing"
	"time"
)

func TestCtrlOwnership(t *testing.T) {
	for _, keys := range []string{"AC", "AV", "C", "V"} {
		for _, held := range []bool{true, false} {
			batch := withCtrlState(chords(keys), held)
			if !held {
				if len(batch) != 2+len(keys)*2 || batch[0].key.vk != 0xa2 || batch[0].key.flags != 0 ||
					batch[len(batch)-1].key.vk != 0xa2 || batch[len(batch)-1].key.flags != 2 {
					t.Fatalf("unbalanced Ctrl: %+v", batch)
				}
				batch = batch[1 : len(batch)-1]
			}
			if len(batch) != 2*len(keys) {
				t.Fatal("extra modifier in held Ctrl sequence")
			}
			for i, k := range keys {
				a, b := batch[2*i].key, batch[2*i+1].key
				if a.vk != uint16(k) || a.flags != 0 || b.vk != a.vk || b.flags != 2 {
					t.Errorf("bad %s: %+v", keys, batch)
				}
			}
		}
	}
}

func TestReversals(t *testing.T) {
	now := time.Now()
	f := focus{window: 1, control: 2, pid: 3}
	other := focus{window: 1, control: 4, pid: 3}
	first := press{simplify, f, now}
	second := press{traditional, f, now}
	for _, tc := range []struct {
		name    string
		last    press
		focus   focus
		success bool
		delay   time.Duration
		run     bool
	}{
		{"reverse", second, f, true, 10 * time.Millisecond, true},
		{"same direction", first, f, true, 0, false},
		{"switched at press", press{traditional, other, now}, f, true, 0, false},
		{"switched at completion", second, other, true, 0, false},
		{"expired", second, f, true, time.Second, false},
		{"cancelled", second, f, false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var q hotkeyQueue
			if !q.push(first) || q.push(second) || q.push(tc.last) {
				t.Fatal("overlapping conversions")
			}
			run := q.finish(tc.success, tc.focus, now.Add(tc.delay))
			if run != tc.run || q.busy() != tc.run || run && q.active != second {
				t.Fatalf("invalid result: %+v", q)
			}
			if q.finish(true, f, now) || q.busy() {
				t.Fatal("stale request")
			}
		})
	}
}
func TestPasteScope(t *testing.T) {
	for _, tc := range []struct {
		direct, whole bool
		want          string
	}{
		{false, false, "V"}, {false, true, "V"}, {true, false, "V"}, {true, true, "AV"},
	} {
		if got := pasteKeys(tc.direct, tc.whole); got != tc.want {
			t.Errorf("pasteKeys(%t,%t)=%s", tc.direct, tc.whole, got)
		}
	}
}
func TestTelegramPlainLine(t *testing.T) {
	if !plainLine("這是測試 🦊") {
		t.Error("plain text rejected")
	}
	for _, v := range []string{"", "換\n行", "換\r\n行", "a\u2028b", "a\u2029b", "x\ufffcy", "x\x00y", "\ufffd"} {
		if plainLine(v) {
			t.Errorf("expected clipboard path for %q", v)
		}
	}
}
