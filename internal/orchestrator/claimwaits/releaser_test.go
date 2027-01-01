package claimwaits_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

const what = "$merge of the pull request of DEMO-90"

func TestWaits_AWaitingClaimOfABusyHolderIsReleased(t *testing.T) {
	r, h := newRig(t), newHeld("DEMO-21", what)
	r.parked(h.task)
	r.releases(h, ok)
	r.undone(h.after)
	r.finishes(h, pass{})
	r.parked()
	r.undone()
	require.NoError(t, r.run.Run(t.Context()))
	require.NoError(t, r.run.Run(t.Context()))
	assert.Equal(t, []string{"DEMO-21:s1"}, r.released)
	require.Len(t, r.said, 1)
	assert.Contains(t, r.said[0], "> "+what)
	assert.Contains(t, r.said[0], h.task.Claim.HolderName())
	assert.Contains(t, r.said[0], h.task.Claim.Waits.At.UTC().Format("2006-01-02 15:04"))
	assert.Len(t, r.told, 1)
	assert.Equal(t, []string{"alice bob system"}, r.as, "as iamhero, for the workspace and member of the holder")
	assert.Equal(t, []string{"binding:s1", "interval:s1"}, r.unbound, "only the interval of this task")
	assert.Equal(t, []bson.ObjectID{h.release.ID}, r.done)
}

func TestWaits_AHolderThatIsNotBusyKeepsItsClaim(t *testing.T) {
	for name, holder := range map[string]orchestrator.Holder{"idle": {Sessions: []string{"s1"}}, "unknown": {}} {
		r := newRig(t)
		r.parked(waiting("DEMO-21", what))
		r.holder(caller, holder, nil)
		r.undone()
		require.NoError(t, r.run.Run(t.Context()), name)
		assert.Empty(t, r.released, name)
		assert.Empty(t, r.said, name)
	}
}

func TestWaits_TheHolderGoesOnMeanwhile(t *testing.T) {
	r, h := newRig(t), newHeld("DEMO-21", what)
	r.parked(h.task)
	r.releases(h, answer{err: task.ErrTaskChanged})
	r.undone()
	require.NoError(t, r.run.Run(t.Context()), "a claim that changed is no failure")
	assert.Empty(t, r.said)
	assert.Empty(t, r.unbound)
}

// Every call of a release fails once, or is done and its answer is lost. The next look
// makes good what is missing and repeats nothing.
func TestWaits_AWriteFails(t *testing.T) {
	for _, call := range []string{"release", "comment", "holder", "session", "intervals", "read", "binding", "interval", "announce", "done"} {
		for name, lost := range map[string]bool{"not sent": false, "no answer": true} {
			t.Run(call+" "+name, func(t *testing.T) {
				r, h := newRig(t), newHeld("DEMO-21", what)
				failed := errors.New("no answer")
				r.failsOnce(h, call, answer{err: failed, took: lost})
				require.ErrorIs(t, r.run.Run(t.Context()), failed)
				require.NoError(t, r.run.Run(t.Context()))
				assert.Equal(t, []string{"DEMO-21:s1"}, r.released)
				assert.Len(t, r.said, 1)
				assert.Contains(t, r.unbound, "binding:s1")
				assert.Contains(t, r.unbound, "interval:s1")
				assert.NotEmpty(t, r.told)
				assert.Equal(t, []bson.ObjectID{h.release.ID}, r.done)
			})
		}
	}
}

// failsOnce states two looks, the first with the call that fails.
func (r *rig) failsOnce(h *held, call string, a answer) {
	r.parked(h.task)
	switch {
	case call == "holder":
		r.holder(caller, orchestrator.Holder{}, a.err)
	case call == "release":
		r.releases(h, a)
	default:
		r.releases(h, ok)
	}
	if call == "holder" || call == "release" && !a.took { // nothing is released yet
		r.undone()
		r.parked(h.task)
		r.releases(h, ok)
		r.undone(h.after)
		r.finishes(h, pass{})
		return
	}
	r.undone(h.after)
	first := pass{fail: call, answer: a}
	r.finishes(h, first)
	r.parked()
	if call == "release" || call == "done" && a.took { // the first look finished it
		r.undone()
		return
	}
	r.undone(h.after)
	stored := call != "comment" || a.took
	reached := call != "session" && call != "intervals" && call != "read" && call != "binding"
	r.finishes(h, pass{said: stored, ended: reached && (call != "interval" || a.took)})
}

