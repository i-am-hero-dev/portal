package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

type findSessions struct {
	agentevent.SessionList
	rows []model.SessionRow
}

func (f findSessions) ListSessions(context.Context) ([]model.SessionRow, error) { return f.rows, nil }

type findMessenger struct {
	SessionMessenger
	sentTo string
	status *agentmsg.Message
	answer []agentmsg.Message
}

func (f *findMessenger) SendToSession(_ context.Context, sid, _, _ string) (*agentmsg.Message, error) {
	f.sentTo = sid
	return &agentmsg.Message{ID: bson.NewObjectID(), SessionID: sid}, nil
}

func (f *findMessenger) MessageStatus(context.Context, string) (msg *agentmsg.Message, answers []agentmsg.Message, err error) {
	return f.status, f.answer, nil
}

func row(id, name, machine string, closed bool) model.SessionRow {
	r := model.SessionRow{Session: model.Session{SessionID: id, Name: name, Machine: machine, Cwd: "/w", Closed: closed}, State: model.LivenessActive}
	if closed {
		at := utc.Now()
		r.EndedAt = &at
	}
	return r
}

func findServer(m *findMessenger) *Server {
	return &Server{cfg: Config{SessionMessages: m, Sessions: findSessions{rows: []model.SessionRow{
		row("s-pr", "PR #185 in backend", "work-laptop", false),
		row("s-setup", "iamhero setup", "work-laptop", false),
		row("s-old", "nc-d2", "work-laptop", true),
		row("s-mac", "iamhero setup", "desk-mac", false),
	}}}}
}

func TestListSessions_FilterByMachineAndQueryHidesEnded(t *testing.T) {
	s := findServer(&findMessenger{})
	_, out, err := s.listSessions(context.Background(), nil, ListSessionsIn{SessionFilter: SessionFilter{Machine: "LAPTOP", Query: "pr #185"}})
	require.NoError(t, err)
	require.Len(t, out.Sessions, 1)
	assert.Equal(t, "s-pr", out.Sessions[0].SessionID)

	_, out, err = s.listSessions(context.Background(), nil, ListSessionsIn{SessionFilter: SessionFilter{Machine: "laptop"}})
	require.NoError(t, err)
	assert.Len(t, out.Sessions, 2, "the ended nc-d2 is left out")

	_, out, err = s.listSessions(context.Background(), nil, ListSessionsIn{SessionFilter: SessionFilter{Query: "nc-d2"}, IncludeEnded: true})
	require.NoError(t, err)
	require.Len(t, out.Sessions, 1)
	assert.True(t, out.Sessions[0].Ended)
	assert.NotEmpty(t, out.Sessions[0].EndedAt)
}

func TestSendSessionMessage_ToFilter(t *testing.T) {
	m := &findMessenger{}
	s := findServer(m)
	_, out, err := s.sendSessionMessage(context.Background(), nil, SendSessionMessageIn{To: &SessionFilter{Machine: "laptop", Query: "setup"}, Text: "update"})
	require.NoError(t, err)
	assert.Equal(t, "s-setup", m.sentTo)
	assert.Equal(t, "s-setup", out.SessionID)
}

func TestSendSessionMessage_AmbiguousOrNoMatchSendsNothing(t *testing.T) {
	m := &findMessenger{}
	s := findServer(m)
	_, _, err := s.sendSessionMessage(context.Background(), nil, SendSessionMessageIn{To: &SessionFilter{Query: "setup"}, Text: "x"})
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "s-setup")
	assert.Contains(t, err.Error(), "s-mac")

	_, _, err = s.sendSessionMessage(context.Background(), nil, SendSessionMessageIn{To: &SessionFilter{Query: "nc-d2"}, Text: "x"})
	require.Error(t, err, "an ended session is not a target")
	assert.Equal(t, 404, errx.HTTPStatus(err))
	assert.Empty(t, m.sentTo)
}

func TestGetSessionMessage_StateAndAnswers(t *testing.T) {
	now := utc.Now()
	seen := now.Add(-time.Minute)
	sent := &agentmsg.Message{ID: bson.NewObjectID(), SessionID: "s-setup", CreatedAt: now.Add(-2 * time.Minute), DeliveredAt: &seen, DeliveredVia: "runner", SeenAt: &seen}
	ans := agentmsg.Message{ID: bson.NewObjectID(), SessionID: "s-setup", Kind: agentmsg.KindReply, CreatedAt: now, Text: "done"}
	s := findServer(&findMessenger{status: sent, answer: []agentmsg.Message{ans}})

	_, out, err := s.getSessionMessage(context.Background(), nil, GetSessionMessageIn{MessageID: sent.ID.Hex()})
	require.NoError(t, err)
	assert.Equal(t, "seen", out.State)
	assert.Equal(t, "runner", out.Via)
	require.Len(t, out.Answers, 1)
	assert.Equal(t, "done", out.Answers[0].Text)
	assert.Equal(t, "s-setup", out.Answers[0].FromSession)
}

// A message to an ended session is still queued, but the result says the
// session ended and names the open session with the same folder on that
// machine; a live target gets no warning.
func TestSendSessionMessage_EndedSessionWarns(t *testing.T) {
	m := &findMessenger{}
	s := findServer(m)
	s.cfg.Logger = zap.NewNop()
	_, out, err := s.sendSessionMessage(ctxOf("tok"), nil, SendSessionMessageIn{SessionID: "s-old", Text: "review please"})
	require.NoError(t, err)
	assert.Equal(t, "queued", out.Status)
	assert.Equal(t, "s-old", m.sentTo, "still queued: a resumed session gets it")
	assert.Contains(t, out.Warning, "session s-old ended at ")
	assert.Contains(t, out.Warning, "nobody reads it")
	assert.Equal(t, []string{"s-pr", "s-setup"}, out.OpenAlternatives, "open sessions in the same folder on the same machine; not the other machine")

	_, out, err = s.sendSessionMessage(ctxOf("tok"), nil, SendSessionMessageIn{SessionID: "s-pr", Text: "hi"})
	require.NoError(t, err)
	assert.Empty(t, out.Warning)
	assert.Empty(t, out.OpenAlternatives)
}

// An empty folder or name matches nothing: an ended session without a name
// and folder gets no alternatives, even though other sessions on the
// machine have no name or folder either.
func TestSendSessionMessage_EndedSessionEmptyFieldsMatchNothing(t *testing.T) {
	bare := func(id string, closed bool) model.SessionRow {
		r := row(id, "", "desk-mac", closed)
		r.Cwd = ""
		return r
	}
	named := row("s-named", "", "desk-mac", false)
	named.Cwd = "/other"
	m := &findMessenger{}
	s := &Server{cfg: Config{SessionMessages: m, Logger: zap.NewNop(), Sessions: findSessions{rows: []model.SessionRow{
		bare("s-gone", true), bare("s-stranger", false), named,
	}}}}
	_, out, err := s.sendSessionMessage(ctxOf("tok"), nil, SendSessionMessageIn{SessionID: "s-gone", Text: "x"})
	require.NoError(t, err)
	assert.Contains(t, out.Warning, "session s-gone ended")
	assert.Contains(t, out.Warning, "No open session on that machine has the same folder or name.")
	assert.Empty(t, out.OpenAlternatives, "an empty name or folder is not a match")
}
