package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// telling: a verdict on the head is reserved.
func telling(d *model.Delivery) bool {
	e := d.FindAutoMerge("alice/portal", 7, sha1)
	return e != nil && !e.Telling.IsZero()
}

// broken are the three verdicts of the sweep that take a task out of review.
var broken = map[string]struct {
	setup func(w *sweepWorld)
	says  string
}{
	"dirty": {func(w *sweepWorld) { w.gh.repo.pr.MergeableState = "dirty" }, "conflicts with main"},
	"red": {func(w *sweepWorld) {
		w.gh.repo.checks = append(w.gh.repo.checks, ciCheck("build", "failure"))
	}, "ci red"},
	"ci never starts": {func(w *sweepWorld) {
		now := w.clock()
		w.recs.rec.CIAsks = []model.CIAsk{{Repo: "alice/portal", Number: 7, SHA: sha1, At: *now, Put: true, Again: true}}
		*now = now.Add(model.CIAskAgain)
	}, "ci did not start"},
}

func (w *sweepWorld) withdraw() {
	w.said.add(taskmodel.ReviewBack, sha1, codexSession, actor.TypeAgent)
}

func (w *sweepWorld) saidNothing(t *testing.T, name string) {
	t.Helper()
	assert.Empty(t, w.tasks.moves, name)
	assert.Empty(t, w.tasks.comments, name)
	assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1), "%s: no verdict that was not told", name)
}

func TestSendBack_WithdrawnWhileTheRecordIsStale(t *testing.T) {
	for name, b := range broken {
		w := newSweepWorld(t)
		b.setup(w)
		w.recs.refuses(telling, w.withdraw)
		w.tick(t)
		w.saidNothing(t, name)
	}
	// The notice before the second label moves nothing, and is not said either.
	w := newSweepWorld(t)
	now := w.clock()
	w.recs.rec.CIAsks = []model.CIAsk{{Repo: "alice/portal", Number: 7, SHA: sha1, At: *now, Put: true}}
	w.gh.repo.pr.Labels = []string{"ci"}
	*now = now.Add(model.CIStartGrace)
	w.recs.refuses(telling, w.withdraw)
	w.tick(t)
	w.saidNothing(t, "the notice")
}

func TestSendBack_HeldBeforeTheMove(t *testing.T) {
	for name, b := range broken {
		for what, change := range map[string]func(w *sweepWorld){
			"the task is on hold":        func(w *sweepWorld) { w.tasks.task.PutOnHold() },
			"a hold on the pull request": (*sweepWorld).hold,
			"the ok is withdrawn":        (*sweepWorld).withdraw,
			"another head":               func(w *sweepWorld) { w.recs.rec.PRs[0].HeadSHA = sha2 },
			"somebody moved the task":    func(w *sweepWorld) { w.tasks.task.Status = taskmodel.StatusTodo },
		} {
			if name == "ci never starts" && what == "a hold on the pull request" {
				continue // a hold stops the merge, not the news that no check started
			}
			w := newSweepWorld(t)
			b.setup(w)
			w.tasks.moving = func() { change(w) }
			w.tick(t)
			require.Nil(t, w.tasks.moving, "%s, %s", name, what)
			w.saidNothing(t, name+", "+what)
		}
	}
}

func TestSendBack_CheckedOnEveryTry(t *testing.T) {
	for name, b := range broken {
		w := newSweepWorld(t)
		b.setup(w)
		w.tasks.racing = w.withdraw
		w.tick(t)
		require.Nil(t, w.tasks.racing, name)
		w.saidNothing(t, name)
	}
}

func TestSendBack_ToldWhenItStandsAgain(t *testing.T) {
	for name, b := range broken {
		w := newSweepWorld(t)
		b.setup(w)
		w.tasks.moving = w.withdraw
		w.tick(t)
		w.saidNothing(t, name)
		w.said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
		w.tick(t)
		w.tick(t)
		assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves, name)
		require.Len(t, w.tasks.comments, 1, name)
		assert.Contains(t, w.tasks.comments[0], b.says)
		assert.Contains(t, w.tasks.comments[0], "back in progress")
	}
}

// The same verdict is in the record, and a person took the task out of review: that is no
// move of a look that died, so nothing is told about it.
func TestSendBack_AMoveOfSomebodyElse(t *testing.T) {
	for _, by := range []string{"alice", model.AutoMergeActor} { // the step of a person has no verdict
		w := newSweepWorld(t)
		keys := []string{"+a", "ra", "+a"}
		if by == "alice" {
			keys = keys[:2] // nothing is told
		}
		w.reserves(keys...)
		w.gh.repo.pr.MergeableState, w.tasks.failNext = "dirty", 1
		require.Error(t, w.sweep.Run(t.Context(), SweepInput{}))
		if last := &w.tasks.task.StatusHistory[len(w.tasks.task.StatusHistory)-1]; by == "alice" {
			last.ChangedBy, last.MovedFor = by, ""
		}
		w.in.Swept = true
		w.run(t)
		if by == "alice" {
			assert.Empty(t, w.tasks.comments)
			continue
		}
		require.Len(t, w.tasks.comments, 1)
		assert.Contains(t, w.tasks.comments[0], "back in progress")
	}
}

// The check is asked again when somebody saved the task between it and the write.
func TestMoveFor_AskedOnEveryTry(t *testing.T) {
	const review = taskmodel.StatusReview
	tasks := &racingTasks{t: taskmodel.Task{Status: review}}
	seen, asked := tasks.t, 0
	moved, err := ServiceTasks{Tasks: tasks}.MoveFor(t.Context(), &seen, taskmodel.StatusInProgress, "k", func(context.Context) (bool, error) {
		asked++
		tasks.t.Rev++ // a comment, a title: the task stays in its round
		return asked == 1, nil
	})
	require.NoError(t, err)
	assert.False(t, moved)
	assert.Equal(t, 2, asked)
	assert.Equal(t, review, tasks.t.Status)
}

func TestStartCI_ASecondTimeoutUnderAHold(t *testing.T) {
	w := newSweepWorld(t)
	broken["ci never starts"].setup(w)
	w.hold()
	w.tick(t)
	w.tick(t)
	assert.Equal(t, sentBackOnce, w.tasks.moves)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "ci did not start")
	assert.Empty(t, w.gh.repo.merges)
}
