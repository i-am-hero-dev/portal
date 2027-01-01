package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// endedReviews writes down whose reviews were ended, and fails that many times first.
type endedReviews struct {
	heads []string
	fail  int
}

func (e *endedReviews) EndReviews(_ context.Context, _ bson.ObjectID, _, sha string) error {
	if e.fail > 0 {
		e.fail--
		return errors.New("no database")
	}
	e.heads = append(e.heads, sha)
	return nil
}

// unapprovedWorld is the sweep over a pull request that has no ok and conflicts.
func unapprovedWorld(t *testing.T) (*sweepWorld, *endedReviews) {
	t.Helper()
	w, ended := newSweepWorld(t), &endedReviews{}
	w.said.list, w.act.Reviewing = nil, ended
	w.gh.repo.pr.MergeableState = "dirty"
	return w, ended
}

var sentBackOnce = []string{taskmodel.StatusInProgress}

func TestConflictLook_SendsBackAndEndsReviews(t *testing.T) {
	w, ended := unapprovedWorld(t)
	w.tick(t)
	assert.Zero(t, w.asked+w.looks, "the schedule is for approved ones")
	w.push(t, "alice/portal")
	assert.Equal(t, sentBackOnce, w.tasks.moves)
	assert.Equal(t, []string{sha1}, ended.heads)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "PR #7 not merged: the PR conflicts with main. The task is back in progress")
	assert.Equal(t, model.AutoMergeConflict, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome)
	assert.Empty(t, w.gh.repo.labelled, "no CI for it")
	assert.Empty(t, w.gh.repo.merges)
}

func TestConflictLook_Computing(t *testing.T) {
	for name, then := range map[string]struct {
		state string
		moves []string
	}{"dirty": {"dirty", sentBackOnce}, "clean": {"clean", nil}, "blocked by red checks": {"blocked", nil}} {
		w, _ := unapprovedWorld(t)
		w.gh.repo.pr.MergeableState = "unknown"
		w.gh.repo.checks = []Check{ciCheck("build", "failure")}
		in := Input{TenantID: "u1", TaskID: w.tasks.task.ID.Hex(), Repo: "alice/portal", PR: 7, SHA: sha1, Swept: true, ConflictOnly: true}
		res, err := w.act.Run(t.Context(), in)
		require.NoError(t, err, name)
		assert.Equal(t, Result{Action: ActionWait, Reason: mergeableWait}, res, name)
		assert.Empty(t, w.tasks.moves, name)
		w.gh.repo.pr.MergeableState = then.state
		_, err = w.act.Run(t.Context(), in)
		require.NoError(t, err, name)
		assert.Equal(t, then.moves, w.tasks.moves, name)
		assert.Len(t, w.tasks.comments, len(then.moves), name)
	}
}

func TestConflictLook_HeadMovedBeforeTheMove(t *testing.T) {
	for name, change := range map[string]func(r *fakeRepo){
		"a push":            func(r *fakeRepo) { r.pr.HeadSHA = sha2 },
		"closed":            func(r *fakeRepo) { r.pr.Open = false },
		"the conflict went": func(r *fakeRepo) { r.pr.MergeableState = "clean" },
		"another base":      func(r *fakeRepo) { r.pr.BaseRef = "release" },
	} {
		w, ended := unapprovedWorld(t)
		r := w.gh.repo
		r.reading = func() { r.reading = func() { change(r) } } // before the second read
		w.push(t, "alice/portal")
		assert.Empty(t, w.tasks.moves, name)
		assert.Empty(t, w.tasks.comments, name)
		assert.Empty(t, ended.heads, name)
	}
}

