package automerge

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The move fails, and the ok is gone before the next try: the verdict that nobody was told
// does not stay in the record.
func TestSendBack_AFailedMoveThenWithdrawn(t *testing.T) {
	for name, b := range broken {
		w := newSweepWorld(t)
		b.setup(w)
		w.tasks.refuse = []error{errors.New("the database is away")}
		require.Error(t, w.sweep.Run(t.Context(), SweepInput{}), name)
		e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
		require.NotNil(t, e, name)
		assert.True(t, e.Untold, name)
		w.withdraw()
		w.in.Swept = true
		w.run(t)
		assert.Empty(t, w.tasks.moves, name)
		for _, c := range w.tasks.comments { // the back itself may be told
			assert.NotContains(t, c, b.says, name)
		}
		if e = w.recs.rec.FindAutoMerge("alice/portal", 7, sha1); e != nil {
			assert.Equal(t, model.AutoMergeNotMerged, e.Outcome, name)
		}
	}
}

// The verdict could not be taken back: the next look does it.
func TestSendBack_TakingBackFails(t *testing.T) {
	w := newSweepWorld(t)
	w.gh.repo.pr.MergeableState = "dirty"
	w.tasks.moving = func() { w.withdraw(); w.recs.failsNext() }
	w.in.Swept = true
	for range 2 {
		_, err := w.act.Run(t.Context(), w.in)
		require.NoError(t, err)
	}
	w.saidNothing(t, "dirty")
}

// The move was made and its comment failed. The next try finds something else: what the
// task was moved for is told, once.
func TestSendBack_AMadeMoveIsToldWhateverComesNext(t *testing.T) {
	for name, change := range map[string]func(w *sweepWorld){
		"a conflict now":             func(w *sweepWorld) { w.gh.repo.pr.MergeableState = "dirty" },
		"a hold on the pull request": (*sweepWorld).hold,
		"the ok is withdrawn":        (*sweepWorld).withdraw,
		"nothing changed":            func(*sweepWorld) {},
	} {
		for _, kind := range []string{"red", "ci never starts"} {
			w := newSweepWorld(t)
			keys := []string{"+a", "ra", "+a"}
			if kind == "ci never starts" && name == "the ok is withdrawn" { // a hold stops no start of checks
				keys = append(keys, "+b", "-b") // why it waits now is told once too
			}
			w.reserves(keys...)
			broken[kind].setup(w)
			w.tasks.failNext = 1
			require.Error(t, w.sweep.Run(t.Context(), SweepInput{}), "%s, %s", kind, name)
			change(w)
			w.in.Swept = true
			w.run(t)
			w.run(t)
			assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves, "%s, %s", kind, name)
			told := 0
			for _, c := range w.tasks.comments {
				if assert.NotEmpty(t, c) && strings.Contains(c, broken[kind].says) {
					told++
					assert.Contains(t, c, "back in progress", "%s, %s", kind, name)
				}
			}
			assert.Equal(t, 1, told, "%s, %s: %v", kind, name, w.tasks.comments)
			if kind == "ci never starts" {
				require.Len(t, w.tasks.blockers, 1, name)
				assert.Contains(t, w.tasks.blockers[0], "switch its workflow on")
			} else {
				assert.Empty(t, w.tasks.blockers, name)
			}
			e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
			require.NotNil(t, e)
			assert.False(t, e.LeftUntold(w.act.now()), "%s, %s", kind, name)
			assert.NotEqual(t, model.AutoMergeMerged, e.Outcome)
		}
	}
}

