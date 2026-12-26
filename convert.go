package main

import (
	"errors"
	"strings"
)

type direction int

const (
	simplify    direction = 1
	traditional direction = 2
)

type converter struct{ toSimple, toTraditional pipeline }

func newConverter() (*converter, error) {
	s, err := newPipeline(
		[]string{"TWVariantsRevPhrases", "TWVariantsRev"},
		[]string{"TSPhrases", "TSCharacters"},
	)
	if err != nil {
		return nil, err
	}
	t, err := newPipeline(
		[]string{"STPhrases", "STCharacters"},
		[]string{"TWVariants"},
	)
	if err != nil {
		return nil, err
	}
	return &converter{s, t}, nil
}

// Leave line separators outside the dictionary. In particular, a CRLF is
// one line break, even when a clipboard producer mixes LF and CRLF.
func (c *converter) convert(text string, dir direction) (string, error) {
	dict := c.toSimple
	if dir == traditional {
		dict = c.toTraditional
	}
	var out strings.Builder
	out.Grow(len(text))
	for len(text) > 0 {
		i := strings.IndexAny(text, "\r\n")
		if i < 0 {
			i = len(text)
		}
		if i > 0 {
			line := dict.convert(text[:i])
			if line == "" || strings.ContainsAny(line, "\r\n\x00") {
				return "", errors.New("無法安全轉換這段文字")
			}
			out.WriteString(line)
		}
		text = text[i:]
		n := 0
		for n < len(text) && (text[n] == '\r' || text[n] == '\n') {
			n++
		}
		out.WriteString(text[:n])
		text = text[n:]
	}
	return out.String(), nil
}

func forClipboard(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.ReplaceAll(text, "\n", "\r\n")
}
