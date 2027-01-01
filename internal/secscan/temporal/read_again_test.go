package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Nothing that was pushed while no model read is paid for later. The store forgets where
// a model stood and its last result: TestMongo_TurnedOffForgetsWhereAModelStood.
func TestRead_TurnedOnAgainStartsWhereTheReposStand(t *testing.T) {
	for name, offs := range map[string]struct{ scan, read int }{"the model": {0, 1}, "the scan": {1, 0}} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.wrote("b", opus)
			r.lists(shop, "a", "b", "b")
			on := r.on("a", "x")
			on.Models, on.Offs, on.ReadOffs = true, offs.scan, offs.read
			r.modelStep(on)
			r.takesFindings()
			r.store.EXPECT().Move(alice, r.id, offs.scan, shop, sha("a"), sha("b")).Return(nil).Once()
			r.reads.EXPECT().ReadInFull(alice, r.id, shop, []string(nil)).Return(nil, nil).Once()
			r.reads.EXPECT().ReadInFull(alice, r.id, site, []string(nil)).Return(nil, nil).Once()
			for repo, head := range map[string]string{shop: "b", site: "x"} {
				r.reads.EXPECT().MoveRead(alice, r.id, offs.scan, offs.read, repo, "", sha(head)).Return(nil).Once()
			}
			r.readEnds(0)
			r.scan()
			assert.Empty(t, r.asked.calls)

			r.wrote("c", opus)
			r.says("c", sonnet, nothing)
			r.lists(shop, "b", "c", "c")
			s := r.modelled("b", "b")
			s.EveryDays, s.Offs, s.ReadOffs = 1, offs.scan, offs.read
			r.modelStep(s)
			r.takesFindings()
			r.store.EXPECT().Move(alice, r.id, offs.scan, shop, sha("b"), sha("c")).Return(nil).Once()
			r.listed([]string{"c"})
			r.fresh("c")
			r.noted("c", 1)
			r.done("c")
			r.reads.EXPECT().MoveRead(alice, r.id, offs.scan, offs.read, shop, sha("b"), sha("c")).Return(nil).Once()
			r.readEnds(0.25)
			r.scan()
			assert.Equal(t, []string{"c " + sonnet}, r.asked.calls)
		})
	}
}
