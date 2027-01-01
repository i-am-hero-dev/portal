package prcommits_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

// saves runs then once, right before the first save of the task's record that is of this kind.
func (w *world) saves(key string, of func(d *model.Delivery) bool, then func()) {
	w.recs.save = func(d *model.Delivery) error {
		if d.TaskKey == key && of(d) {
			w.recs.save = nil
			then()
		}
		return nil
	}
}

func dropped(d *model.Delivery) bool { return !released(d) }

func released(d *model.Delivery) bool { return len(d.Deploys) > 0 }

// landOnly runs the reads while no record but that of the task from can be saved with a
// release: the others land, and their copy waits for its next try.
func (w *world) landOnly(from string) {
	w.t.Helper()
	broken := errors.New("no database")
	w.recs.save = func(d *model.Delivery) error {
		if d.TaskKey != from && released(d) {
			return broken
		}
		return nil
	}
	for range 2 {
		for _, in := range w.reads {
			if err := w.act.Run(w.t.Context(), in); err != nil {
				require.ErrorIs(w.t, err, broken)
			}
		}
	}
	w.recs.save = nil
	require.Equal(w.t, model.StageMerged, w.rec("DEMO-1").Stage())
}

// try is the next try of the read of one pull request.
func (w *world) try(pr int) {
	w.t.Helper()
	for _, in := range w.reads {
		if in.PR == pr {
			require.NoError(w.t, w.act.Run(w.t.Context(), in))
		}
	}
}

func rolledBack(t *testing.T, w *world) {
	t.Helper()
	assert.False(t, w.rec("DEMO-1").Live())
	assert.False(t, w.rec("DEMO-2").Live())
	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, w.deploy(sha("e"), sha("d")))
	assert.True(t, w.rec("DEMO-1").Live() && w.rec("DEMO-2").Live())
}

// DEMO-1 has read that d is released, and the whole rollback runs before that is saved.
func TestLanded_ARollbackDuringTheCopy(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	w.deploy(sha("d"))
	ran := false
	w.saves("DEMO-1", released, func() {
		ran = true
		assert.Equal(t, []string{"DEMO-2"}, w.rollback(sha("d")))
	})
	w.read()
	require.True(t, ran)
	rolledBack(t, w)
}

// The rollback found nothing to drop for DEMO-1, which copies the release before it is
// taken from DEMO-2.
func TestLanded_ACopyDuringTheRollback(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	w.deploy(sha("d"))
	w.landOnly("DEMO-2")

	copied := false
	w.saves("DEMO-2", dropped, func() {
		w.read()
		copied = w.rec("DEMO-1").Live()
	})
	assert.Equal(t, []string{"DEMO-2", "DEMO-1"}, w.rollback(sha("d")))
	require.True(t, copied)
	rolledBack(t, w)
}

// DEMO-1 lands with nothing released, and the whole deploy runs before its next save.
func TestLanded_ADeployDuringTheCopy(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	ran := false
	w.saves("DEMO-1", func(d *model.Delivery) bool { return d.Stage() == model.StageMerged }, func() {
		ran = true
		w.deploy(sha("d"))
	})
	w.read()
	require.True(t, ran)
	assert.True(t, w.rec("DEMO-1").Live() && w.rec("DEMO-2").Live())
}

// DEMO-2 copies from DEMO-3 before that one is dropped, and DEMO-1 from DEMO-2 before the
// copy there is dropped.
func TestLanded_ACopyOfACopyDuringTheRollback(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.merge(2, "DEMO-2", "hero/DEMO-3", sha("f"), sha("b"), sha("c"))
	w.merge(3, "DEMO-3", "main", sha("d"), sha("f"), sha("e"))
	w.deploy(sha("d"))
	w.landOnly("DEMO-3")
	copied := false
	w.saves("DEMO-3", dropped, func() {
		w.try(2)
		w.saves("DEMO-2", dropped, func() {
			w.try(1)
			copied = w.rec("DEMO-1").Live()
		})
	})
	assert.ElementsMatch(t, []string{"DEMO-1", "DEMO-2", "DEMO-3"}, w.rollback(sha("d")), "each once")
	require.True(t, copied)
	for _, key := range []string{"DEMO-1", "DEMO-2", "DEMO-3"} {
		assert.False(t, w.rec(key).Live(), key)
	}
}

// The next deploy is marked at any time of the rollback, also one of the same commit: it
// came later, so it counts for both tasks alike.
func TestLanded_ADeployDuringTheRollback(t *testing.T) {
	for _, before := range []string{"DEMO-1", "DEMO-2"} {
		for _, head := range []string{"e", "d"} {
			for round := 1; round <= 2; round++ {
				t.Run(fmt.Sprintf("%s round %d head %s", before, round, head), func(t *testing.T) {
					w := newWorld(t)
					w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
					w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
					w.read()
					w.deploy(sha("d"))
					checked := map[bson.ObjectID]time.Time{}
					w.svc.SetWentLive(func(_ context.Context, id bson.ObjectID, since time.Time) error {
						checked[id] = since
						return nil
					})
					ran := false
					deploy := func() {
						ran = true
						w.deploy(sha(head), sha("d"))
					}
					if round == 2 {
						first := deploy
						deploy = func() { w.saves(before, dropped, first) }
					}
					w.saves(before, dropped, deploy)
					assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, w.rollback(sha("d")))
					require.True(t, ran)
					for _, key := range []string{"DEMO-1", "DEMO-2"} {
						since, live := w.rec(key).MergesLive()
						assert.True(t, live && w.rec(key).Live(), key)
						assert.True(t, w.now.Equal(since), "%s: live since the later deploy", key)
						assert.True(t, w.now.Equal(checked[w.rec(key).TaskID]), "%s: production is checked again", key)
					}
				})
			}
		}
	}
}

// DEMO-2 has another merge e, which is deployed without d while d is rolled back. DEMO-1
// has only d: it does not take the release of e from DEMO-2.
func TestLanded_ADeployOfAnotherCommitDuringTheRollback(t *testing.T) {
	w := newWorld(t)
	w.merge(1, "DEMO-1", "hero/DEMO-2", sha("b"), sha("a"))
	w.merge(2, "DEMO-2", "main", sha("d"), sha("b"), sha("c"))
	w.merge(4, "DEMO-2", "main", sha("e"), sha("9"))
	w.deploy(sha("d"))
	w.landOnly("DEMO-2")
	copied := false
	w.saves("DEMO-2", func(*model.Delivery) bool { return true }, func() {
		w.deploy(sha("e"))
		w.read()
		copied = w.rec("DEMO-1").Live()
	})
	w.rollback(sha("d"))
	require.True(t, copied)
	assert.False(t, w.rec("DEMO-1").Live())
	for _, key := range []string{"DEMO-1", "DEMO-2"} {
		_, live := w.rec(key).MergesLive()
		assert.False(t, live, key)
	}
}
