package automerge

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

func TestNewRun_WhileTheLabelIsTakenOff(t *testing.T) {
	w, now := cutCIWorld(t)
	w.recs.rec.LockCI("alice/portal", 7, bson.NewObjectID(), *now, now.Add(ciLease))
	assert.Equal(t, Result{Action: ActionWait, Reason: ciLookWait}, w.run(t))
	assert.Empty(t, w.recs.rec.Reruns)
	assert.Empty(t, w.gh.repo.labelled)
	*now = now.Add(ciLease)
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	w.onceByLabel(t, "")
}

func TestNewRun_TheLabelFails(t *testing.T) {
	for name, fail := range map[string]func(*world, error){
		"off": func(w *world, err error) { w.gh.repo.unlabelErr = err },
		"on":  func(w *world, err error) { w.gh.repo.labelDown = err },
	} {
		w, _ := cutCIWorld(t)
		fail(w, ErrLabelNotAsked)
		assert.Equal(t, Result{Action: ActionWait, Reason: rerunBusy}, w.run(t), name)
		assert.Empty(t, w.recs.rec.Reruns, name)
		w.gh.repo.unlabelErr = nil
		assert.Equal(t, rerunPutWait, w.run(t).Reason, name)
		w.onceByLabel(t, name)

		w, _ = cutCIWorld(t)
		fail(w, ErrLabelRefused)
		assert.Equal(t, ActionBlock, w.run(t).Action, name)
		require.Len(t, w.tasks.blockers, 1, name)
		assert.Contains(t, w.tasks.blockers[0], "take the label ci off", name)
		assert.Empty(t, w.gh.repo.labelled, name)
		w.noBack(t)
	}
}

// GitHub makes a skipped run of the check for each other label.
func TestNewRun_ASkippedRunIsNone(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.newRun(150, "completed", "skipped", "")
	w.gh.repo.labelFail = errors.New("no answer")
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	assert.Equal(t, rerunWait, w.run(t).Reason)
	w.onceByLabel(t, "")
	assert.Empty(t, w.tasks.comments, "nobody knows of a second run")
}

// An older version recorded the try. Whether its call got there, nobody knows.
func TestNewRun_AnOldEntry(t *testing.T) {
	for name, entry := range map[string]model.Rerun{"a job": {}, "a label": {Label: "ci"}} {
		w, now := cutCIWorld(t)
		entry.Repo, entry.Number, entry.SHA, entry.Check, entry.Suite, entry.Job = "alice/portal", 7, sha1, "build", 1, 100
		entry.Why, entry.Try, entry.At = "a limit", bson.NewObjectID(), *now
		w.recs.rec.Reruns = []model.Rerun{entry}
		assert.Equal(t, rerunWait, w.run(t).Reason, name)
		*now = now.Add(model.CIStartGrace)
		assert.Equal(t, ActionBlock, w.run(t).Action, name)
		w.nothingStarted(t, name)
		w.newRun(200, "completed", "success", "")
		assert.Equal(t, ActionMerge, w.run(t).Action, "%s: its run came late", name)
	}
}

// Once the label may be on, its run may only be late, and another label would start a third.
func TestNewRun_NoRunComes(t *testing.T) {
	for name, lost := range map[string]error{"asked": nil, "the answer was lost": errors.New("no answer")} {
		w, now := cutCIWorld(t)
		w.gh.repo.labelFail = lost
		if lost == nil {
			w.reserves("+a", "-a", "-a", "+b", "-a", "-b", "-a", "-b")
		} else {
			w.reserves("+a", "-a", "-a")
		}
		w.run(t)
		*now = now.Add(model.CIStartGrace - time.Millisecond)
		assert.Equal(t, rerunWait, w.run(t).Reason, name)
		for _, after := range []time.Duration{time.Millisecond, model.CIAskAgain, 24 * time.Hour} {
			*now = now.Add(after)
			assert.Equal(t, ActionBlock, w.run(t).Action, name)
		}
		w.onceByLabel(t, name)
		require.Len(t, w.tasks.blockers, 1, name)
		assert.Contains(t, w.tasks.blockers[0], "did not start", name)
	}
}

func TestNewRun_ItsRunComesLate(t *testing.T) {
	w, now := cutCIWorld(t)
	w.reserves("+a", "-a", "+b", "-a")
	w.run(t)
	*now = now.Add(2 * model.CIAskAgain)
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.newRun(200, "completed", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	w.onceByLabel(t, "")
}

// The label never got there, but nobody can prove it.
func TestNewRun_TheCallNeverArrived(t *testing.T) {
	w, now := cutCIWorld(t)
	w.gh.repo.labelDown = errors.New("502")
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	*now = now.Add(model.CIStartGrace)
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.nothingStarted(t, "")
	assert.Len(t, w.tasks.blockers, 1)
}

func TestNewRun_TheAnswerIsLostAndTheLabelGoes(t *testing.T) {
	w, now := cutCIWorld(t)
	w.reserves("+a", "-a", "-a")
	w.gh.repo.labelFail = errors.New("no answer")
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	w.gh.repo.pr.Labels = nil
	for range 3 {
		*now = now.Add(model.CIStartGrace)
		assert.Equal(t, ActionBlock, w.run(t).Action)
	}
	w.onceByLabel(t, "")
	w.newRun(200, "completed", "success", "")
	assert.Equal(t, ActionMerge, w.run(t).Action)
}

// The look took longer than its lease, and a cleanup has the label now: the look writes no
// ask over what that one does, and puts no label on.
func TestNewRun_TheLeaseWentToAnother(t *testing.T) {
	w, now := cutCIWorld(t)
	w.recs.rec.CIAsks = nil // nothing was asked for this head, so the look has to write that
	other := bson.NewObjectID()
	taken := false
	var take func()
	take = func() {
		if len(w.recs.rec.CIAsks) == 0 || w.recs.rec.CIAsks[0].Lease.IsZero() {
			w.gh.repo.reading = take // the look has no lease yet
			return
		}
		taken = true
		*now = now.Add(ciLease)
		require.NoError(t, w.recs.rec.LockCI("alice/portal", 7, other, *now, now.Add(ciLease)))
	}
	w.gh.repo.reading = take
	assert.Equal(t, ciLookWait, w.run(t).Reason)
	require.True(t, taken)
	assert.Empty(t, w.gh.repo.labelled)
	assert.Nil(t, w.recs.rec.CIAskOf("alice/portal", 7))
	assert.Equal(t, other, w.recs.rec.CIAsks[0].Lease)
	assert.Empty(t, w.recs.rec.Reruns, "the try is taken back")
}