func TestConflictLook_NotTaken(t *testing.T) {
	hold := []model.PRHold{{Reason: "wait", At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
	for name, change := range map[string]func(w *sweepWorld){
		"task on hold": func(w *sweepWorld) { w.tasks.task.PutOnHold() },
		"in progress":  func(w *sweepWorld) { w.tasks.task.Status = taskmodel.StatusInProgress },
		"held PR":      func(w *sweepWorld) { w.recs.rec.PRs[0].Holds = hold },
		"auto-merge off": func(w *sweepWorld) {
			w.act.Settings = fakeSettings{on: false}
		},
		"hold put on before the move": func(w *sweepWorld) {
			w.tasks.moving = func() { w.recs.rec.PRs[0].Holds = hold }
		},
		"moved before the move": func(w *sweepWorld) {
			w.tasks.moving = func() { w.tasks.task.Status = taskmodel.StatusInProgress }
		},
	} {
		w, ended := unapprovedWorld(t)
		change(w)
		w.push(t, "alice/portal")
		assert.Empty(t, w.tasks.moves, name)
		assert.Empty(t, w.tasks.comments, name)
		assert.Empty(t, ended.heads, name)
	}
}

func TestConflictLook_OncePerHead(t *testing.T) {
	w, ended := unapprovedWorld(t)
	w.push(t, "alice/portal")
	w.push(t, "alice/portal")
	w.tasks.task.Status = taskmodel.StatusReview // handed over again with the same head
	w.push(t, "alice/portal")
	assert.Equal(t, sentBackOnce, w.tasks.moves)
	assert.Len(t, w.tasks.comments, 1)
	assert.Len(t, ended.heads, 1)
}

func TestConflictLook_RetryAfterTheMove(t *testing.T) {
	for name, fail := range map[string]func(w *sweepWorld, e *endedReviews){
		"ending the reviews": func(_ *sweepWorld, e *endedReviews) { e.fail = 1 },
		"the comment": func(w *sweepWorld, _ *endedReviews) {
			w.reserves("+a", "ra", "+a")
			w.tasks.failNext = 1
		},
	} {
		w, ended := unapprovedWorld(t)
		fail(w, ended)
		require.Error(t, w.sweep.Run(t.Context(), SweepInput{TenantID: "u1", ProjectID: w.tasks.task.ProjectID.Hex(), Repo: "alice/portal"}), name)
		in := Input{TenantID: "u1", TaskID: w.tasks.task.ID.Hex(), Repo: "alice/portal", PR: 7, SHA: sha1, Swept: true, ConflictOnly: true}
		for range 2 { // Temporal tries the activity again
			_, err := w.act.Run(t.Context(), in)
			require.NoError(t, err, name)
		}
		assert.Equal(t, sentBackOnce, w.tasks.moves, name)
		require.Len(t, w.tasks.comments, 1, name)
		assert.NotEmpty(t, ended.heads, name)
	}
}

// The pull request was opened while the task was in work, and its conflict was told then.
func TestConflictLook_ConflictSeenBeforeTheHandOver(t *testing.T) {
	w, ended := unapprovedWorld(t)
	w.reserves("+a", "-a") // the same words are not said twice
	w.tasks.task.Status = taskmodel.StatusInProgress
	w.run(t) // the look of an event: it says the conflict and moves nothing
	require.Empty(t, w.tasks.moves)
	w.tasks.task.Status = taskmodel.StatusReview
	w.push(t, "alice/portal")
	assert.Equal(t, sentBackOnce, w.tasks.moves)
	assert.Equal(t, []string{sha1}, ended.heads)
	assert.Len(t, w.tasks.comments, 1)
}

// The process stopped after the move: the entry is still held as being told.
func TestConflictLook_TheFirstTryDied(t *testing.T) {
	w, ended := unapprovedWorld(t)
	now := w.clock()
	ended.fail = 1
	in := Input{TenantID: "u1", TaskID: w.tasks.task.ID.Hex(), Repo: "alice/portal", PR: 7, SHA: sha1, Swept: true, ConflictOnly: true}
	_, err := w.act.Run(t.Context(), in)
	require.Error(t, err)
	e := w.recs.rec.FindAutoMerge("alice/portal", 7, sha1)
	e.Untold, e.Telling, e.At = false, bson.NewObjectID(), *now

	res, err := w.act.Run(t.Context(), in)
	require.NoError(t, err)
	assert.Equal(t, ActionWait, res.Action)
	*now = now.Add(time.Hour)
	_, err = w.act.Run(t.Context(), in)
	require.NoError(t, err)
	assert.Equal(t, sentBackOnce, w.tasks.moves)
	assert.Equal(t, []string{sha1}, ended.heads)
	assert.Len(t, w.tasks.comments, 1)
}

// A conflict sends the unapproved head back once, with its reviews ended.
func TestConflictLook_EveryConflictBackEndsReviews(t *testing.T) {
	w, ended := unapprovedWorld(t)
	w.run(t)
	assert.Equal(t, sentBackOnce, w.tasks.moves)
	assert.Equal(t, []string{sha1}, ended.heads)
	_, stands := w.tasks.task.ConflictBack()
	assert.True(t, stands, "the look of an event makes a back too")
}
