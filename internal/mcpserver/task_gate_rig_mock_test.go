package mcpserver_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	agmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/utc"
)

// gateToolRig is the rig with the review of the text of a task, two open sessions of the
// project (s-codex, codex-0199-ab) and a queue of messages.
type gateToolRig struct {
	*rig
	reader   *mocks.TaskReader
	handoffs *taskmocks.Handoffs
	messages *mocks.SessionMessenger
	sessions *agmocks.SessionList
	hosted   *mocks.HostedReviews
	// orchestrators is nil unless a test lists sessions.
	orchestrators *mocks.Orchestrators
	// recorded is the assignment that the tool had stored last.
	recorded taskmodel.Assignment
}

func newGateToolRig(t *testing.T) *gateToolRig {
	t.Helper()
	g := &gateToolRig{rig: newRig(t)}
	g.reader, g.handoffs, g.messages = mocks.NewTaskReader(t), taskmocks.NewHandoffs(t), mocks.NewSessionMessenger(t)
	g.sessions, g.hosted = agmocks.NewSessionList(t), mocks.NewHostedReviews(t)
	g.sessions.EXPECT().ListSessions(mock.Anything).RunAndReturn(func(context.Context) ([]eventmodel.SessionRow, error) {
		return []eventmodel.SessionRow{g.row("s-codex"), g.row("codex-0199-ab")}, nil
	}).Maybe()
	g.sessions.EXPECT().GetSession(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) (*eventmodel.SessionRow, error) {
		if id != "s-codex" && id != "codex-0199-ab" {
			return nil, agentevent.ErrSessionNotFound
		}
		row := g.row(id)
		return &row, nil
	}).Maybe()
	g.cfg.Handoffs, g.cfg.Sessions, g.cfg.SessionMessages = g.handoffs, g.sessions, g.messages
	g.comments.CommentService.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	g.tasks.Service.EXPECT().List(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	return g
}

func (g *gateToolRig) row(id string) eventmodel.SessionRow {
	seen := utc.Now()
	return eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id, ChannelSeenAt: &seen, LastEventAt: seen}, Projects: []eventmodel.ProjectRef{{ID: g.project.ID}}, ProjectsKnown: true}
}

// start serves with the reader and the hosted reviews wired.
func (g *gateToolRig) start() {
	g.serve(func(s *mcpserver.Server) {
		s.WithTaskReader(g.reader)
		s.WithHostedReviews(g.hosted)
		if g.orchestrators != nil {
			s.WithOrchestrators(g.orchestrators)
		}
	})
}

// looks expects the gate to look at the task, for the session, and to answer with p.
func (g *gateToolRig) looks(sessionID string, p taskread.Pass, err error) *mock.Call {
	return g.reader.EXPECT().ForSession(mock.Anything, mock.Anything, sessionID).Return(p, err).Once()
}

// assigns expects the assignment to be recorded; it is on the task from then on.
func (g *gateToolRig) assigns() {
	g.handoffs.EXPECT().Assign(mock.Anything, g.work.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in task.AssignInput) (*taskmodel.Assignment, error) {
		g.work.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: in.SessionID, MessageID: in.MessageID, Settle: in.Settle, ExpiresAt: utc.Now().Add(time.Hour)}
		g.recorded = *g.work.Assignment
		a := g.recorded
		return &a, nil
	}).Once()
}

// cancels expects the assignment to be taken off again.
func (g *gateToolRig) cancels() {
	g.messages.EXPECT().GiveUp(mock.Anything, g.itsMessage(), "s-codex").Return(true, nil).Once()
	g.handoffs.EXPECT().CancelAssignment(mock.Anything, g.work.ID.Hex(), mock.MatchedBy(func(a *taskmodel.Assignment) bool { return a.ID == g.recorded.ID })).Return(nil).Once()
}

// itsMessage matches the id that the assignment was recorded with, any when there is none.
func (g *gateToolRig) itsMessage() any {
	return mock.MatchedBy(func(id bson.ObjectID) bool { return g.recorded.ID.IsZero() || id.Hex() == g.recorded.MessageID })
}

// queues expects the message and answers like the queue.
func (g *gateToolRig) queues(sessionID string, during func(ctx context.Context, text string) error) {
	g.messages.EXPECT().SendAs(mock.Anything, g.itsMessage(), sessionID, "", mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, sid, _, text string) (*agentmsg.Message, error) {
		if during != nil {
			if err := during(ctx, text); err != nil {
				return nil, err
			}
		}
		return &agentmsg.Message{ID: id, SessionID: sid}, nil
	}).Once()
}

func (g *gateToolRig) assignArgs() map[string]any {
	return map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"}
}

// listsReviewers makes ids the sessions that the project lists for reviews.
func (g *gateToolRig) listsReviewers(ids ...string) {
	g.orchestrators = mocks.NewOrchestrators(g.t)
	g.orchestrators.EXPECT().ReviewSessions(mock.Anything, g.project.ID).Return(ids, nil).Maybe()
	g.orchestrators.EXPECT().OpenSessions(mock.Anything, g.project.ID).Return(nil, nil).Maybe()
}

// view is the task as get_task shows it.
func (g *gateToolRig) view(key string) mcpserver.TaskView {
	g.t.Helper()
	var out mcpserver.TaskOut
	require.NoError(g.t, json.Unmarshal([]byte(g.must("get_task", map[string]any{"task_key": key})), &out))
	return out.Task
}
