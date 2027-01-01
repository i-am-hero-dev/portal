package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

var unread = gateAnswer{err: errors.New("mongo at 127.0.0.1 is gone")}

func (r *epicRig) hold() {
	r.change(r.epic, func(t *taskmodel.Task) {
		t.SetHeldBy(&taskmodel.HeldReason{Kind: taskmodel.HeldOther, Text: "wait for alice"})
		t.PutOnHold()
	})
}

func assertHeld(t *testing.T, r *epicRig) {
	t.Helper()
	epic := r.tasks[r.epic]
	assert.Equal(t, taskmodel.StatusHold, epic.Status)
	assert.Equal(t, taskmodel.StatusInProgress, epic.HeldFrom)
	require.NotNil(t, epic.HeldBy)
	assert.Equal(t, "wait for alice", epic.HeldBy.Text)
}

// holdsByHand says that a task waits for the hold put on by hand, while it can be held.
func holdsByHand(t *testing.T) *taskmocks.Holds {
	holds := taskmocks.NewHolds(t)
	holds.EXPECT().Holds(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, tasks []*taskmodel.Task) (map[bson.ObjectID]*task.Held, error) {
			out := map[bson.ObjectID]*task.Held{}
			for _, x := range tasks {
				if x.HeldBy != nil && x.CanBeHeld() {
					out[x.ID] = &task.Held{Reasons: []taskmodel.HeldReason{*x.HeldBy}}
				}
			}
			return out, nil
		}).Maybe()
	return holds
}

// An accepted result can reopen the epic between the close and the second look.
func TestEpicGate_AMarkInBetweenKeepsTheHold(t *testing.T) {
	for name, closing := range map[string]func(*testing.T, *epicRig){
		"by hand": func(t *testing.T, r *epicRig) { require.Error(t, r.close(testCtx(), task.UpdateInput{})) },
		"auto-complete": func(t *testing.T, r *epicRig) {
			require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
		},
	} {
		t.Run(name, func(t *testing.T) {
			var r *epicRig
			r = newEpicRig(t, free, gateAnswer{blocks: true, before: func() {
				r.change(r.epic, func(t *taskmodel.Task) { systemMove(t, taskmodel.StatusInProgress, ReasonQAFindings) })
			}})
			r.hold()
			closing(t, r)
			assertHeld(t, r)
			assert.Zero(t, completions(r))
		})
	}
}

// A subtask that opens while auto-complete writes undoes it, and the hold must survive that.
func TestEpicGate_AnUndoneAutoCompleteKeepsTheHold(t *testing.T) {
	var r *epicRig
	r = newEpicRig(t, gateAnswer{before: func() {
		r.change(r.sub, func(t *taskmodel.Task) { t.Status = taskmodel.StatusInProgress })
	}})
	r.hold()
	require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
	assertHeld(t, r)
}

// The reason stays on the task while it is done: taking the close back finds it there.
func TestEpicGate_ATakenBackCloseKeepsTheHold(t *testing.T) {
	for name, second := range map[string]gateAnswer{"blocked": blocks, "unread": unread} {
		t.Run(name, func(t *testing.T) {
			r := newEpicRig(t, free, second)
			r.hold()
			require.Error(t, r.close(testCtx(), task.UpdateInput{}))
			assertHeld(t, r)
		})
		t.Run("auto-complete "+name, func(t *testing.T) {
			r := newEpicRig(t, free, second)
			r.hold()
			require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
			assertHeld(t, r)
		})
	}
}

// An open gap question or dependency is a reason of its own, and must not hide the finding.
func TestEpicGate_DirectCloseNamesTheFinding(t *testing.T) {
	for name, other := range map[string]func(*epicRig, *taskmodel.Task){
		"an open question": func(_ *epicRig, t *taskmodel.Task) {
			t.Questions = []taskmodel.Question{{ID: "Q1", Gap: "lost-answer", Text: "Is there a limit?"}}
		},
		"an open dependency": func(r *epicRig, t *taskmodel.Task) { t.DependsOn = []bson.ObjectID{r.parent} },
	} {
		t.Run(name, func(t *testing.T) {
			r := newEpicRig(t, blocks)
			r.change(r.epic, func(t *taskmodel.Task) { other(r, t) })
			why := "shipped by hand, the review is not needed"
			err := r.close(testCtx(), task.UpdateInput{CloseDirect: true, Reason: &why})
			var found *task.QAFindingsError
			require.ErrorAs(t, err, &found)
			var refusal *errx.Error
			require.ErrorAs(t, err, &refusal)
			assert.Equal(t, errx.KindConflict, refusal.Kind())
			assert.Contains(t, err.Error(), "lost-answer (round 2)")
		})
	}
}

