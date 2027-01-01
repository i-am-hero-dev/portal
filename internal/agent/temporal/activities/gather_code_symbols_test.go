// Package activities — gather_code_symbols_test.go tests the extractKeywords helper
// used by gatherCodeSymbols to derive search terms from task title and description.
// Neo4j-dependent FindByKeywords is tested via integration tests, not here.
package activities

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractKeywords_SplitsOnSpaces(t *testing.T) {
	keywords := extractKeywords("payment handler", "process webhooks")

	// "payment", "handler", "process", "webhooks" — all >= 3 chars, no stop words.
	require.Len(t, keywords, 4)
	assert.Equal(t, "payment", keywords[0])
	assert.Equal(t, "handler", keywords[1])
	assert.Equal(t, "process", keywords[2])
	assert.Equal(t, "webhooks", keywords[3])
}

func TestExtractKeywords_FiltersShortWords(t *testing.T) {
	// "go" and "db" are 2 chars — should be excluded (< 3).
	keywords := extractKeywords("go db setup", "add API module")

	for _, kw := range keywords {
		assert.GreaterOrEqual(t, len(kw), 3, "keyword %q should be at least 3 chars", kw)
	}
	// "setup", "add", "api", "module" should survive; "go" and "db" filtered.
	assert.Contains(t, keywords, "setup")
	assert.Contains(t, keywords, "add")
	assert.Contains(t, keywords, "api")
	assert.Contains(t, keywords, "module")
	assert.NotContains(t, keywords, "go")
	assert.NotContains(t, keywords, "db")
}

func TestExtractKeywords_FiltersStopWords(t *testing.T) {
	keywords := extractKeywords("the quick handler", "is for this payment")

	// Stop words: "the", "is", "for", "this" should be filtered.
	assert.NotContains(t, keywords, "the")
	assert.NotContains(t, keywords, "is")
	assert.NotContains(t, keywords, "for")
	assert.NotContains(t, keywords, "this")
	// Non-stop words should survive.
	assert.Contains(t, keywords, "quick")
	assert.Contains(t, keywords, "handler")
	assert.Contains(t, keywords, "payment")
}

func TestExtractKeywords_LimitsTo10(t *testing.T) {
	// Generate 15 distinct long words.
	words := make([]string, 15)
	for i := range words {
		words[i] = strings.Repeat(string(rune('a'+i)), 5) // "aaaaa", "bbbbb", ...
	}
	title := strings.Join(words[:8], " ")
	desc := strings.Join(words[8:], " ")

	keywords := extractKeywords(title, desc)

	assert.LessOrEqual(t, len(keywords), 10, "should cap at 10 keywords")
	assert.Len(t, keywords, 10)
}

func TestExtractKeywords_DeduplicatesAndLowercases(t *testing.T) {
	keywords := extractKeywords("Handler handler HANDLER", "Payment payment")

	// All duplicates (case-insensitive) should collapse to one entry each.
	assert.Len(t, keywords, 2)
	assert.Contains(t, keywords, "handler")
	assert.Contains(t, keywords, "payment")

	// All keywords should be lowercase.
	for _, kw := range keywords {
		assert.Equal(t, strings.ToLower(kw), kw, "keyword %q should be lowercase", kw)
	}
}

func TestExtractKeywords_EmptyInput_ReturnsNil(t *testing.T) {
	keywords := extractKeywords("", "")
	assert.Empty(t, keywords)
}

func TestExtractKeywords_AllStopWords_ReturnsEmpty(t *testing.T) {
	keywords := extractKeywords("the and or", "is in to for of")
	assert.Empty(t, keywords, "all stop words should produce empty result")
}

func TestExtractKeywords_MixedCaseStopWords_Filtered(t *testing.T) {
	// Verify stop words are matched case-insensitively.
	keywords := extractKeywords("The AND With", "FROM this THAT")
	assert.Empty(t, keywords, "stop words regardless of case should be filtered")
}
