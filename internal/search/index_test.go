package search_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/search"
	taskmodel "iamhero.dev/internal/task/model"
)

// The stored words hold what the ranking matches on, so every task the
// ranking would find shares at least one candidate term with the query.
func TestIndexTokens_MatchCandidateTerms(t *testing.T) {
	task := &taskmodel.Task{Key: "DEMO-7", Title: "Пошуковий індекс", Description: "Deploy the release",
		Tags: []taskmodel.TagPair{{Key: "client", Value: "acme"}}}
	toks := search.IndexTokens(task)
	for _, q := range []string{"пошуку", "deplo", "acme", "release", "DEMO-7"} {
		exact, prefixes := search.CandidateTerms(q)
		assert.True(t, shares(toks, exact, prefixes), "query %q finds no stored word in %v", q, toks)
	}
	exact, prefixes := search.CandidateTerms("rollout")
	assert.False(t, shares(toks, exact, prefixes))
}

func shares(toks, exact, prefixes []string) bool {
	for _, tok := range toks {
		for _, e := range exact {
			if tok == e {
				return true
			}
		}
		for _, p := range prefixes {
			if len(tok) >= len(p) && tok[:len(p)] == p {
				return true
			}
		}
	}
	return false
}