func TestEpicGate_AutoCompleteSaysWhy(t *testing.T) {
	question := func(r *epicRig) {
		r.change(r.epic, func(t *taskmodel.Task) {
			t.Questions = []taskmodel.Question{{ID: "Q1", Gap: "lost-answer", Text: "Is there a limit?"}}
		})
	}
	child := func(status string) func(*epicRig) {
		return func(r *epicRig) { r.change(r.sub, func(t *taskmodel.Task) { t.Status = status }) }
	}
	for name, tc := range map[string]struct {
		arrange func(*epicRig)
		answer  gateAnswer
		says    string
		once    bool
	}{
		"an open question":      {question, blocks, "lost-answer (round 2)", false},
		"an open subtask":       {child(taskmodel.StatusInProgress), blocks, "lost-answer (round 2)", true},
		"only a parked subtask": {child(taskmodel.StatusSomeday), blocks, "lost-answer (round 2)", true},
		"a failed read":         {func(*epicRig) {}, unread, "could not be read", false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newEpicRig(t, tc.answer)
			notes := &onceSink{ids: map[bson.ObjectID]bool{}}
			r.svc.SetNotes(notes)
			tc.arrange(r)
			require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
			if tc.once { // the next subtask that closes does not repeat it
				require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
			}
			assert.Equal(t, taskmodel.StatusReview, r.status(r.epic))
			require.Len(t, notes.bodies, 1)
			assert.Contains(t, notes.bodies[0], tc.says)
			assert.NotContains(t, notes.bodies[0], "127.0.0.1")
		})
	}
}

// A subtask that opens long after the close finds the epic held, and the history says it.
func TestEpicGate_ALaterReopenIsHeldAgain(t *testing.T) {
	r := newEpicRig(t, free)
	r.hold()
	require.NoError(t, r.close(testCtx(), task.UpdateInput{}))
	require.NoError(t, r.svc.checkParentAutoRevert(testCtx(), r.epic))
	assertHeld(t, r)
	assert.NotEmpty(t, r.tasks[r.epic].HeldLog)
}

// The read that asks whether the close still stands fails: what follows the close is done.
func TestEpicGate_AnUnreadCloseStillHasItsEffects(t *testing.T) {
	var r *epicRig
	r = newEpicRig(t, free, gateAnswer{before: func() { r.unreadable = true }})
	require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
	assert.NotEmpty(t, r.published.published)
}

// A person who reopens a done task has ended what it waited for by closing it.
func TestEpicGate_AReopenByHandEndsTheHold(t *testing.T) {
	r := newEpicRig(t, free)
	r.hold()
	require.NoError(t, r.close(testCtx(), task.UpdateInput{}))
	work := taskmodel.StatusInProgress
	_, err := r.svc.Update(testCtx(), r.epic.Hex(), &task.UpdateInput{Status: &work, Checkoff: true})
	require.NoError(t, err)
	assert.Nil(t, r.tasks[r.epic].HeldBy)
	assert.Equal(t, work, r.status(r.epic))
}

// The first close is still going on while the epic is reopened, held anew and closed again.
func TestEpicGate_AStaleCloseLeavesANewHold(t *testing.T) {
	var r *epicRig
	r = newEpicRig(t, free, gateAnswer{before: func() {
		r.change(r.epic, func(t *taskmodel.Task) {
			systemMove(t, taskmodel.StatusInProgress, taskmodel.ReasonAutoRevert)
			t.SetHeldBy(&taskmodel.HeldReason{Kind: taskmodel.HeldOther, Text: "wait for bob"})
			systemMove(t, taskmodel.StatusDone, taskmodel.ReasonAutoComplete)
		})
	}})
	r.hold()
	require.NoError(t, r.svc.checkParentAutoComplete(testCtx(), r.epic))
	require.NotNil(t, r.tasks[r.epic].HeldBy)
	assert.Equal(t, "wait for bob", r.tasks[r.epic].HeldBy.Text)
	assert.Zero(t, completions(r))
	assert.Empty(t, r.published.published, "what follows belongs to the newer close")
}

// A hold that was lifted after the close stays lifted when the close is taken back.
func TestEpicGate_ALiftedHoldStaysLifted(t *testing.T) {
	var r *epicRig
	r = newEpicRig(t, free, gateAnswer{blocks: true, before: func() {
		r.change(r.epic, func(t *taskmodel.Task) {
			systemMove(t, taskmodel.StatusInProgress, ReasonQAFindings)
			t.SetHeldBy(&taskmodel.HeldReason{Kind: taskmodel.HeldOther, Text: "wait for bob"})
			t.SetHeldBy(nil) // and lifted
		})
	}})
	r.hold()
	require.Error(t, r.close(testCtx(), task.UpdateInput{}))
	assert.Equal(t, taskmodel.StatusInProgress, r.status(r.epic))
	assert.Nil(t, r.tasks[r.epic].HeldBy)
}

// The close that was stored is audited before what takes it back and what closes it again.
func TestEpicGate_AuditsInOrder(t *testing.T) {
	r := newEpicRig(t, free, blocks, free)
	trail := &mockAuditService{}
	r.svc.auditSvc = trail
	require.NoError(t, r.close(testCtx(), task.UpdateInput{}))

	var moves []string
	for _, a := range trail.entries {
		moves = append(moves, fmt.Sprintf("%v>%v", a.From, a.To))
	}
	assert.Equal(t, []string{"review>done", "done>in_progress", "in_progress>done"}, moves)
}

// onceSink is noteSink that refuses a comment id it has stored, as the storage does.
type onceSink struct {
	noteSink
	ids map[bson.ObjectID]bool
}

func (n *onceSink) CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, typ string) (*taskmodel.Comment, error) {
	if n.ids[id] {
		return nil, task.ErrCommentExists
	}
	n.ids[id] = true
	return n.CreateTyped(ctx, taskID, body, typ)
}
