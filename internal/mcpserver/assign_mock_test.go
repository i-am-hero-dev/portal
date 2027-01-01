package mcpserver_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/utc"
)

// handRig is the rig with hand-offs, the open sessions of the project and the message queue.
type handRig struct {
	*rig
	hands *taskmocks.Handoffs
	list  *eventmocks.SessionList
	queue *mocks.SessionMessenger
	// open are the sessions as the next read finds them.
	open []eventmodel.SessionRow
	// recorded: the last message went out after the assignment that carries its id.
	recorded bool
}

// openSession is a session of the project that a message reaches now.
func (r *rig) openSession(id, name string) eventmodel.SessionRow {
	seen := utc.Now()
	return eventmodel.SessionRow{
		Session:  eventmodel.Session{SessionID: id, Name: name, ChannelSeenAt: &seen, LastEventAt: seen},
		Projects: []eventmodel.ProjectRef{{ID: r.project.ID}}, ProjectsKnown: true,
	}
}

func newHandRig(t *testing.T) *handRig {
	t.Helper()
	h := &handRig{rig: newRig(t), hands: taskmocks.NewHandoffs(t), list: eventmocks.NewSessionList(t), queue: mocks.NewSessionMessenger(t)}
	h.open = []eventmodel.SessionRow{h.openSession("s-codex", "codex executor")}
	h.list.EXPECT().ListSessions(mock.Anything).RunAndReturn(func(context.Context) ([]eventmodel.SessionRow, error) { return h.open, nil }).Maybe()
	h.list.EXPECT().GetSession(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) (*eventmodel.SessionRow, error) {
		for i := range h.open {
			if h.open[i].SessionID == id {
				return &h.open[i], nil
			}
		}
		return nil, agentevent.ErrSessionNotFound
	}).Maybe()
	// readfirst reads these for the text of a hand-over.
	h.comments.CommentService.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	h.cfg.Handoffs, h.cfg.Sessions, h.cfg.SessionMessages = h.hands, h.list, h.queue
	return h
}

// assigns has the next hand-out stored on WORK-1, with what the tool passed.
func (h *handRig) assigns(check func(in task.AssignInput) bool) *taskmodel.Assignment {
	a := &taskmodel.Assignment{ID: bson.NewObjectID()}
	h.hands.EXPECT().Assign(mock.Anything, h.work.ID.Hex(), mock.MatchedBy(check)).RunAndReturn(func(_ context.Context, _ string, in task.AssignInput) (*taskmodel.Assignment, error) {
		a.SessionID, a.SessionName, a.MessageID, a.Note = in.SessionID, in.SessionName, in.MessageID, in.Note
		a.AssignedAt, a.ExpiresAt = utc.Now(), utc.Now().Add(time.Hour)
		h.work.Assignment = a
		return a, nil
	}).Once()
	return a
}

// sends expects one message to the session, whose text has each of want.
func (h *handRig) sends(session string, err error, want ...string) {
	has := func(text string) bool {
		for _, w := range want {
			if !assert.Contains(h.t, text, w) {
				return false
			}
		}
		return true
	}
	h.queue.EXPECT().SendAs(mock.Anything, mock.Anything, session, mock.Anything, mock.MatchedBy(has)).RunAndReturn(func(_ context.Context, id bson.ObjectID, sid, _, _ string) (*agentmsg.Message, error) {
		h.recorded = h.work.Assignment != nil && h.work.Assignment.MessageID == id.Hex()
		if err != nil {
			return nil, err
		}
		return &agentmsg.Message{ID: id, SessionID: sid}, nil
	}).Once()
}

// givesUp expects the message of a to be given up; free: nobody can get it any more.
func (h *handRig) givesUp(a *taskmodel.Assignment, free bool) {
	its := mock.MatchedBy(func(id bson.ObjectID) bool { return id.Hex() == a.MessageID })
	to := mock.MatchedBy(func(id string) bool { return id == a.SessionID })
	h.queue.EXPECT().GiveUp(mock.Anything, its, to).Return(free, nil).Once()
}

// A send that was refused while a runner holds the message keeps the assignment: no
// CancelAssignment is expected.
func TestMCP_AssignTask_ARunnerHasTheMessage(t *testing.T) {
	h := newHandRig(t)
	a := h.assigns(func(task.AssignInput) bool { return true })
	h.sends("s-codex", errors.New("queue is down"))
	h.queue.EXPECT().Recall(mock.Anything, mock.Anything).Return(false, nil).Maybe()
	h.givesUp(a, false)
	h.serve()
	got := h.refused("assign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"})
	assert.Contains(t, got, "queue is down")
	assert.Contains(t, got, "stands until it expires")
}

