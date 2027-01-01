package service

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator/handout"
	"iamhero.dev/internal/orchestrator/handout/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	readmocks "iamhero.dev/internal/task/readfirst/mocks"
	"iamhero.dev/pkg/utc"
)

// limitWorld is a look with the real hand-out over tasks and messages kept in memory. It has
// no Decline: a session that lost work to the limit is never recorded as refusing it.
type limitWorld struct {
	*handRig
	tasks    map[string]*taskmodel.Task
	messages []string // the sessions that got one
	// onRead and onAssign run at the first read of a task and at its assignment.
	onRead, onAssign, onCancel func()
	busy                       map[string]bool // took other work
}

func newLimitWorld(t *testing.T, sessions ...string) *limitWorld {
	w := &limitWorld{handRig: newHand(t, sessions...), tasks: map[string]*taskmodel.Task{}}
	rows, limits, msgs, stored := mocks.NewSessions(t), mocks.NewLimits(t), mocks.NewMessages(t), mocks.NewStored(t)
	writes, reads, comments := taskmocks.NewHandoffs(t), readmocks.NewTasks(t), mocks.NewComments(t)
	a := mock.Anything
	rows.EXPECT().GetSession(a, a).RunAndReturn(func(context.Context, string) (*eventmodel.SessionRow, error) {
		return &eventmodel.SessionRow{ProjectsKnown: true, Projects: []eventmodel.ProjectRef{{ID: w.set.ProjectID}}}, nil
	}).Maybe()
	limits.EXPECT().LimitWaits(a).Return(nil, nil).Maybe()
	reads.EXPECT().GetByID(a, a).RunAndReturn(func(_ context.Context, id string) (*taskmodel.Task, error) {
		if w.onRead != nil {
			w.onRead()
			w.onRead = nil
		}
		k, ok := w.tasks[id]
		if !ok {
			return nil, agentevent.ErrSessionNotFound
		}
		now := *k
		return &now, nil
	}).Maybe()
	comments.EXPECT().ListByTask(a, a).Return(nil, nil).Maybe()
	writes.EXPECT().Assign(a, a, a).RunAndReturn(func(_ context.Context, id string, in task.AssignInput) (*taskmodel.Assignment, error) {
		got := &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: in.SessionID, MessageID: in.MessageID, Note: in.Note, ExpiresAt: utc.Now().Add(in.TTL)}
		w.tasks[id].Assignment = got
		if w.onAssign != nil {
			w.onAssign()
		}
		return got, nil
	}).Maybe()
	writes.EXPECT().CancelAssignment(a, a, a).RunAndReturn(func(_ context.Context, id string, _ *taskmodel.Assignment) error {
		w.tasks[id].Assignment = nil
		if w.onCancel != nil {
			w.onCancel()
		}
		return nil
	}).Maybe()
	msgs.EXPECT().GiveUp(a, a, a).Return(true, nil).Maybe()
	msgs.EXPECT().SendToSessionOnce(a, a, a, a, a).RunAndReturn(func(_ context.Context, id bson.ObjectID, session, _, _ string) (*agentmsg.Message, error) {
		w.messages, w.unsent = append(w.messages, session), nil
		return &agentmsg.Message{ID: id}, nil
	}).Maybe()
	w.events.EXPECT().Free(a, a, a).RunAndReturn(func(_ context.Context, ids []string, _ time.Time) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(ids), w.holds), nil
	}).Maybe()
	w.events.EXPECT().FreeBut(a, a, a, a).RunAndReturn(func(_ context.Context, ids []string, _ bson.ObjectID, _ time.Time) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(ids), func(s string) bool { return w.busy[s] }), nil
	}).Maybe()
	w.svc.cfg.HandOuts = &handout.Hands{Sessions: rows, Limits: limits, Assignments: writes, Messages: msgs, Stored: stored, Tasks: reads, Comments: comments, Logger: zap.NewNop()}
	return w
}

func (w *limitWorld) holds(session string) bool {
	for _, k := range w.tasks {
		if k.Assignment != nil && k.Assignment.SessionID == session {
			return true
		}
	}
	return false
}

// add is a task to start.
func (w *limitWorld) add(key string) *taskmodel.Task {
	k := w.task(key, taskmodel.PriorityMedium)
	k.UpdatedAt = w.now
	w.tasks[k.ID.Hex()] = k
	w.work = append(w.work, *k)
	return k
}
