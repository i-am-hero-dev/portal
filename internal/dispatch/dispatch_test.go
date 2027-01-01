package dispatch_test

import (
	"context"
	"encoding/json"
	"testing"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/dispatch"
	"iamhero.dev/pkg/utc"
)

// script replays canned model responses and records the requests.
type script struct {
	replies []string
	calls   []anthropicsdk.MessageNewParams
}

func (s *script) New(_ context.Context, p *anthropicsdk.MessageNewParams) (*anthropicsdk.Message, error) {
	s.calls = append(s.calls, *p)
	var m anthropicsdk.Message
	if err := json.Unmarshal([]byte(s.replies[len(s.calls)-1]), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

type sessions []model.SessionRow

func (s sessions) ListSessions(context.Context) ([]model.SessionRow, error) { return s, nil }
func (s sessions) GetSession(_ context.Context, id string) (*model.SessionRow, error) {
	for i := range s {
		if s[i].SessionID == id {
			return &s[i], nil
		}
	}
	return nil, agentevent.ErrSessionNotFound
}

// SetTitle is not used by the dispatcher.
func (s sessions) SessionsWithProjects(context.Context, []string) ([]model.SessionRow, error) {
	return s, nil
}
func (s sessions) SetTitle(context.Context, string, string) error { return nil }

type sender struct{ got []agentmsg.Message }

func (f *sender) SendToSession(_ context.Context, sid, text, by string) (*agentmsg.Message, error) {
	m := agentmsg.Message{ID: bson.NewObjectID(), SessionID: sid, Text: text, By: by}
	f.got = append(f.got, m)
	return &m, nil
}

func toolUse(id, name, input string) string {
	return `{"id":"msg","type":"message","role":"assistant","model":"claude-haiku-5-5","stop_reason":"tool_use",
"content":[{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":` + input + `}],"usage":{"input_tokens":1,"output_tokens":1}}`
}

func text(t string) string {
	return `{"id":"msg","type":"message","role":"assistant","model":"claude-haiku-5-5","stop_reason":"end_turn",
"content":[{"type":"text","text":"` + t + `"}],"usage":{"input_tokens":1,"output_tokens":1}}`
}

func fixture() sessions {
	now := utc.Now()
	return sessions{
		// s-1 has no channel (cannot receive), s-2 polls its channel.
		{Session: model.Session{SessionID: "s-1", Machine: "mac", TaskKey: "HERO-1", LastEventAt: now}, State: model.LivenessActive},
		{Session: model.Session{SessionID: "s-2", Machine: "build-box", TaskKey: "HERO-2", LastEventAt: now, ChannelSeenAt: &now}, State: model.LivenessActive},
	}
}

func newSvc(t *testing.T, sc *script, snd *sender) *dispatch.Service {
	t.Helper()
	svc, err := dispatch.New(dispatch.Config{Messages: sc, Sessions: fixture(), Sender: snd, Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc
}

func TestDispatch_SendsToTheChosenSession(t *testing.T) {
	sc := &script{replies: []string{
		toolUse("t1", "list_sessions", `{}`),
		toolUse("t2", "send_session_message", `{"session_id":"s-2","text":"Run the tests."}`),
		text("Sent to the HERO-2 session on build-box."),
	}}
	snd := &sender{}
	res, err := newSvc(t, sc, snd).Dispatch(context.Background(), "tell whoever works on HERO-2 to run the tests", bson.NilObjectID)
	require.NoError(t, err)

	require.Len(t, snd.got, 1)
	assert.Equal(t, "s-2", snd.got[0].SessionID)
	assert.Equal(t, dispatch.SenderName, snd.got[0].By)
	require.Len(t, res.Sent, 1)
	assert.Equal(t, "HERO-2", res.Sent[0].TaskKey)
	assert.Equal(t, "Sent to the HERO-2 session on build-box.", res.Reply)

	require.Len(t, sc.calls, 3)
	assert.Equal(t, dispatch.DefaultModel, sc.calls[0].Model)
	// The second request carries the session list as the tool result.
	b, err := json.Marshal(sc.calls[1].Messages)
	require.NoError(t, err)
	assert.Contains(t, string(b), `\"session_id\":\"s-2\"`)
}

func TestDispatch_UnknownSessionIsNotSent(t *testing.T) {
	sc := &script{replies: []string{
		toolUse("t1", "send_session_message", `{"session_id":"made-up","text":"x"}`),
		text("No such session."),
	}}
	snd := &sender{}
	res, err := newSvc(t, sc, snd).Dispatch(context.Background(), "ping the demo session", bson.NilObjectID)
	require.NoError(t, err)
	assert.Empty(t, snd.got)
	assert.Empty(t, res.Sent)
	b, err := json.Marshal(sc.calls[1].Messages)
	require.NoError(t, err)
	assert.Contains(t, string(b), "no such session: made-up", "the model is told, so it can explain")
}

func TestDispatch_EmptyInstructionIsRefused(t *testing.T) {
	_, err := newSvc(t, &script{}, &sender{}).Dispatch(context.Background(), "   ", bson.NilObjectID)
	require.Error(t, err)
}

// The session list tells the model which sessions can be sent a message,
// and a refusal of the inbox comes back to the model as an error result.
func TestDispatch_ListSaysWhichSessionsCanReceive(t *testing.T) {
	sc := &script{replies: []string{
		toolUse("t1", "list_sessions", `{}`),
		text("done"),
	}}
	_, err := newSvc(t, sc, &sender{}).Dispatch(context.Background(), "who can I tell things", bson.NilObjectID)
	require.NoError(t, err)
	b, err := json.Marshal(sc.calls[1].Messages)
	require.NoError(t, err)
	assert.Contains(t, string(b), `\"session_id\":\"s-1\"`)
	assert.Contains(t, string(b), `\"can_receive\":false`)
	assert.Contains(t, string(b), `\"can_receive\":true`)
}

type refusing struct{}

func (refusing) SendToSession(_ context.Context, sid, _, _ string) (*agentmsg.Message, error) {
	return nil, agentmsg.NoChannelError(sid)
}

func TestDispatch_RefusedSendIsReportedToTheModel(t *testing.T) {
	sc := &script{replies: []string{
		toolUse("t1", "send_session_message", `{"session_id":"s-1","text":"x"}`),
		text("s-1 has no channel"),
	}}
	svc, err := dispatch.New(dispatch.Config{Messages: sc, Sessions: fixture(), Sender: refusing{}, Logger: zap.NewNop()})
	require.NoError(t, err)
	res, err := svc.Dispatch(context.Background(), "tell s-1 x", bson.NilObjectID)
	require.NoError(t, err)
	assert.Empty(t, res.Sent)
	b, err := json.Marshal(sc.calls[1].Messages)
	require.NoError(t, err)
	assert.Contains(t, string(b), "has no iamhero channel")
}

// A dispatch limited to a project neither shows nor reaches other sessions,
// even when the model invents the id.
func TestDispatch_StaysInItsProject(t *testing.T) {
	demo := bson.NewObjectID()
	list := fixture()
	list[0].Projects, list[0].ProjectsKnown = []model.ProjectRef{{ID: demo, Key: "DEMO"}}, true
	list[1].Projects, list[1].ProjectsKnown = []model.ProjectRef{{ID: bson.NewObjectID(), Key: "FILM"}}, true
	sc := &script{replies: []string{
		toolUse("t1", "list_sessions", `{}`),
		toolUse("t2", "send_session_message", `{"session_id":"s-2","text":"Run the tests."}`),
		text("Nothing sent."),
	}}
	snd := &sender{}
	svc, err := dispatch.New(dispatch.Config{Messages: sc, Sessions: list, Sender: snd, Logger: zap.NewNop()})
	require.NoError(t, err)
	res, err := svc.Dispatch(context.Background(), "tell everybody to run the tests", demo)
	require.NoError(t, err)
	assert.Empty(t, res.Sent)
	assert.Empty(t, snd.got)
	seen, err := json.Marshal(sc.calls[2].Messages)
	require.NoError(t, err)
	assert.Contains(t, string(seen), "s-1")
	assert.NotContains(t, string(seen), "build-box", "the other project's session is not listed")
	assert.Contains(t, string(seen), "works in another project")
}
