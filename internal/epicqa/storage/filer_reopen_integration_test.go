//go:build integration

package storage_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// again stores a later round that says all of open is still open.
func (r *filerRig) again(open ...model.Finding) *model.Round {
	r.t.Helper()
	subs, err := r.tasks.FindByParentID(r.ctx, r.epic.ID)
	require.NoError(r.t, err)
	epic := r.epicNow()
	prev, err := r.rounds.Latest(r.ctx, r.epic.ID, false)
	require.NoError(r.t, err)
	rd := &model.Round{ID: bson.NewObjectID(), TenantID: tenant.Get(r.ctx), ProjectID: epic.ProjectID, EpicID: epic.ID, EpicKey: epic.Key,
		Number: prev.Number + 1, After: prev.Number, Open: open, State: model.StateWalking,
		Contract: model.Freeze(epic, nil, subs), Repo: "acme/shop", SHA: "a1a1a1a1", RunID: bson.NewObjectID(), CreatedAt: utc.Now()}
	require.NoError(r.t, r.rounds.Add(r.ctx, rd))
	end := &model.End{State: model.StateFound, Posted: true}
	for _, f := range open {
		end.Rechecks = append(end.Rechecks, model.Recheck{Key: f.Key, State: model.RecheckOpen, Evidence: "still 0 rows"})
		end.Carried = append(end.Carried, model.Filing{Key: f.Key, Kind: f.Kind, State: model.FilingPending, Carried: true})
	}
	ok, err := r.rounds.End(r.ctx, rd.ID, end, utc.Now())
	require.NoError(r.t, err)
	require.True(r.t, ok)
	return r.stored(rd.ID)
}

// done closes the task as its checkbox does.
func (r *filerRig) done(t *taskmodel.Task) {
	r.t.Helper()
	status := taskmodel.StatusDone
	_, err := r.svc.Update(r.ctx, t.ID.Hex(), &task.UpdateInput{Status: &status, Checkoff: true})
	require.NoError(r.t, err)
}

func (r *filerRig) now(t *taskmodel.Task) *taskmodel.Task {
	r.t.Helper()
	got, err := r.tasks.FindByID(r.ctx, t.ID)
	require.NoError(r.t, err)
	return got
}

func (r *filerRig) comments(t *taskmodel.Task) []*taskmodel.Comment {
	r.t.Helper()
	all, err := taskstore.NewCommentMongoStorage(r.ses, nil).FindByTaskID(r.ctx, t.ID)
	require.NoError(r.t, err)
	return all
}

// A defect that was fixed and is still open goes back to todo once, with one comment, and
// stays done when a person finishes it again and the round is filed once more.
func TestFile_ADoneDefectIsReopenedOnce(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	_, err := r.file(r.round(model.StateFound, defect).ID)
	require.NoError(t, err)
	bug := r.defects()[0]
	r.done(bug)
	r.done(r.child)
	rd := r.again(defect)
	require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)

	_, err = r.file(rd.ID)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, r.epicNow().Status)
	moved := r.now(bug)
	assert.Equal(t, taskmodel.StatusTodo, moved.Status)
	require.NotNil(t, moved.QAReopenedBy(rd.ID))
	require.Len(t, r.comments(bug), 1)
	assert.Contains(t, r.comments(bug)[0].Body, "still 0 rows")
	why, err := r.filer.Changed(r.ctx, rd)
	require.NoError(t, err)
	assert.Empty(t, why, "its own reopen is no change")

	r.done(bug)
	again, err := r.svc.ReopenForQA(r.ctx, bug.ID, rd.ID, moved.QAReopens[0].Moves)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusDone, again.Status)
	_, err = r.file(rd.ID)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusDone, r.now(bug).Status)
	assert.Len(t, r.comments(bug), 1)
	assert.Len(t, r.defects(), 1)
}