// An assignment is recorded with the id of its message before the message goes out, a
// message that could not be sent takes the record back, and a refused record sends nothing.
func TestMCP_AssignTask(t *testing.T) {
	h := newHandRig(t)
	args := map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours", "note": "rule 5"}
	input := func(in task.AssignInput) bool {
		return in.SessionID == "s-codex" && in.SessionName == "codex executor" && in.Note == "rule 5" && in.MessageID != ""
	}
	unsent := h.assigns(input)
	h.sends("s-codex", errors.New("queue is down"))
	h.queue.EXPECT().Recall(mock.Anything, mock.MatchedBy(func(id bson.ObjectID) bool { return id.Hex() == unsent.MessageID })).Return(false, nil).Once()
	h.givesUp(unsent, true)
	h.hands.EXPECT().CancelAssignment(mock.Anything, h.work.ID.Hex(), unsent).Return(nil).Once()
	h.serve()
	assert.Contains(t, h.refused("assign_task", args), "queue is down")

	a := h.assigns(input)
	h.sends("s-codex", nil, "yours", "WORK-1")
	text := h.must("assign_task", args)
	assert.True(t, h.recorded, "a session that reads the message at once is known to have the task")
	assert.Contains(t, text, `"message_id":"`+a.MessageID+`"`)

	h.hands.EXPECT().Assign(mock.Anything, mock.Anything, mock.Anything).Return(nil, task.ErrAlreadyAssigned.Wrap(errors.New(`it waits for session s-codex "codex executor"`))).Once()
	assert.Contains(t, h.refused("assign_task", args), "codex executor")

	h.hands.EXPECT().InFlight(mock.Anything, h.project.ID.Hex()).Return([]*taskmodel.Task{h.work}, nil).Once()
	h.hands.EXPECT().Ended(mock.Anything, h.project.ID.Hex()).Return(nil, nil).Once()
	got := h.must("work_in_flight", map[string]any{"project_key": "WORK"})
	assert.Contains(t, got, `"note":"rule 5"`)
	assert.Contains(t, got, `"message_id":"`+a.MessageID+`"`)

	h.hands.EXPECT().Unassign(mock.Anything, h.work, "s-other", mock.Anything).Return(task.ErrNotAssignedTo).Once()
	h.refused("unassign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-other"})
	h.hands.EXPECT().Unassign(mock.Anything, h.work, "s-codex", mock.Anything).Return(nil).Once()
	h.must("unassign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-codex"})

	// The areas of the token reach the task service, which hides a task outside them.
	h.as = limitedToWork
	h.tasks.Service.EXPECT().GetByKey(mock.MatchedBy(func(ctx context.Context) bool { return areascope.From(ctx) != nil }), "DEMO-1").Return(nil, task.ErrTaskNotFound).Once()
	h.refused("assign_task", map[string]any{"task_key": "DEMO-1", "session_id": "s-codex", "text": "x"})
}

// A permission check stopped the last step, so it needs the owner's yes: no session gets
// that step before the answer, and only other work on the task is handed out meanwhile.
func TestMCP_AssignTask_AStepOfTheOwnerIsNotHandedToASession(t *testing.T) {
	h := newHandRig(t)
	h.work.Status = taskmodel.StatusReview
	h.work.Questions = []taskmodel.Question{{ID: "Q1", Text: "May v1.2.0 be published?", OwnerHands: "permission to publish v1.2.0"}}
	args := map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"}
	h.serve()

	assert.Contains(t, h.must("get_task", map[string]any{"task_key": "WORK-1"}), `"owner_hands":"permission to publish v1.2.0"`)
	assert.Contains(t, h.refused("assign_task", args), "its open question Q1 waits for something only the owner can give")

	h.assigns(func(task.AssignInput) bool { return true })
	h.sends("s-codex", nil, "copy the measurements")
	args["beside_owner_step"], args["text"] = true, "copy the measurements; the release waits for the owner"
	h.must("assign_task", args)
}

// Before the hand-over the work itself is not done, so the task is still handed out.
func TestMCP_AssignTask_AStepOfTheOwnerStopsOnlyAHandedOverTask(t *testing.T) {
	h := newHandRig(t)
	h.work.Status = taskmodel.StatusInProgress
	h.work.Questions = []taskmodel.Question{{ID: "Q1", Text: "May v1.2.0 be published?", OwnerHands: "permission to publish v1.2.0"}}
	h.assigns(func(task.AssignInput) bool { return true })
	h.sends("s-codex", nil, "yours")
	h.serve().must("assign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"})
}

// The hand-offs in flight say when the session that a task waits for is on other work.
func TestMCP_WorkInFlight_SaysThatTheSessionIsBusy(t *testing.T) {
	h := newHandRig(t)
	who := mocks.NewOrchestrators(t)
	h.work.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s-codex", ExpiresAt: utc.Now().Add(time.Hour)}
	// One whose assignment ran out comes first: it is not listed, and must not shift the ids.
	ran := &taskmodel.Task{ID: bson.NewObjectID(), Key: "WORK-9", Assignment: &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s-home"}}
	h.hands.EXPECT().InFlight(mock.Anything, h.project.ID.Hex()).Return([]*taskmodel.Task{ran, h.work}, nil)
	h.hands.EXPECT().Ended(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().AtWork(mock.Anything, []string{"s-codex"}, []bson.ObjectID{h.work.ID}).Return(map[string]bool{"s-codex": true}, nil).Once()
	h.serve(func(s *mcpserver.Server) { s.WithOrchestrators(who) })
	inFlight := map[string]any{"project_key": "WORK"}
	assert.Contains(t, h.must("work_in_flight", inFlight), `"session_busy":true`)
	who.EXPECT().AtWork(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Once()
	assert.NotContains(t, h.must("work_in_flight", inFlight), `"session_busy":true`)
}
