package handout_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/handout"
	"iamhero.dev/internal/orchestrator/handout/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	readmocks "iamhero.dev/internal/task/readfirst/mocks"
	"iamhero.dev/pkg/utc"
)

// rig is Hands on mocks, with one task as it is stored now.
type rig struct {
	t        *testing.T
	ctx      context.Context
	sessions *mocks.Sessions
	limits   *mocks.Limits
	messages *mocks.Messages
	stored   *mocks.Stored
	comments *mocks.Comments
	writes   *taskmocks.Handoffs
	tasks    *readmocks.Tasks
	hands    *handout.Hands
	task     *taskmodel.Task
	asked    []task.AssignInput
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, ctx: context.Background(),
		sessions: mocks.NewSessions(t), limits: mocks.NewLimits(t), messages: mocks.NewMessages(t), stored: mocks.NewStored(t),
		comments: mocks.NewComments(t), writes: taskmocks.NewHandoffs(t), tasks: readmocks.NewTasks(t),
		task: &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-90", Title: "Do it", Status: taskmodel.StatusInProgress, UpdatedAt: utc.Now().Add(-time.Minute)},
	}
	r.tasks.EXPECT().GetByID(mock.Anything, r.task.ID.Hex()).RunAndReturn(func(context.Context, string) (*taskmodel.Task, error) {
		now := *r.task
		return &now, nil
	}).Maybe()
	r.comments.EXPECT().ListByTask(mock.Anything, r.task.ID.Hex()).Return(nil, nil).Maybe()
	r.hands = &handout.Hands{Sessions: r.sessions, Limits: r.limits, Assignments: r.writes, Messages: r.messages, Stored: r.stored, Tasks: r.tasks, Comments: r.comments, Logger: zap.NewNop()}
	return r
}

// records lets the assignment be written: it is stored on the task.
func (r *rig) records() {
	r.writes.EXPECT().Assign(mock.Anything, r.task.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in task.AssignInput) (*taskmodel.Assignment, error) {
		r.asked = append(r.asked, in)
		a := &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: in.SessionID, MessageID: in.MessageID, Note: in.Note, Settle: in.Settle, ExpiresAt: utc.Now().Add(in.TTL)}
		r.task.Assignment = a
		return a, nil
	})
}

// assigned is a task whose assignment to "one" is stored.
func (r *rig) assigned() *taskmodel.Assignment {
	r.task.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "one", MessageID: bson.NewObjectID().Hex(), ExpiresAt: utc.Now().Add(time.Hour)}
	return r.task.Assignment
}

// replaced is what a withdrawal and an assignment to another session leave.
func (r *rig) replaced() {
	r.task.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "other", MessageID: bson.NewObjectID().Hex(), ExpiresAt: utc.Now().Add(time.Hour)}
}

type sent struct {
	id                bson.ObjectID
	session, text, by string
	settles           bool
}

// sends takes every message; then runs while it is stored.
func (r *rig) sends(then func()) *[]sent {
	out := &[]sent{}
	r.messages.EXPECT().SendToSessionOnce(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, id bson.ObjectID, session, text, by string) (*agentmsg.Message, error) {
			*out = append(*out, sent{id, session, text, by, agentmsg.SettlesFrom(ctx)})
			if then != nil {
				then()
			}
			return &agentmsg.Message{ID: id}, nil
		})
	return out
}

// cancels expects the assignment a and its message to be taken back.
func (r *rig) cancels(a func() *taskmodel.Assignment) {
	r.writes.EXPECT().CancelAssignment(mock.Anything, r.task.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, got *taskmodel.Assignment) error {
		if want := a(); want.ID != got.ID {
			r.t.Errorf("cancelled another assignment: %s", got.SessionID)
		}
		return nil
	}).Once()
	r.messages.EXPECT().GiveUp(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, _ string) (bool, error) {
		if id.Hex() != a().MessageID {
			r.t.Error("gave up another message")
		}
		return true, nil
	}).Once()
}

// work is a hand-out of the task, which nobody has, to "one".
func (r *rig) work() *orchestrator.HandOut {
	read := *r.task
	u := orchestrator.NewWork(&read)
	return &orchestrator.HandOut{UnheldBack: &u, SessionID: "one", For: time.Hour,
		Check: func(context.Context, *taskmodel.Task) error { return nil },
		After: func(context.Context, *taskmodel.Task) error { return nil },
	}
}

// unsent is the stored assignment whose message is not.
func (r *rig) unsent() *orchestrator.UnheldBack {
	read := *r.task
	return &orchestrator.UnheldBack{Task: &read, Work: true, Unsent: true, Recheck: func(context.Context, *taskmodel.Task) error { return nil }}
}
