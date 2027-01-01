package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// closers are the ways into Update that close the epic.
var closers = map[string]func(*epicRig, *task.UpdateInput) error{
	"a person": func(r *epicRig, in *task.UpdateInput) error { return r.close(testCtx(), *in) },
	"an agent": func(r *epicRig, in *task.UpdateInput) error {
		in.Checkoff = true
		return r.close(agentCtx(), *in)
	},
	"direct close": func(r *epicRig, in *task.UpdateInput) error {
		why := "shipped by hand, the review is not needed"
		in.CloseDirect, in.Reason = true, &why
		return r.close(testCtx(), *in)
	},
}

// The control for what follows: a close that stands has every effect, in this order.
func TestCloseFollows_AStandingClose(t *testing.T) {
	r := newEpicRig(t, free)
	got := watchEpic(t, r, func(string) {})

	require.NoError(t, r.close(testCtx(), task.UpdateInput{}))

	assert.Equal(t, []string{"stop", "repeat", "completed", "questions", "notice"}, got.log)
	assert.Equal(t, taskmodel.StatusDone, r.status(r.parent))
}

// Overtaken while the second read is in flight: nothing follows from the close, and the
// other edits of the request are stored and announced once.
func TestCloseFollows_UpdateOvertakenAtTheSecondLook(t *testing.T) {
	for name, move := range supersede {
		t.Run(name, func(t *testing.T) {
			var r *epicRig
			r = newEpicRig(t, free, gateAnswer{before: func() { move(r) }}, free)
			got := watchEpic(t, r, func(string) {})
			title := "renamed"

			require.NoError(t, r.close(testCtx(), task.UpdateInput{Title: &title}))

			assert.Empty(t, got.log)
			assert.Equal(t, 1, got.updates)
			assert.Equal(t, taskmodel.StatusInProgress, r.status(r.parent), "the parent is not completed")
		})
	}
}

// Overtaken during an effect: that one is done, the later ones are not.
func TestCloseFollows_UpdateOvertakenDuringAnEffect(t *testing.T) {
	order := []string{"stop", "repeat", "completed", "questions", "notice"}
	for i, at := range order {
		for name, move := range supersede {
			t.Run(name+" during "+at, func(t *testing.T) {
				r := newEpicRig(t, free)
				got := watchEpic(t, r, func(effect string) {
					if effect == at {
						move(r)
					}
				})

				require.NoError(t, r.close(testCtx(), task.UpdateInput{}))

				assert.Equal(t, order[:i+1], got.log)
				assert.Equal(t, taskmodel.StatusInProgress, r.status(r.parent))
			})
		}
	}
}

func TestCloseFollows_AutoCompleteOvertaken(t *testing.T) {
	order := []string{"stop", "questions", "repeat"}
	for name, move := range supersede {
		t.Run(name+" before the effects", func(t *testing.T) {
			var r *epicRig
			r = newEpicRig(t, free, gateAnswer{before: func() { move(r) }}, free)
			got := watchEpic(t, r, func(string) {})

			require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))

			assert.Empty(t, got.log)
			assert.Zero(t, got.updates)
			assert.Equal(t, taskmodel.StatusInProgress, r.status(r.parent))
		})
		for i, at := range order {
			t.Run(name+" during "+at, func(t *testing.T) {
				r := newEpicRig(t, free)
				got := watchEpic(t, r, func(effect string) {
					if effect == at {
						move(r)
					}
				})

				require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))

				assert.Equal(t, order[:i+1], got.log)
				assert.Zero(t, got.updates)
				assert.Equal(t, taskmodel.StatusInProgress, r.status(r.parent))
			})
		}
	}
}

// The close this call stored again is announced once, and its effects are not repeated,
// also when the reads after it are lost.
func TestCloseFollows_TheSameCallClosesAgain(t *testing.T) {
	for name, closing := range closers {
		for read, lost := range map[string]bool{"": false, ", later reads lost": true} {
			t.Run(name+read, func(t *testing.T) {
				r := newEpicRig(t, free, gateAnswer{blocks: true}, free)
				if name == "direct close" { // it asks once more, before its first step
					r.answers = []gateAnswer{free, free, gateAnswer{blocks: true}, free}
				}
				got := watchEpic(t, r, func(effect string) { r.unreadable = r.unreadable || lost && effect == "stop" })
				title := "renamed"

				require.NoError(t, closing(r, &task.UpdateInput{Title: &title}))

				assert.Equal(t, []string{"stop", "questions", "repeat", "completed", "notice"}, got.log)
				assert.Equal(t, taskmodel.StatusDone, r.status(r.epic))
				assert.Equal(t, taskmodel.StatusDone, r.status(r.parent))
			})
		}
	}
}

// A close by somebody else after ours was taken back is not the answer of our call.
func TestCloseFollows_AnothersCloseIsStillARefusal(t *testing.T) {
	var r *epicRig
	r = newEpicRig(t, free, gateAnswer{blocks: true, before: func() { supersede["reopened and closed again"](r) }})
	got := watchEpic(t, r, func(string) {})

	require.Error(t, r.close(testCtx(), task.UpdateInput{}))

	// The split offer of a done task is closed by any update, not because of this close.
	assert.Equal(t, []string{"questions"}, got.log)
}
