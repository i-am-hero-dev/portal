package temporal

import (
	"errors"
	"net/http"
	"testing"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
)

// The price and the points are stored, and the step ends before it knows that.
func TestRead_ALostNoteIsNotPaidAgain(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.says("b", sonnet, point)
	r.lists(shop, "a", "b", "b")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	r.fresh("b")
	r.reads.EXPECT().Answered(alice, r.id, shop, sha("b"), r.paid(badNone)).Return(errAnswerLost).Once()
	stored := model.Finding{ProjectID: r.id, SHA: sha("b"), Path: "b.go", FoundAt: r.now}
	r.record("b", &model.Read{Parts: []string{r.onlyPart("b")}, Findings: []model.Finding{stored}})
	r.done("b")
	r.movesRead("a", "b")
	r.readEnds(0.25)
	res := r.scan()
	assert.Len(t, r.asked.calls, 1)
	assert.Equal(t, 1, res.Read.Found)
	require.Len(t, r.answers(), 1)
	assert.Equal(t, r.onlyPart("b"), r.answers()[0].Part)
	assert.Len(t, r.answers()[0].Findings, 1)
	assert.Equal(t, []model.Finding{stored}, r.findings(), "what it found is not lost")
}

func TestRead_AModelThatIsDown(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.wrote("c", opus)
	r.fails("b", sonnet, attempts, errors.New("overloaded"))
	r.lists(shop, "a", "c", "b", "c")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "c")
	r.listed([]string{"b", "c"})
	for range attempts {
		r.fresh("b")
	}
	r.readEnds(0)
	res := r.scan()
	assert.Len(t, r.asked.calls, attempts, "the second commit is not tried")
	assert.Equal(t, "reading it failed; the next scan tries again", r.why(res))

	r.says("b", sonnet, nothing)
	r.says("c", sonnet, nothing)
	r.modelStep(r.modelled("c", "a"))
	r.listed([]string{"b", "c"})
	r.takesFindings()
	r.fresh("b", "c")
	r.noted("b", 1)
	r.noted("c", 1)
	r.done("b", "c")
	r.movesRead("a", "c")
	r.readEnds(0.5)
	r.scan()
}

func TestRead_WhatWasTakenAwayIsSeen(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.git.commits[sha("b")].Files = []secscan.File{{Path: "b.go", Removed: 9000}}
	r.lists(shop, "a", "b", "b")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	r.fresh("b")
	r.readEnds(0)
	res := r.scan()
	assert.Equal(t, "not read by a model: bbbbbbbb: it has a change that is too large for GitHub to show", r.why(res))
	assert.Empty(t, res.Problems, "the rules look at added lines only")
}

func TestRead_TheAPIRefuses(t *testing.T) {
	for _, status := range []int{http.StatusRequestEntityTooLarge, http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			r := newRig(t)
			r.wrote("b", opus)
			r.wrote("c", sonnet)
			refusal := &anthropicsdk.Error{StatusCode: status, Request: &http.Request{}, Response: &http.Response{}}
			r.fails("b", sonnet, 1, refusal)
			r.fails("c", opus, 1, refusal)
			r.lists(shop, "a", "c", "b", "c")
			s := r.modelled("a", "a")
			r.modelStep(s)
			r.rules("a", "c")
			r.listed([]string{"b", "c"})
			r.fresh("b", "c")
			r.readEnds(0) // nothing is written about them, and no move
			res := r.scan()
			assert.Equal(t, []string{"b " + sonnet, "c " + opus}, r.asked.calls, "asked once, and the other model too")
			require.Len(t, res.Read.Problems, 1)
			assert.True(t, s.ReadPassable(&res.Read.Problems[0]), "a commit that is always refused does not hold the repo for ever")
		})
	}
}

func TestRead_AuthorsThatCannotBeLookedUp(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.asked.noAuthors = errors.New("connection reset")
	r.lists(shop, "a", "b", "b")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	for range attempts {
		r.fresh("b")
	}
	r.readEnds(0)
	res := r.scan()
	assert.Equal(t, "not read by a model: bbbbbbbb: its author could not be looked up, the next scan tries again", r.why(res))

	r.asked.noAuthors = nil
	r.says("b", sonnet, nothing)
	r.modelStep(r.modelled("b", "a"))
	r.listed([]string{"b"})
	r.takesFindings()
	r.fresh("b")
	r.noted("b", 1)
	r.done("b")
	r.movesRead("a", "b")
	r.readEnds(0.25)
	r.scan()
}

func TestRead_ACommitWithoutTextNeedsAReaderToo(t *testing.T) {
	files := map[string][]secscan.File{"a binary file": {{Path: "b.png"}}, "another name": {{Path: "b.go", Was: "a.go"}}}
	all := []string{opus, sonnet, fable}
	for name, change := range files {
		for why, authors := range map[string][]string{"its author is not known": nil, "every model that could read it had a hand in it": all} {
			t.Run(name+", "+why, func(t *testing.T) {
				r := newRig(t)
				r.wrote("b", authors...)
				r.git.commits[sha("b")].Files = change
				r.lists(shop, "a", "b", "b")
				r.modelStep(r.modelled("a", "a"))
				r.rules("a", "b")
				r.listed([]string{"b"})
				r.fresh("b")
				r.readEnds(0)
				res := r.scan()
				assert.Empty(t, r.asked.calls)
				assert.Equal(t, "not read by a model: bbbbbbbb: "+why, r.why(res))

				r.asked.models["b"] = []string{opus}
				r.modelStep(r.modelled("b", "a"))
				r.listed([]string{"b"})
				r.takesFindings()
				r.fresh("b")
				r.done("b")
				r.movesRead("a", "b")
				r.readEnds(0)
				r.scan()
				assert.Empty(t, r.asked.calls, "there is no text to ask about")
			})
		}
	}
	t.Run("a merge that brings nothing of its own", func(t *testing.T) {
		r := newRig(t)
		r.merge("b", []secscan.File{adds("b.go", 1, "x")}, nil)
		r.lists(shop, "a", "b", "b")
		r.modelStep(r.modelled("a", "a"))
		r.rules("a", "b")
		r.listed([]string{"b"})
		r.fresh("b")
		r.done("b")
		r.movesRead("a", "b")
		r.readEnds(0)
		r.scan()
		assert.Empty(t, r.asked.calls)
	})
}
