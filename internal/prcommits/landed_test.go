package prcommits_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

// The pull request #1 of DEMO-1 (commit a) goes into the branch of DEMO-2 as b, and #2 of
// DEMO-2 (commits b and c) into main as d.

func TestLanded_ADeployMarksBoth(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.read()
	assert.Equal(t, model.StageBranch, w.rec("DEMO-1").Stage())
	assert.Empty(t, w.looks.asked)
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	w.read()

	d := w.rec("DEMO-1")
	assert.Equal(t, model.StageMerged, d.Stage())
	merged, all := d.AllMerged()
	assert.Len(t, merged, 1)
	assert.True(t, all)
	assert.True(t, d.AwaitsDeploy())
	assert.Contains(t, w.looks.asked, w.tasks["DEMO-1"], "it may be closed now")

	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, w.deploy(sha("d")))
	d = w.rec("DEMO-1")
	since, live := d.MergesLive()
	assert.True(t, live)
	assert.Equal(t, w.now, since)
	inMain, known := d.CommitLive(sha("a"))
	assert.True(t, known && inMain)

	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, w.rollback(sha("d")), "each once")
	assert.False(t, w.rec("DEMO-1").Live())
}

// GitHub tells of the merge into the branch after that of the branch, and of no push.
func TestLanded_TheEventComesLate(t *testing.T) {
	w := newWorld(t)
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	w.read()
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.read()
	assert.Equal(t, model.StageMerged, w.rec("DEMO-1").Stage())
	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, w.deploy(sha("d")))
}

// Only the list of commits says what came along, not the name of the branch.
func TestLanded_NotInTheMerge(t *testing.T) {
	w := newWorld(t)
	w.merge(2, "DEMO-2", "main", sha("d"), sha("c"))
	w.read()
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.read()
	assert.Equal(t, model.StageBranch, w.rec("DEMO-1").Stage())
	assert.Equal(t, []string{"DEMO-2"}, w.deploy(sha("d")))
	assert.NotContains(t, w.looks.asked, w.tasks["DEMO-1"])
}

func TestLanded_AfterTheDeploy(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	assert.Equal(t, []string{"DEMO-2"}, w.deploy(sha("d")), "nobody has read the list yet")
	released := w.now
	w.deploy(sha("e"), sha("d"))
	w.read()
	d := w.rec("DEMO-1")
	since, live := d.MergesLive()
	assert.True(t, live)
	assert.Equal(t, released, since, "the first release that had it")
	assert.True(t, d.Live())
}

// A release that does not have the merge says nothing of it.
func TestLanded_AfterAnotherDeploy(t *testing.T) {
	w := newWorld(t)
	w.merge(3, "DEMO-2", "main", sha("f"), sha("9"))
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	w.deploy(sha("f"))
	w.read()
	assert.Equal(t, model.StageMerged, w.rec("DEMO-1").Stage())
}

// Each write fails once; the next try of the same read ends in the same state.
func TestLanded_TheNextTryDoesTheRest(t *testing.T) {
	broken := errors.New("no database")
	for name, fail := range map[string]func(w *world) (repair func()){
		"it does not land": func(w *world) func() {
			w.recs.save = func(d *model.Delivery) error {
				if d.TaskKey == "DEMO-1" {
					return broken
				}
				return nil
			}
			return func() { w.recs.save = nil }
		},
		"it landed without its release": func(w *world) func() {
			w.recs.save = func(d *model.Delivery) error {
				if d.TaskKey == "DEMO-1" && len(d.Deploys) > 0 {
					return broken
				}
				return nil
			}
			return func() { w.recs.save = nil }
		},
		"nobody looks at it": func(w *world) func() {
			w.looks.err = broken
			return func() { w.looks.asked, w.looks.err = nil, nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
			w.read()
			w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
			w.deploy(sha("d"))
			repair := fail(w)
			require.ErrorIs(t, w.act.Run(t.Context(), w.reads[0]), broken)
			repair()
			w.read()
			assert.True(t, w.rec("DEMO-1").Live())
			assert.Contains(t, w.looks.asked, w.tasks["DEMO-1"])
		})
	}
}

// DEMO-1 goes into the branch of DEMO-2, that into the branch of DEMO-3, that into main.
func TestLanded_ThroughTwoBranches(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.merge(2, "DEMO-2", "hero/DEMO-3", sha("d"), sha("b"), sha("c"))
	w.read()
	assert.Equal(t, model.StageBranch, w.rec("DEMO-1").Stage())
	w.merge(3, "DEMO-3", "main", sha("f"), sha("d"), sha("e"))
	w.read()
	assert.Equal(t, []string{"DEMO-1", "DEMO-2", "DEMO-3"}, w.deploy(sha("f")))
}

// The marker has read its records when DEMO-1 lands, and DEMO-2 is not marked yet.
func TestService_Deploy_ATaskThatLandsMeanwhile(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.read()
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	w.recs.asked = w.read
	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, w.deploy(sha("d")))
	assert.True(t, w.rec("DEMO-1").Live())
}