// The move for pull request 7 fails, and then pull request 8 of the same task takes it out of
// review: that is no move for 7, whatever 7 finds then.
func TestSendBack_AMoveForAnotherPullRequest(t *testing.T) {
	for change, now := range map[string]func(w *sweepWorld){"withdrawn": (*sweepWorld).withdraw, "held": (*sweepWorld).hold} {
		for _, other := range []bool{false, true} {
			w := newSweepWorld(t)
			broken["red"].setup(w)
			w.tasks.refuse = []error{errors.New("the database is away")}
			require.Error(t, w.sweep.Run(t.Context(), SweepInput{}))
			e8 := model.AutoMerge{Repo: "alice/portal", Number: 8, SHA: sha2, Outcome: model.AutoMergeCheckFailed, Reason: w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Reason}
			moved, err := w.tasks.MoveFor(t.Context(), w.tasks.task, taskmodel.StatusInProgress, sayKey(&e8), func(context.Context) (bool, error) { return true, nil })
			require.NoError(t, err)
			require.True(t, moved)
			if now(w); other {
				w.gh.repo.pr.MergeableState = "dirty"
			}
			w.in.Swept = true
			w.run(t)
			w.run(t)
			assert.Len(t, w.tasks.moves, 1, "%s, another verdict %v", change, other)
			assert.Empty(t, w.tasks.comments, "%s, another verdict %v", change, other)
			assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1), "%s, another verdict %v", change, other)
		}
	}
}

func TestSendBack_ToldBeforeTheReport(t *testing.T) {
	w := newSweepWorld(t)
	w.reserves("+a", "ra", "+a")
	broken["ci never starts"].setup(w)
	w.tasks.failNext = 1
	require.Error(t, w.sweep.Run(t.Context(), SweepInput{}))
	w.act.Tiers = &fakeTiers{on: true}
	w.gh.openErr = errors.New("502")
	require.NoError(t, w.act.ReportUnreadable(t.Context(), w.in, "502"))
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "ci did not start")
	require.Len(t, w.tasks.comments, 2)
	assert.Contains(t, w.tasks.comments[1], "502")
}

func TestSendBack_AWebhookTriedAgain(t *testing.T) {
	w := newSweepWorld(t)
	w.reserves("+a", "ra", "+a")
	broken["red"].setup(w)
	w.tasks.failNext = 1
	_, err := w.act.Run(t.Context(), w.in)
	require.Error(t, err)
	w.run(t)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "back in progress")
}

// The move was made and not told, and while the next try reads GitHub the task is handed over
// again: it is judged as it is now, and moved again when that still holds.
func TestSendBack_HandedOverAgainDuringTheRetry(t *testing.T) {
	for _, swept := range []bool{true, false} {
		for _, held := range []bool{true, false} {
			w := newSweepWorld(t)
			keys := []string{"+a", "ra", "+a"}
			if swept && held {
				keys = keys[:2] // nothing is told
			}
			w.reserves(keys...)
			broken["red"].setup(w)
			w.tasks.failNext, w.in.Swept = 1, swept
			_, err := w.act.Run(t.Context(), w.in)
			require.Error(t, err)
			w.gh.repo.reading = func() {
				w.tasks.task.StatusHistory = append(w.tasks.task.StatusHistory, taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedBy: "alice"})
				if w.tasks.task.Status = taskmodel.StatusReview; held {
					w.hold()
				}
			}
			w.run(t)
			if swept && held {
				assert.Len(t, w.tasks.moves, 1)
				assert.Empty(t, w.tasks.comments)
				continue
			}
			assert.Len(t, w.tasks.moves, 2, "swept %v, held %v", swept, held)
			require.Len(t, w.tasks.comments, 1, "swept %v, held %v", swept, held)
			assert.Contains(t, w.tasks.comments[0], "back in progress")
			assert.Equal(t, taskmodel.StatusInProgress, w.tasks.task.Status)
		}
	}
}

// A merge of another head waits to be finished, so nothing can be told now: the verdict of
// the move stays for the next look.
func TestSendBack_ToldAfterAMergeThatWaits(t *testing.T) {
	w := newSweepWorld(t)
	w.reserves("+a", "ra", "+a")
	broken["red"].setup(w)
	w.tasks.failNext, w.in.Swept = 1, true
	_, err := w.act.Run(t.Context(), w.in)
	require.Error(t, err)
	w.gh.repo.pr.MergeableState = "dirty"
	w.recs.refuses(telling, func() {
		w.recs.rec.Unanswered = []model.UnansweredHold{{Repo: "alice/portal", Number: 7, Since: w.act.now()}}
	})
	assert.Equal(t, mergeWait, w.run(t).Reason)
	assert.Empty(t, w.tasks.comments)
	w.recs.rec.Unanswered = nil
	w.run(t)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "ci red")
}
