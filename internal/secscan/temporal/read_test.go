package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/logmask"
)

const point = `{"points":[{"file":"F1.go","line":1,"kind":"injection","note":"a name from outside starts a program"}]}`

func TestRead_AnAuthorNeverReads(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.wrote("c", sonnet, "claude-haiku-5-5")
	r.wrote("d", "gpt-6-codex", "claude-opus-5-5", sonnet)
	r.wrote("e", opus, sonnet, "claude-fable-5-0")
	r.says("b", sonnet, point)
	r.says("c", opus, nothing)
	r.says("d", fable, nothing)
	r.lists(shop, "a", "e", "b", "c", "d", "e")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "e") // the rules read them all
	r.listed([]string{"b", "c", "d", "e"})
	r.fresh("b", "c", "d", "e")
	for _, c := range []string{"b", "c", "d"} {
		r.noted(c, 1)
	}
	r.done("b", "c", "d") // and no move of what a model read
	r.readEnds(1.75)
	res := r.scan()
	assert.Equal(t, []string{"b " + sonnet, "c " + opus, "d " + fable}, r.asked.calls)
	assert.Equal(t, "not read by a model: eeeeeeee: every model that could read it had a hand in it", r.why(res))
	all := r.findings()
	require.Len(t, all, 1)
	f := all[0]
	assert.Equal(t, []any{sha("b"), "b.go", 1, "model-injection", sonnet, "a name from outside starts a program"}, []any{f.SHA, f.Path, f.Line, f.Rule, f.Model, f.Note})
	assert.Equal(t, 3, res.Read.Commits)
	assert.Equal(t, 1, res.Read.Found)
	paid := r.answers()
	require.Len(t, paid, 3)
	for i, usd := range []float64{0.25, 0.5, 1.0} {
		assert.InDelta(t, usd, paid[i].Call.USD, 1e-9)
	}
	assert.InDelta(t, 1.75, res.Read.USD, 1e-9)
}

func TestRead_NobodyCanRead(t *testing.T) {
	r := newRig(t)
	r.wrote("b")
	r.lists(shop, "a", "b", "b")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	r.fresh("b")
	r.readEnds(0)
	res := r.scan()
	assert.Empty(t, r.asked.calls)
	assert.Equal(t, "not read by a model: bbbbbbbb: its author is not known", r.why(res))
	assert.Empty(t, res.Problems)
	p := &res.Read.Problems[0]
	require.True(t, r.modelled("b", "a").ReadPassable(p))
	// What a person passes, as a problem of the model only: TestMongo_PassOnlyAProblemOfTheModel.
	assert.Equal(t, []string{sha("a"), sha("b")}, []string{p.From, p.Head})
}

func TestRead_OnlyWhatIsLeftIsPaid(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.wrote("c")
	r.says("b", sonnet, nothing)
	r.lists(shop, "a", "c", "b", "c")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "c")
	r.listed([]string{"b", "c"})
	r.fresh("b", "c")
	r.noted("b", 1)
	r.done("b")
	r.readEnds(0.25)
	r.scan()

	r.asked.models["c"] = []string{opus}
	r.says("c", sonnet, nothing)
	r.modelStep(r.modelled("c", "a"))
	r.listed([]string{"b", "c"}, "b")
	r.takesFindings()
	r.fresh("c")
	r.noted("c", 1)
	r.done("c")
	r.movesRead("a", "c")
	r.readEnds(0.25) // the sum since this scan began: TestMongo_WhatTheAnswersCostSince
	res := r.scan()
	assert.Equal(t, []string{"b " + sonnet, "c " + sonnet}, r.asked.calls)
	assert.Empty(t, res.Read.Problems)
	assert.InDelta(t, 0.25, res.Read.USD, 1e-9, "the price of this scan only")
}

func TestRead_ALostAnswerIsNotPaidAgain(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.says("b", sonnet, point)
	r.lists(shop, "a", "b", "b")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	r.fresh("b")
	r.noted("b", 1)
	r.reads.EXPECT().CommitRead(alice, r.id, shop, sha("b"), r.now).Return(errAnswerLost).Once()
	r.record("b", &model.Read{DoneAt: &r.now, Findings: []model.Finding{{SHA: sha("b"), FoundAt: r.now}}})
	r.movesRead("a", "b")
	r.readEnds(0.25)
	res := r.scan()
	assert.Len(t, r.asked.calls, 1)
	assert.Equal(t, 1, res.Read.Found)
}

func TestRead_OldRecordIsOff(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.lists(shop, "a", "b", "b")
	r.scans.CanAsk = true
	r.step(r.on("a", "x")) // a record that never heard of models
	r.rules("a", "b")
	r.ends() // and no call of the reads
	res := r.scan()
	assert.Empty(t, r.asked.calls)
	assert.Nil(t, res.Read)
}

func TestRead_ASecretIsNotSent(t *testing.T) {
	r := newRig(t)
	token := logmask.ShapeSamples()[3]
	r.push(shop, "b", `key := "`+token+`" // commit-b`).Files[0].Path = "backup/" + token + ".go"
	r.asked.models["b"] = []string{opus}
	r.says("b", sonnet, point)
	r.lists(shop, "a", "b", "b")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	r.fresh("b")
	r.noted("b", 1)
	r.done("b")
	r.movesRead("a", "b")
	r.readEnds(0.25)
	r.scan()
	require.Len(t, r.asked.texts, 1)
	assert.NotContains(t, r.asked.texts[0], token)
	assert.NotContains(t, r.asked.texts[0], "backup")
	all := r.findings()
	require.NotEmpty(t, all)
	for i := range all {
		assert.NotContains(t, all[i].Path+all[i].Note, token)
	}
}

func TestRead_ApartFromTheRules(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.git.commit(shop, "b", nil, secscan.ErrUnreadable, nil)
	r.lists(shop, "a", "b", "b")
	r.modelStep(r.modelled("a", "a"))
	r.takesFindings()
	r.listed([]string{"b"})
	r.fresh("b")
	r.readEnds(0) // no move of either checkpoint
	res := r.scan()
	assert.Len(t, res.Problems, 1)
	assert.Equal(t, "not read by a model: bbbbbbbb: GitHub does not give it", r.why(res))

	// A person passed the problem of the rules; what the model read stays at a.
	r.git.commit(shop, "b", r.git.commits[sha("b")], nil, nil)
	r.says("b", sonnet, nothing)
	r.modelStep(r.modelled("b", "a"))
	r.takesFindings()
	r.listed([]string{"b"})
	r.fresh("b")
	r.noted("b", 1)
	r.done("b")
	r.movesRead("a", "b")
	r.readEnds(0.25)
	res = r.scan()
	assert.Empty(t, res.Problems)
	assert.Len(t, r.asked.calls, 1, "a pass of the rules is none for the model")
}
