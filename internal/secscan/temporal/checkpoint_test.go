package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScan_StoppedBeforeTheCheckpoint(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.lists(shop, "a", "b", "b")
	before := r.on("a", "x")
	r.step(before)
	r.takesFindings()
	r.store.EXPECT().Move(alice, r.id, 0, shop, sha("a"), sha("b")).Return(errNotDone).Times(attempts)
	r.ends()
	res := r.scan()
	require.Len(t, res.Problems, 1)
	assert.False(t, r.passable(before, 0), "the next scan tries again")

	r.push(shop, "c", starts)
	r.lists(shop, "a", "c", "b", "c")
	r.step(before)
	r.takesFindings()
	r.moves(shop, "a", "c")
	r.ends()
	r.scan()
	assert.Equal(t, []string{"b exec b.go", "c exec c.go"}, r.found())
}

// The store takes the repeated move as done: TestMongo_AMoveThatFailsOrLosesItsAnswer.
func TestScan_LostAnswerOfTheCheckpoint(t *testing.T) {
	r := newRig(t)
	for _, c := range []struct{ stored, from, to string }{{"", "", "a"}, {"a", "a", "b"}} {
		if c.to == "b" {
			r.push(shop, "b", starts)
			r.lists(shop, "a", "b", "b")
		}
		r.step(r.on(c.stored, "x"))
		if c.stored != "" {
			r.takesFindings()
		}
		r.store.EXPECT().Move(alice, r.id, 0, shop, sha(c.from), sha(c.to)).Return(errAnswerLost).Once()
		r.moves(shop, c.from, c.to)
		r.ends()
		assert.Empty(t, r.scan().Problems)
	}
}

func TestScan_APushMeanwhile(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.git.commit(shop, "b", r.git.commits[sha("b")], nil, func() { r.push(shop, "c", starts) })
	r.lists(shop, "a", "b", "b")
	r.lists(shop, "b", "c", "c")
	r.step(r.on("a", "x"))
	r.takesFindings()
	r.moves(shop, "a", "b")
	r.ends()
	r.scan()
	assert.Equal(t, []string{"b exec b.go"}, r.found())

	r.step(r.on("b", "x"))
	r.takesFindings()
	r.moves(shop, "b", "c")
	r.ends()
	r.scan()
	assert.Equal(t, []string{"c exec c.go"}, r.found())
}
