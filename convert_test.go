package main

import "testing"

func TestConversion(t *testing.T) {
	c, err := newConverter()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		in, want string
		dir      direction
	}{
		{"這是繁體中文", "这是繁体中文", simplify},
		{"这是简体中文", "這是簡體中文", traditional},
		{"头发 发现", "頭髮 發現", traditional},
		{"\nA\t漢字\r\n\r\n😀  a\r", "\nA\t汉字\r\n\r\n😀  a\r", simplify},
		{"", "", traditional},
	} {
		got, err := c.convert(tc.in, tc.dir)
		if err != nil || got != tc.want {
			t.Errorf("convert(%q) = %q, %v, want %q", tc.in, got, err, tc.want)
		}
	}
	for _, br := range []string{"\n", "\r\n", "\r"} {
		input := "漢字" + br + br + "  測試\t😀" + br
		s := input
		for i := 0; i < 10; i++ {
			s, err = c.convert(s, direction(i%2+1))
			if err != nil {
				t.Fatal(err)
			}
			s = forClipboard(s)
		}
		if s != "漢字\r\n\r\n  測試\t😀\r\n" {
			t.Errorf("after 10 passes %q", s)
		}
	}
}