// A comment that fails does not keep the other steps, and the release stays open.
func TestWaits_TheCommentFailsAfterTheMove(t *testing.T) {
	r, h := newRig(t), newHeld("DEMO-21", what)
	r.parked(h.task)
	r.releases(h, ok)
	r.undone(h.after)
	r.finishes(h, pass{fail: "comment", answer: answer{err: errors.New("away")}})
	require.ErrorContains(t, r.run.Run(t.Context()), "DEMO-21")
	assert.Empty(t, r.said)
	assert.Contains(t, r.unbound, "binding:s1")
	assert.Len(t, r.told, 1)
	assert.Empty(t, r.done)
}

// The holder claimed the task again before its old binding was ended: it keeps it.
func TestWaits_TheOldHolderTookItAgain(t *testing.T) {
	r, h := newRig(t), newHeld("DEMO-21", what)
	away := errors.New("away")
	r.parked(h.task)
	r.releases(h, ok)
	r.undone(h.after)
	r.comment(h.task, h.release, answer{err: away})
	r.holder(h.release.HolderID, orchestrator.Holder{Sessions: []string{"s1"}}, nil)
	r.session(nil, away)
	r.announce(h.task, h.release, ok)

	again := *h.task
	again.WaitReleases = h.after.WaitReleases
	r.parked()
	r.undone(&again)
	r.comment(h.task, h.release, ok)
	r.holder(h.release.HolderID, orchestrator.Holder{Sessions: []string{"s1"}}, nil)
	r.session(h.session, nil)
	r.intervals(h.open, nil)
	r.read(&again, nil)
	r.announce(h.task, h.release, ok)
	r.markDone(h.task, h.release, ok)

	require.Error(t, r.run.Run(t.Context()))
	require.NoError(t, r.run.Run(t.Context()))
	assert.Empty(t, r.unbound)
	assert.Len(t, r.said, 1)
	assert.Equal(t, []bson.ObjectID{h.release.ID}, r.done)
}

func TestWaits_ASessionOfAnotherPersonIsLeft(t *testing.T) {
	r, h := newRig(t), newHeld("DEMO-21", what)
	r.parked(h.task)
	r.releases(h, ok)
	r.undone(h.after)
	r.comment(h.task, h.release, ok)
	r.holder(h.release.HolderID, orchestrator.Holder{Sessions: []string{"s1"}}, nil)
	r.session(nil, agentevent.ErrSessionNotFound)
	r.announce(h.task, h.release, ok)
	r.markDone(h.task, h.release, ok)
	require.NoError(t, r.run.Run(t.Context()))
	assert.Empty(t, r.unbound)
	assert.Equal(t, []bson.ObjectID{h.release.ID}, r.done)
}

func TestWaits_EachWaitIsSaidAndOneFailureKeepsNoOtherTask(t *testing.T) {
	r, first := newRig(t), newHeld("DEMO-21", what)
	again, second := newHeld("DEMO-21", "CI run 12"), newHeld("DEMO-22", "its deploy")
	second.task.Priority = taskmodel.PriorityHigh
	r.parked(first.task)
	r.releases(first, ok)
	r.undone(first.after)
	r.finishes(first, pass{})
	r.parked(again.task, second.task)
	r.releases(again, answer{err: errors.New("away")})
	r.releases(second, ok)
	r.undone(second.after)
	r.finishes(second, pass{})
	require.NoError(t, r.run.Run(t.Context()))
	require.ErrorContains(t, r.run.Run(t.Context()), "release DEMO-21")
	assert.Equal(t, []string{"DEMO-21:s1", "DEMO-22:s1"}, r.released)
	assert.Len(t, r.said, 2)
}
