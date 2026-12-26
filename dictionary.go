package main

import (
	"embed"
	"fmt"
	"strings"
	"unicode/utf8"
)

//go:embed dictionary/*.txt
var dictionaryFiles embed.FS

// Longest phrase to look up, in runes. Longer entries are never matched.
const maxPhrase = 10

type dictionary struct {
	entries map[string]string
	longest int // Longest key that lookups can reach, in runes.
}

func loadDictionary(name string) (dictionary, error) {
	data, err := dictionaryFiles.ReadFile("dictionary/" + name + ".txt")
	if err != nil {
		return dictionary{}, err
	}
	d := dictionary{entries: make(map[string]string, strings.Count(string(data), "\n"))}
	for line := range strings.Lines(string(data)) {
		from, to, ok := strings.Cut(strings.TrimSpace(line), "\t")
		candidates := strings.Fields(to)
		if !ok || len(candidates) == 0 {
			continue
		}
		// A repeated key keeps its last entry.
		d.entries[from] = candidates[0]
		d.longest = max(d.longest, min(utf8.RuneCountInString(from), maxPhrase))
	}
	if len(d.entries) == 0 {
		return dictionary{}, fmt.Errorf("empty dictionary %s", name)
	}
	return d, nil
}

// match finds the longest entry that text starts with.
func (d dictionary) match(text string) (from, to string, ok bool) {
	var ends [maxPhrase]int
	n, end := 0, 0
	for n < d.longest && end < len(text) {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
		ends[n] = end
		n++
	}
	for n--; n >= 0; n-- {
		from = text[:ends[n]]
		if to, ok = d.entries[from]; ok {
			return from, to, true
		}
	}
	return "", "", false
}

// A stage rewrites the text once. At each position the first dictionary with
// any match wins, so phrases take precedence over single characters.
type stage []dictionary

func (s stage) convert(text string) string {
	var out strings.Builder
	out.Grow(len(text))
next:
	for len(text) > 0 {
		for _, d := range s {
			if from, to, ok := d.match(text); ok {
				out.WriteString(to)
				text = text[len(from):]
				continue next
			}
		}
		_, size := utf8.DecodeRuneInString(text)
		out.WriteString(text[:size])
		text = text[size:]
	}
	return out.String()
}

// Each stage reads the output of the previous one.
type pipeline []stage

func newPipeline(stages ...[]string) (pipeline, error) {
	var p pipeline
	for _, names := range stages {
		var s stage
		for _, name := range names {
			d, err := loadDictionary(name)
			if err != nil {
				return nil, err
			}
			s = append(s, d)
		}
		p = append(p, s)
	}
	return p, nil
}

func (p pipeline) convert(text string) string {
	for _, s := range p {
		text = s.convert(text)
	}
	return text
}
