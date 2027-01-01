package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan/model"
)

const noValid = "not read by a model: bbbbbbbb: the model gave no valid answer"

// stuckAt is a step in which the rules have read b and the model has not.
func (r *rig) stuckAt(have *model.Read, usd float64) *model.Result {
	r.t.Helper()
	r.modelStep(r.modelled("b", "a"))
	r.listed([]string{"b"})
	r.takesFindings()
	r.record("b", have)
	r.readEnds(usd)
	return r.scan()
}

func TestRead_ABadAnswerIsPaidToo(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.says("b", sonnet, "I see no problem.")
	r.lists(shop, "a", "b", "b")
	r.allow = 1
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	r.fresh("b")
	r.noted("b", 1) // and no move of what a model read
	r.readEnds(0.25)
	res := r.scan()
	assert.Len(t, r.asked.calls, 1, "the first answer used up the limit")
	bad := r.answers()
	require.Len(t, bad, 1)
	assert.Equal(t, model.BadKey(r.onlyPart("b"), sonnet), bad[0].Bad)
	assert.Empty(t, bad[0].Part)
	assert.InDelta(t, 0.25, bad[0].Call.USD, 1e-9)
	assert.InDelta(t, 0.25, res.Read.USD, 1e-9)

	r.allow = 0
	r.says("b", sonnet, "a", "b")
	r.modelStep(r.modelled("b", "a"))
	r.listed([]string{"b"})
	r.takesFindings()
	r.record("b", r.useless("b", sonnet, 1))
	r.noted("b", 2)
	r.readEnds(0.5)
	res = r.scan()
	assert.Len(t, r.asked.calls, 3, "the answer of the scan before counts")
	assert.InDelta(t, 0.5, res.Read.USD, 1e-9)
	assert.Equal(t, noValid, r.why(res))
	assert.True(t, r.modelled("b", "a").ReadPassable(&res.Read.Problems[0]))

	res = r.stuckAt(r.useless("b", sonnet, 3), 0)
	assert.Len(t, r.asked.calls, 3, "it is not paid again for the same")
	assert.Equal(t, noValid, r.why(res))

	r.asked.models["b"] = []string{sonnet}
	r.says("b", opus, nothing)
	r.modelStep(r.modelled("b", "a"))
	r.listed([]string{"b"})
	r.takesFindings()
	r.record("b", r.useless("b", sonnet, 3))
	r.noted("b", 1)
	r.done("b")
	r.movesRead("a", "b") // another model may do better
	r.readEnds(0.5)
	r.scan()
}

// Each useless answer uses up the limit of its day.
func TestRead_UselessAnswersCountAcrossDays(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.says("b", sonnet, "a", "b", "c")
	r.lists(shop, "a", "b", "b")
	for day := 1; day <= 3; day++ { // each step of the rig is a week later
		r.allow = day
		if day == 1 {
			r.modelStep(r.modelled("a", "a"))
			r.rules("a", "b")
		} else {
			r.modelStep(r.modelled("b", "a"))
			r.takesFindings()
		}
		r.listed([]string{"b"})
		r.record("b", r.useless("b", sonnet, day-1))
		r.noted("b", 1) // no move of what a model read
		r.readEnds(0.25)
		r.scan()
		assert.Len(t, r.asked.calls, day)
	}
	r.allow = 0
	res := r.stuckAt(r.useless("b", sonnet, 3), 0)
	assert.Len(t, r.asked.calls, 3, "no fourth question")
	assert.Equal(t, noValid, r.why(res))
	assert.True(t, r.modelled("b", "a").ReadPassable(&res.Read.Problems[0]))
}

// A useless answer is stored, and the step ends before it knows that.
func TestRead_UselessAnswersCountAcrossTries(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.says("b", sonnet, "a", "b", "c")
	r.lists(shop, "a", "b", "b")
	r.modelStep(r.modelled("a", "a"))
	r.rules("a", "b")
	r.listed([]string{"b"})
	for tries := range 3 {
		r.record("b", r.useless("b", sonnet, tries))
	}
	r.reads.EXPECT().Answered(alice, r.id, shop, sha("b"), r.paid(badOnly)).Return(errAnswerLost).Twice()
	r.reads.EXPECT().Answered(alice, r.id, shop, sha("b"), r.paid(badOnly)).Return(nil).Once()
	r.readEnds(0.75)
	res := r.scan()
	assert.Len(t, r.asked.calls, 3)
	paid := r.answers()
	require.Len(t, paid, 3)
	for _, a := range paid {
		assert.Equal(t, model.BadKey(r.onlyPart("b"), sonnet), a.Bad)
		assert.InDelta(t, 0.25, a.Call.USD, 1e-9)
	}
	assert.InDelta(t, 0.75, res.Read.USD, 1e-9)
	assert.Equal(t, noValid, r.why(res))
}
