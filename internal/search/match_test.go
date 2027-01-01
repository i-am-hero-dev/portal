package search

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestMatcher(t *testing.T) {
	m := newMatcher([]string{"пошук", "мож", "git", "search"})
	assert.Equal(t, []int{0}, m.match("пошуковий"), "a long stem matches by prefix")
	assert.Empty(t, m.match("можливо"), "a short stem does not")
	assert.Equal(t, []int{2}, m.match("git"))
	assert.Empty(t, m.match("github"))
	assert.Equal(t, []int{3}, m.match("searching"))
	assert.Equal(t, []int{0}, m.match("пошуковий"), "the remembered answer is the same")

	assert.Equal(t, []int{0, 1}, newMatcher([]string{"runn", "runner"}).match("runner"))
}

// The ranking of a full pool runs inside get_task, which has 80 ms for all of
// its work. Stemming every word of every description again for each short query
// word took a second. Allocations show that without a clock.
func TestRelated_StemsEachWordOnce(t *testing.T) {
	pool := benchPool(300)
	allocs := testing.AllocsPerRun(1, func() { Related(pool[0], pool, 5) })
	assert.Less(t, allocs, 25_000.0, "15 000 now; 43 000 without the memory of words, 660 000 before")
	for _, h := range rankTasks(uniqueStems(relatedWords(pool[0])), pool, 5, false) {
		assert.Empty(t, h.Snippet, "nobody shows them, and they cost more than the ranking")
	}
}

func TestRelatedQuery_OnlyTheScoredWords(t *testing.T) {
	words := strings.Fields(RelatedQuery(&taskmodel.Task{Title: "Import 2026 worker", Description: strings.Repeat("alpha beta 42 ", 40)}))
	assert.Len(t, words, relatedQueryWords)
	assert.Equal(t, []string{"import", "worker", "alpha", "beta", "alpha"}, words[:5])
}
