package taskread

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func answer() *Answer {
	return &Answer{Outcome: model.ReadingReady, Goal: "yes", Fit: "task", Size: "one", Done: "S1", States: []string{}, Races: []string{"two starts\n## at once"}, Tests: []string{}, OutOfScope: []string{}}
}

func TestAnswer_Check(t *testing.T) {
	ok := answer()
	require.NoError(t, ok.check())
	text := ok.Markdown()
	assert.True(t, strings.HasPrefix(text, "## Spec review: ready\n"))
	assert.Contains(t, text, "**Races**\n- two starts ## at once", "an item cannot begin a heading of its own")
	assert.Contains(t, text, "**States**\n- none", "the reader looked")
	assert.NotContains(t, text, toSettle)

	long := make([]string, maxItems)
	for i := range long {
		long[i] = strings.Repeat("x", maxText)
	}
	for want, change := range map[string]func(*Answer){
		"goal is required":     func(a *Answer) { a.Goal = " " },
		"ready or back":        func(a *Answer) { a.Outcome = "ok" },
		"back needs points":    func(a *Answer) { a.Outcome = model.ReadingBack },
		"points go with back":  func(a *Answer) { a.Points = []string{"split it"} },
		"an item of tests":     func(a *Answer) { a.Tests = []string{""} },
		"the limit is 12":      func(a *Answer) { a.Tests = make([]string, maxItems+1) },
		"states is required":   func(a *Answer) { a.States = nil },
		"races is required":    func(a *Answer) { a.Races = nil },
		"tests is required":    func(a *Answer) { a.Tests = nil },
		"scope is required":    func(a *Answer) { a.OutOfScope = nil },
		"over 10000 character": func(a *Answer) { a.States, a.Tests = long, append([]string{}, long...) },
	} {
		a := answer()
		change(a)
		require.ErrorContains(t, a.check(), want)
	}
}