// The move is stored and the process stopped there: the filing reopens the done epic.
func TestFile_ADoneEpicIsReopenedAfterAStop(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	_, err := r.file(r.round(model.StateFound, defect).ID)
	require.NoError(t, err)
	bug := r.defects()[0]
	r.done(bug)
	r.done(r.child)
	rd := r.again(defect)
	held, err := r.rounds.Owe(r.ctx, rd.ID, defect.Key, bug.ID)
	require.NoError(t, err)
	require.True(t, held)
	_, err = r.svc.ReopenForQA(r.ctx, bug.ID, rd.ID, r.now(bug).Round())
	require.NoError(t, err)
	require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)

	_, err = r.file(rd.ID)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, r.epicNow().Status)
	assert.Len(t, r.comments(bug), 1)
	for _, rec := range r.stored(rd.ID).Filings {
		assert.False(t, rec.Owed, "all was delivered")
	}
}

// The subtask is finished between the read of a delivery and its revert: the epic stays done.
func TestFile_AStaleReadOfTheSubtaskLeavesTheEpicDone(t *testing.T) {
	r := newFilerRig(t)
	r.done(r.child)
	read, err := r.svc.ReopenForQA(r.ctx, r.child.ID, bson.NewObjectID(), r.now(r.child).Round())
	require.NoError(t, err)
	r.done(r.child)
	require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)

	require.NoError(t, r.svc.ReopenDoneParent(r.ctx, read))
	assert.Equal(t, taskmodel.StatusDone, r.epicNow().Status)
}

// Two workers reopen at once: one move.
func TestFile_TwoReopensAtOnce(t *testing.T) {
	r := newFilerRig(t)
	r.done(r.child)
	moves, round := r.now(r.child).Round(), bson.NewObjectID()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { _, errs[i] = r.svc.ReopenForQA(r.ctx, r.child.ID, round, moves) })
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	got := r.now(r.child)
	assert.Equal(t, moves+1, got.Round())
	assert.Len(t, got.QAReopens, 1)
}

// A replaced round cancels its defect and its gap; the next one files each once.
func TestFile_CancelledKeysComeBackOnce(t *testing.T) {
	r := newFilerRig(t)
	defect, gap := found(model.KindDefect, "empty-list"), found(model.KindGap, "who-edits")
	old := r.round(model.StateFound, defect, gap)
	r.move(r.child, taskmodel.StatusCancelled)
	step, err := r.file(old.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, step.Changed)
	assert.Equal(t, map[string]string{defect.Key: model.FilingCancelled, gap.Key: model.FilingCancelled}, states(r.stored(old.ID)))

	rd := r.again(defect, gap)
	for range 2 {
		_, err = r.file(rd.ID)
		require.NoError(t, err)
	}
	assert.Equal(t, map[string]string{defect.Key: model.FilingFiled, gap.Key: model.FilingFiled}, states(r.stored(rd.ID)))
	require.Len(t, r.defects(), 1)
	assert.Contains(t, r.defects()[0].Description, "Still open in QA round 2")
	assert.Equal(t, rd.ID, *r.defects()[0].FindingRound)
	require.Len(t, r.epicNow().Questions, 1)
	assert.Contains(t, r.epicNow().Questions[0].Why, "still 0 rows")
}

// The build is replaced before the reopen: a later round that says the defect is open does it.
func TestFile_ACancelledReopenIsDoneByALaterRound(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	_, err := r.file(r.round(model.StateFound, defect).ID)
	require.NoError(t, err)
	bug := r.defects()[0]
	r.done(bug)
	r.done(r.child)
	second := r.again(defect)
	r.move(r.child, taskmodel.StatusReview)

	step, err := r.file(second.ID)
	require.NoError(t, err)
	require.NotEmpty(t, step.Changed)
	assert.Equal(t, model.FilingCancelled, states(r.stored(second.ID))[defect.Key])
	assert.Equal(t, taskmodel.StatusDone, r.now(bug).Status)

	third := r.again(defect)
	_, err = r.file(third.ID)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusTodo, r.now(bug).Status)
	assert.NotNil(t, r.now(bug).QAReopenedBy(third.ID))
	assert.Len(t, r.comments(bug), 1)
	assert.Len(t, r.defects(), 1)
	assert.Equal(t, model.FilingCancelled, states(r.stored(second.ID))[defect.Key])
}
