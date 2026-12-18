// Package search ranks tasks for a free-text query and finds tasks related to
// a given one (HERO-15, step 1: keywords only, no embeddings).
//
// Why in-process and not Mongo $text: Mongo has no Ukrainian stemmer, and a
// personal tracker holds a few thousand tasks at most, so scoring them in
// memory is fast and works the same for every language. Step 2 (HERO-104)
// adds vectors and fuses the two rankings.
package search

import (
	"strings"
	"unicode"

	"github.com/tggo/steblo"
)

// minTokenRunes drops one-letter noise ("a", "і", "в") from queries and docs.
const minTokenRunes = 2

// stopwords are words too common to say anything about a task. Short on
// purpose: idf already discounts frequent words; these are the ones a small
// tracker has too few tasks to learn.
var stopwords = map[string]bool{
	"що": true, "це": true, "як": true, "для": true, "при": true, "на": true, "не": true,
	"та": true, "чи": true, "або": true, "але": true, "по": true, "до": true, "від": true,
	"треба": true, "потрібно": true, "можна": true, "немає": true, "є": true, "щоб": true,
	"the": true, "and": true, "for": true, "with": true, "to": true, "of": true, "in": true,
	"on": true, "is": true, "it": true, "be": true, "or": true, "not": true,
	// In a task tracker every item is a task: the word itself means nothing.
	"задача": true, "задачі": true, "задачу": true, "задач": true, "задачах": true,
	"task": true, "tasks": true,
}

// tokenize lowercases s and splits it on anything that is not a letter or a
// digit, so "HERO-15" gives "hero", "15" and "пошук," gives "пошук".
func tokenize(s string) []string {
	fields := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := fields[:0]
	for _, f := range fields {
		if len([]rune(f)) >= minTokenRunes && !stopwords[f] {
			out = append(out, f)
		}
	}
	return out
}

// stem reduces a word to the form both query and document are compared on.
// Ukrainian words go through steblo, our rule-based Ukrainian stemmer
// ("пошуку" → "пошук", "задачі" → "задач"). Other words only lose a common
// English ending ("searching" → "search"). Matching is then by prefix, so the
// stem "пошук" also finds "пошуковий".
func stem(tok string) string {
	if isCyrillic(tok) {
		return steblo.Stem(tok)
	}
	for _, suf := range []string{"ing", "ed", "es", "s"} {
		if len(tok) >= len(suf)+4 && strings.HasSuffix(tok, suf) {
			return strings.TrimSuffix(tok, suf)
		}
	}
	return tok
}

// isCyrillic reports whether the word has any Cyrillic letter.
func isCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// minPrefixRunes: shorter stems must match a word exactly, or "мож" (from
// "можу") would find "можливо" and "можна".
const minPrefixRunes = 4

// hasPrefixStem reports whether a document token matches a query stem: equal,
// or the document word starts with a stem of 4+ letters ("пошук" matches
// "пошуковий").
func hasPrefixStem(docTok, queryStem string) bool {
	if len([]rune(queryStem)) < minPrefixRunes {
		return docTok == queryStem || stem(docTok) == queryStem
	}
	return strings.HasPrefix(docTok, queryStem)
}

// snippet returns up to maxRunes of text around the first token that matches
// one of the stems, with "…" where it was cut. Empty text gives "".
func snippet(text string, stems []string, maxRunes int) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) <= maxRunes {
		return string(r)
	}
	lower := []rune(strings.ToLower(string(r)))
	at := -1
	for _, s := range stems {
		if i := runeIndex(lower, []rune(s)); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	start := 0
	if at > maxRunes/3 {
		start = at - maxRunes/3
	}
	end := min(start+maxRunes, len(r))
	out := string(r[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(r) {
		out += "…"
	}
	return out
}

// runeIndex is strings.Index over runes, so cut points never split a letter.
func runeIndex(hay, needle []rune) int {
	for i := 0; i+len(needle) <= len(hay); i++ {
		if string(hay[i:i+len(needle)]) == string(needle) {
			return i
		}
	}
	return -1
}
