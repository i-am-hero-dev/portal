package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// handOut is what assign_task and work_in_flight ask for.
type handOut struct {
	handoffs  *taskmocks.Handoffs
	sessions  *eventmocks.SessionList
	messenger *mcpmocks.SessionMessenger
	// told are the texts that reached the session.
	told []string
}

// dispatches wires one reachable session, s-codex, before serve.
func (r *rig) dispatches() *handOut {
	d := &handOut{handoffs: taskmocks.NewHandoffs(r.t), sessions: eventmocks.NewSessionList(r.t), messenger: mcpmocks.NewSessionMessenger(r.t)}
	now := utc.Now()
	row := eventmodel.SessionRow{Session: eventmodel.Session{SessionID: "s-codex", ChannelSeenAt: &now, LastEventAt: now}, ProjectsKnown: true, Projects: []eventmodel.ProjectRef{{ID: r.project.ID, Key: r.project.Key}}}
	d.sessions.EXPECT().GetSession(mock.Anything, "s-codex").Return(&row, nil).Maybe()
	d.sessions.EXPECT().ListSessions(mock.Anything).Return([]eventmodel.SessionRow{row}, nil).Maybe()
	r.cfg.Handoffs, r.cfg.Sessions, r.cfg.SessionMessages = d.handoffs, d.sessions, d.messenger
	return d
}

// handsOut expects one assignment of s that ends with its message sent.
func (d *handOut) handsOut(s *taskmodel.Task) {
	d.handoffs.EXPECT().Assign(mock.Anything, s.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in task.AssignInput) (*taskmodel.Assignment, error) {
		s.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: in.SessionID, ExpiresAt: utc.Now().Add(time.Hour)}
		return s.Assignment, nil
	}).Once()
	d.messenger.EXPECT().SendAs(mock.Anything, mock.Anything, "s-codex", "", mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, to, _, text string) (*agentmsg.Message, error) {
		d.told = append(d.told, text)
		return &agentmsg.Message{ID: id, SessionID: to}, nil
	}).Once()
}

// runsAtLimit is a run reader that can also list the waits.
type runsAtLimit struct {
	*mcpmocks.Runs
	waits
}

type waits interface{ mcpserver.LimitWaits }

// A session at a usage limit gets no new work and nothing is sent; work_in_flight
// shows the waits of the projects that the caller sees only.
func TestLimitWaits_NoNewWorkForAWaitingSession(t *testing.T) {
	r := newRig(t)
	const state = "waiting for the limit reset at 21:30 UTC"
	runs, waits := mcpmocks.NewRuns(t), mcpmocks.NewLimitWaits(t)
	r.cfg.Runs = runsAtLimit{runs, waits}
	d := r.dispatches()
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	waits.EXPECT().LimitWaits(mock.Anything).Return([]mcpserver.LimitWaitView{{TaskKey: "WORK-1", SessionID: "s-codex", State: state}, {TaskKey: "DEMO-1", SessionID: "s-home", State: state}}, nil).Times(3)
	d.handoffs.EXPECT().InFlight(mock.Anything, "").Return(nil, nil).Once()
	d.handoffs.EXPECT().InFlight(mock.Anything, r.project.ID.Hex()).Return(nil, nil).Once()
	d.handoffs.EXPECT().Ended(mock.Anything, mock.Anything).Return(nil, nil).Times(2)
	r.serve()
	args := map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"}

	assert.Contains(t, r.refused("assign_task", args), state)
	for _, in := range []map[string]any{{}, {"project_key": "WORK"}} {
		text := r.must("work_in_flight", in)
		assert.Contains(t, text, `"limit_waits"`)
		assert.Contains(t, text, "WORK-1")
		assert.NotContains(t, text, "DEMO-1", "a key of Work does not see Home")
	}

	waits.EXPECT().LimitWaits(mock.Anything).Return(nil, nil)
	d.handsOut(r.work)
	r.must("assign_task", args)
}
