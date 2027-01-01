package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
)

// forgotten expects the move of site, whose checkpoint for the model is gone, to be refused.
func (r *rig) forgotten() {
	r.reads.EXPECT().MoveRead(alice, r.id, 0, 0, site, "", sha("x")).Return(secscan.ErrMoved).Once()
}

// turnedOff is the record after the model was turned off, and on again when again is set.
func (r *rig) turnedOff(rules string, again bool) *model.Scan {
	s := r.on(rules, "x")
	s.Models, s.ReadOffs, s.Version = again, 1, 2
	return s
}

func TestRead_TurnedOffMeanwhile(t *testing.T) {
	for name, again := range map[string]bool{"off": false, "off and on again": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.wrote("b", opus)
			r.wrote("c", opus)
			r.modelStep(r.modelled("a", "a"))
			off := r.turnedOff("a", again)
			r.question("b", sonnet, func() { r.holds(off) }).Return(reply(nothing, sonnet), nil).Once()
			r.lists(shop, "a", "c", "b", "c")
			r.rules("a", "c")
			r.listed([]string{"b", "c"})
			r.fresh("b", "c")
			r.noted("b", 1)
			r.done("b") // and no move of shop for what a model read
			r.forgotten()
			r.readEnds(0.25)
			res := r.scan()
			assert.Len(t, r.asked.calls, 1)
			assert.Contains(t, r.why(res), "it was turned off during the scan")
			assert.False(t, off.ReadPassable(&res.Read.Problems[0]))
		})
	}
}

// The last commit is read when it is turned off: only the move is left.
func TestRead_TurnedOffBeforeTheMove(t *testing.T) {
	r := newRig(t)
	r.wrote("b", opus)
	r.modelStep(r.modelled("a", "a"))
	r.question("b", sonnet, func() { r.holds(r.turnedOff("b", true)) }).Return(reply(nothing, sonnet), nil).Once()
	r.lists(shop, "a", "b", "b")
	r.rules("a", "b")
	r.listed([]string{"b"})
	r.fresh("b")
	r.noted("b", 1)
	r.done("b")
	// Offered as of before it was off: TestMongo_ALateCheckpointOfAModelIsRefused.
	r.reads.EXPECT().MoveRead(alice, r.id, 0, 0, shop, sha("a"), sha("b")).Return(secscan.ErrMoved).Once()
	r.forgotten()
	r.readEnds(0.25)
	assert.Empty(t, r.scan().Read.Problems)
}

func TestRead_PassedMeanwhile(t *testing.T) {
	r := newRig(t)
	r.wrote("b")
	r.wrote("c", opus)
	r.wrote("d", opus)
	passed := r.modelled("d", "b")
	r.modelStep(r.modelled("b", "a"))
	r.question("c", sonnet, func() { r.holds(passed) }).Return(reply(nothing, sonnet), nil).Once()
	r.lists(shop, "b", "d", "c", "d")
	r.lists(shop, "a", "d", "b", "c", "d")
	r.rules("b", "d")
	r.listed([]string{"b", "c", "d"})
	r.fresh("b", "c", "d")
	r.noted("c", 1)
	r.done("c") // no move: a person moved it
	r.readEnds(0.25)
	res := r.scan()
	assert.Len(t, r.asked.calls, 1, "the next scan reads what is left")
	assert.Contains(t, r.why(res), "somebody let the scan go on")

	r.says("d", sonnet, nothing)
	r.modelStep(passed)
	r.listed([]string{"c", "d"}, "c")
	r.takesFindings()
	r.fresh("d")
	r.noted("d", 1)
	r.done("d")
	r.movesRead("b", "d")
	r.readEnds(0.25)
	r.scan()
	assert.Equal(t, []string{"c " + sonnet, "d " + sonnet}, r.asked.calls)
}
