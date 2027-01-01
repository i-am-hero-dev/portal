package temporal

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/modelread"
)

func TestRead_TheLimitOfTheDay(t *testing.T) {
	r := newRig(t)
	for _, c := range []string{"b", "c", "d"} {
		r.wrote(c, opus)
	}
	r.says("b", sonnet, nothing)
	r.says("c", sonnet, nothing)
	r.lists(shop, "a", "d", "b", "c", "d")
	r.allow = 2
	before := r.modelled("a", "a")
	r.modelStep(before)
	r.rules("a", "d")
	r.listed([]string{"b", "c", "d"})
	r.fresh("b", "c", "d")
	r.noted("b", 1)
	r.noted("c", 1)
	r.done("b", "c")
	r.readEnds(0.5)
	res := r.scan()
	assert.Len(t, r.asked.calls, 2)
	assert.Equal(t, "1 new commit not read by a model: the daily limit of reviews is used up; the next scan goes on", r.why(res))
	assert.False(t, before.ReadPassable(&res.Read.Problems[0]))

	r.allow = 0
	r.says("d", sonnet, nothing)
	r.modelStep(r.modelled("d", "a"))
	r.listed([]string{"b", "c", "d"}, "b", "c")
	r.takesFindings()
	r.fresh("d")
	r.noted("d", 1)
	r.done("d")
	r.movesRead("a", "d")
	r.readEnds(0.25)
	r.scan()
	require.Len(t, r.asked.calls, 3)
	assert.Equal(t, "d "+sonnet, r.asked.calls[2])
}

// Commits that no model can read do not use up the number of one scan.
func TestRead_TheNumberOfOneScan(t *testing.T) {
	was := maxReads
	maxReads = 1
	t.Cleanup(func() { maxReads = was })
	r := newRig(t)
	r.wrote("b")
	r.wrote("c")
	r.wrote("d", opus)
	r.wrote("e", opus)
	r.says("d", sonnet, nothing)
	r.lists(shop, "a", "e", "b", "c", "d", "e")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "e")
	r.listed([]string{"b", "c", "d", "e"})
	r.fresh("b", "c", "d")
	r.noted("d", 1)
	r.done("d")
	r.readEnds(0.25)
	res := r.scan()
	assert.Equal(t, []string{"d " + sonnet}, r.asked.calls)
	assert.Equal(t, "1 new commit not read by a model: a model reads 1 commits in one scan at most; the next scan goes on. "+
		"Also not read by a model: bbbbbbbb, cccccccc: its author is not known", r.why(res))

	r.says("e", sonnet, nothing)
	s := r.modelled("e", "a")
	r.modelStep(s)
	r.listed([]string{"b", "c", "d", "e"}, "d")
	r.takesFindings()
	r.fresh("b", "c", "e")
	r.noted("e", 1)
	r.done("e")
	r.readEnds(0.25)
	res = r.scan()
	assert.Equal(t, []string{"d " + sonnet, "e " + sonnet}, r.asked.calls)
	require.Len(t, res.Read.Problems, 1)
	assert.True(t, s.ReadPassable(&res.Read.Problems[0]), "nothing is left but those that nobody can read")
}

func TestRead_TheStepsOfOneScan(t *testing.T) {
	was := maxLooks
	maxLooks = 2
	t.Cleanup(func() { maxLooks = was })
	r := newRig(t)
	for _, c := range []string{"b", "c", "d"} {
		r.wrote(c)
	}
	r.lists(shop, "a", "d", "b", "c", "d")
	s := r.modelled("a", "a")
	r.modelStep(s)
	r.rules("a", "d")
	r.listed([]string{"b", "c", "d"})
	r.fresh("b", "c")
	r.readEnds(0)
	res := r.scan()
	assert.Contains(t, r.why(res), "1 new commit not read by a model: one scan goes through 2 commits at most")
	assert.False(t, s.ReadPassable(&res.Read.Problems[0]))
}

// The limit is reached between the two parts of a commit.
func TestRead_APartIsPaidOnce(t *testing.T) {
	r := newRig(t)
	line := "+x := 1 // commit-b " + strings.Repeat("a b ", 25) + "\n"
	r.wrote("b", opus)
	r.git.commits[sha("b")].Files = []secscan.File{{Path: "b.go", Patch: "@@ -0,0 +1,900 @@\n" + strings.Repeat(line, 900), Added: 900}}
	parts, err := modelread.Parts(r.git.commits[sha("b")].Files)
	require.NoError(t, err)
	require.Len(t, parts, 2)
	r.says("b", sonnet, point, nothing)
	r.lists(shop, "a", "b", "b")
	r.allow = 1
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	r.fresh("b")
	r.noted("b", 1) // and the commit is not done, nor moved over
	r.readEnds(0.25)
	res := r.scan()
	assert.Len(t, r.asked.calls, 1)
	assert.Equal(t, 1, res.Read.Found)
	first := r.answers()
	require.Len(t, first, 1)
	require.Equal(t, parts[0].ID, first[0].Part)

	r.allow = 0
	r.modelStep(r.modelled("b", "a"))
	r.listed([]string{"b"})
	r.takesFindings()
	r.record("b", &model.Read{Parts: []string{first[0].Part}, Findings: first[0].Findings})
	r.noted("b", 1)
	r.done("b")
	r.movesRead("a", "b")
	r.readEnds(0.25)
	res = r.scan()
	require.Len(t, r.asked.texts, 2)
	assert.NotEqual(t, r.asked.texts[0], r.asked.texts[1])
	assert.Zero(t, res.Read.Found, "the first part was counted in the scan before")
	require.Len(t, r.answers(), 1)
	assert.Equal(t, parts[1].ID, r.answers()[0].Part)
}
