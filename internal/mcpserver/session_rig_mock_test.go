package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/dispatch"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// sentBox is what reached the session messenger: the receivers of the queued messages.
// Fail makes every write fail; status and answers are what a read of a message gives.
type sentBox struct {
	to      []string
	fail    error
	status  *agentmsg.Message
	answers []agentmsg.Message
}

func messengerOf(t *testing.T, f *sentBox) *mocks.SessionMessenger {
	m := mocks.NewSessionMessenger(t)
	m.EXPECT().SendAs(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, sid, _, _ string) (*agentmsg.Message, error) {
			if f.fail != nil {
				return nil, f.fail
			}
			f.to = append(f.to, sid)
			return &agentmsg.Message{ID: bson.NewObjectID(), SessionID: sid}, nil
		}).Maybe()
	m.EXPECT().MessageStatus(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string) (*agentmsg.Message, []agentmsg.Message, error) {
			return f.status, f.answers, nil
		}).Maybe()
	return m
}

// projectRig has five sessions, three of them in FILM, plus one in no project, and the
// task DEMO-1. A test that changes cfg takes a new server from it.
type projectRig struct {
	cfg  mcpserver.Config
	s    *mcpserver.Server
	msgs *sentBox
	// orchestrators is set by the rig of a hosted orchestrator.
	orchestrators mcpserver.Orchestrators
	sched         *scheduled
	assigned      int
	dispatched    bson.ObjectID   // the project of the newest dispatch
	task          *taskmodel.Task // of DEMO
	demo, film    *projectmodel.Project
	rows          []eventmodel.SessionRow
}

// newProjectRig names the sessions by ids, when given, in the order d1, d2, f1, f2, f3, none.
func newProjectRig(t *testing.T, ids ...string) *projectRig {
	r := &projectRig{
		msgs: &sentBox{}, sched: &scheduled{},
		demo: &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}, film: &projectmodel.Project{ID: bson.NewObjectID(), Key: "FILM"},
	}
	r.task = &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ProjectID: r.demo.ID}
	projects := []*projectmodel.Project{r.demo, r.demo, r.film, r.film, r.film, nil}
	for i, id := range []string{"d1", "d2", "f1", "f2", "f3", "none"} {
		if i < len(ids) && ids[i] != "" {
			id = ids[i]
		}
		x := mcpserver.SessionRow(id, "codex "+id, "laptop", false)
		x.ProjectsKnown = true
		if p := projects[i]; p != nil {
			x.Projects = []eventmodel.ProjectRef{{ID: p.ID, Key: p.Key}}
		}
		r.rows = append(r.rows, x)
	}
	hand := taskmocks.NewHandoffs(t)
	hand.EXPECT().Assign(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string, task.AssignInput) (*taskmodel.Assignment, error) {
			r.assigned++
			r.task.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), ExpiresAt: utc.Now().Add(time.Hour)}
			return r.task.Assignment, nil
		}).Maybe()
	noReview := taskmocks.NewCommentService(t)
	noReview.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	jobs := mocks.NewDispatcher(t)
	jobs.EXPECT().Start(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, p bson.ObjectID) (*dispatch.Job, error) {
			r.dispatched = p
			return &dispatch.Job{}, nil
		}).Maybe()
	r.cfg = mcpserver.Config{
		Logger: zap.NewNop(), Sessions: mcpserver.SessionsOf(t, r.rows), SessionMessages: messengerOf(t, r.msgs), Handoffs: hand,
		Scheduled: scheduledMock(t, r.sched), Dispatcher: jobs, Comments: noReview,
		Projects: mcpserver.Listing(t, r.demo, r.film), Tasks: mcpserver.OneTask(t, r.task),
	}
	r.s = mcpserver.Bare(&r.cfg)
	return r
}
