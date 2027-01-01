package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	agentmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Mocks and contexts that tests of both packages of mcpserver share.

// quietConfig is a Config with the services that New needs and no test calls.
func quietConfig(t testing.TB) *Config {
	return &Config{Tasks: taskmocks.NewService(t), Comments: taskmocks.NewCommentService(t), Projects: projectmocks.NewService(t), Logger: zap.NewNop()}
}

// CtxOf is a call of the agent whose key is token.
func CtxOf(token string) context.Context {
	ctx := tenant.Set(context.Background(), "t1")
	return actor.Set(ctx, actor.Actor{ID: token, Type: actor.TypeAgent})
}

// InTenant is alice's or another person's agent key of one tenant.
func InTenant(tenantID, person, token string) context.Context {
	ctx := tenant.Set(context.Background(), tenantID)
	return actor.WithOwner(actor.Set(ctx, actor.Actor{ID: token, Type: actor.TypeAgent}), person)
}

// SessionRow is an open session that its runner listed just now, or a closed one.
func SessionRow(id, name, machine string, closed bool) eventmodel.SessionRow {
	polled := utc.Now()
	r := eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id, Name: name, Machine: machine, Cwd: "/w", Closed: closed, ChannelSeenAt: &polled}, State: eventmodel.LivenessActive}
	if closed {
		at := utc.Now()
		r.EndedAt = &at
	}
	return r
}

// Listing is a project service that lists copies of these projects, as storage would.
func Listing(t testing.TB, list ...*projectmodel.Project) *projectmocks.Service {
	m := projectmocks.NewService(t)
	m.EXPECT().List(mock.Anything).RunAndReturn(func(context.Context) ([]*projectmodel.Project, error) {
		out := make([]*projectmodel.Project, 0, len(list))
		for _, p := range list {
			c := *p
			out = append(out, &c)
		}
		return out, nil
	}).Maybe()
	return m
}

// SessionsOf is a session list of rows; older are past its week and only read by id.
// A change that a test makes to a row is seen by the next read.
func SessionsOf(t testing.TB, rows []eventmodel.SessionRow, older ...eventmodel.SessionRow) *agentmocks.SessionList {
	m := agentmocks.NewSessionList(t)
	m.EXPECT().ListSessions(mock.Anything).Return(rows, nil).Maybe()
	for _, set := range [][]eventmodel.SessionRow{rows, older} {
		for i := range set {
			m.EXPECT().GetSession(mock.Anything, set[i].SessionID).Return(&set[i], nil).Maybe()
		}
	}
	m.EXPECT().GetSession(mock.Anything, mock.Anything).Return(nil, agentevent.ErrSessionNotFound).Maybe()
	return m
}

// UnreadableSessions is a session list whose single rows cannot be read.
func UnreadableSessions(t testing.TB, err error) *agentmocks.SessionList {
	m := agentmocks.NewSessionList(t)
	m.EXPECT().GetSession(mock.Anything, mock.Anything).Return(nil, err).Maybe()
	return m
}

// OneTask is a task service that can read tk and no other key.
func OneTask(t testing.TB, tk *taskmodel.Task) *taskmocks.Service {
	m := taskmocks.NewService(t)
	m.EXPECT().GetByKey(mock.Anything, tk.Key).Return(tk, nil).Maybe()
	m.EXPECT().GetByKey(mock.Anything, mock.Anything).Return(nil, errx.NotFound("task not found")).Maybe()
	m.EXPECT().GetByID(mock.Anything, mock.Anything).Return(tk, nil).Maybe()
	return m
}

// Post sends one JSON-RPC request to the handler of s and returns the answer.
func Post(tb testing.TB, s *Server, body string) string { tb.Helper(); return post(tb, s, body) }
