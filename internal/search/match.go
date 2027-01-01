package search

import (
	"math"
	"strings"
	"unicode/utf8"
)

// minPrefixRunes: shorter stems must match a word exactly, or "мож" (from
// "можу") would find "можливо" and "можна".
const minPrefixRunes = 4

// matcher finds which query stems a document word matches: an equal word, or
// one that starts with a stem of 4+ letters ("пошук" matches "пошуковий"); a
// shorter stem matches a word with the same stem. Finding a word's stem is the
// slow part, and the documents of one search repeat the same words, so with a
// short stem in the query it remembers the answer for each word.
type matcher struct {
	stems []string
	short []bool
	// anyShort: only then a document word is stemmed at all.
	anyShort bool
	seen     map[string][]int
}

func newMatcher(stems []string) *matcher {
	m := &matcher{stems: stems, short: make([]bool, len(stems)), seen: map[string][]int{}}
	for i, s := range stems {
		m.short[i] = utf8.RuneCountInString(s) < minPrefixRunes
		m.anyShort = m.anyShort || m.short[i]
	}
	return m
}

// match returns the positions of the stems that word matches.
func (m *matcher) match(word string) []int {
	wordStem := ""
	if m.anyShort {
		if found, ok := m.seen[word]; ok {
			return found
		}
		wordStem = stem(word)
	}
	var found []int
	for i, s := range m.stems {
		if word == s || (m.short[i] && wordStem == s) || (!m.short[i] && strings.HasPrefix(word, s)) {
			found = append(found, i)
		}
	}
	if m.anyShort {
		m.seen[word] = found
	}
	return found
}

// scores is how well each stem matches d, before idf; 0 = not at all.
// Description hits saturate (1 + ln tf), so repeating a word does not win.
func (m *matcher) scores(d doc) []float64 {
	out := make([]float64, len(m.stems))
	for _, f := range []struct {
		words  []string
		weight float64
	}{{d.key, weightKey}, {d.title, weightTitle}, {d.tags, weightTag}} {
		hit := make([]bool, len(m.stems))
		for _, w := range f.words {
			for _, i := range m.match(w) {
				hit[i] = true
			}
		}
		for i := range hit {
			if hit[i] {
				out[i] += f.weight
			}
		}
	}
	tf := make([]int, len(m.stems))
	for _, w := range d.desc {
		for _, i := range m.match(w) {
			tf[i]++
		}
	}
	for i, n := range tf {
		if n > 0 {
			out[i] += weightDesc * (1 + math.Log(float64(n)))
		}
	}
	return out
}
