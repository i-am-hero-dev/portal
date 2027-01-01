package search

import (
	"sort"
	"unicode/utf8"

	taskmodel "iamhero.dev/internal/task/model"
)

// maxIndexTokens bounds the words stored per task: a very long description
// adds little after its first few hundred distinct words.
const maxIndexTokens = 1000

// IndexTokens are the words stored on a task (searchTokens) so the database
// can pick search candidates without loading every task: the lowercase
// words of its key, title, tags and description and their stems, unique and
// sorted. Candidates are only a first cut; Rank still scores them on the
// task itself, so a stale extra word costs nothing but a candidate.
func IndexTokens(t *taskmodel.Task) []string {
	d := newDoc(t)
	seen := map[string]bool{}
	for _, toks := range [][]string{d.key, d.title, d.tags, d.desc} {
		for _, tok := range toks {
			seen[tok] = true
			seen[stem(tok)] = true
		}
	}
	out := make([]string, 0, len(seen))
	for tok := range seen {
		out = append(out, tok)
	}
	sort.Strings(out)
	if len(out) > maxIndexTokens {
		out = out[:maxIndexTokens]
	}
	return out
}

// TagTokens are the IndexTokens a new tag adds to its task.
func TagTokens(tag taskmodel.TagPair) []string {
	return IndexTokens(&taskmodel.Task{Tags: []taskmodel.TagPair{tag}})
}

// CandidateTerms splits a query into what the database matches against
// searchTokens, mirroring matcher: a short stem must equal a stored
// word or stem (exact), a stem of 4+ letters matches any stored word that
// starts with it (prefixes). A task matching none of them can never score.
func CandidateTerms(q string) (exact, prefixes []string) {
	for _, s := range uniqueStems(tokenize(q)) {
		if utf8.RuneCountInString(s) < minPrefixRunes {
			exact = append(exact, s)
		} else {
			prefixes = append(prefixes, s)
		}
	}
	return exact, prefixes
}

// Stems returns the unique word stems of text, the units the word ranking
// matches on ("пошуку" and "пошук" give one stem).
func Stems(text string) []string {
	return uniqueStems(tokenize(text))
}
