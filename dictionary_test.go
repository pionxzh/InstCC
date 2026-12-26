package main

import "testing"

func TestMatchOrder(t *testing.T) {
	s := stage{
		{entries: map[string]string{"甲乙": "短", "甲乙丙": "長"}, longest: 3},
		{entries: map[string]string{"甲": "一", "丁戊": "二"}, longest: 2},
	}
	for in, want := range map[string]string{
		"甲乙丙": "長",
		"甲乙丁": "短丁",
		"甲丙":  "一丙",
		"x丁戊": "x二",
		"":    "",
	} {
		if got := s.convert(in); got != want {
			t.Errorf("convert(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStages(t *testing.T) {
	c, err := newConverter()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ in, want string }{
		// The second stage applies Taiwan variants to the first stage's output.
		{"里面", "裡面"},
		{"群众为了吃饭", "群眾為了吃飯"},
		// Phrases decide between characters that share a simplified form.
		{"干杯 干部 干燥", "乾杯 幹部 乾燥"},
	} {
		if got := c.toTraditional.convert(tc.in); got != tc.want {
			t.Errorf("convert(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
