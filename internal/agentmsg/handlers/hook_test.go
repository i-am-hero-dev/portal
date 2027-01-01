package handlers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/handlers"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type sessions map[string]*eventmodel.Session

func (s sessions) FindSession(_ context.Context, id string) (*eventmodel.Session, error) {
	if v, ok := s[id]; ok {
		return v, nil
	}
	return nil, agentevent.ErrSessionNotFound
}

func (s sessions) TouchChannels(ctx context.Context, ids []string, at time.Time) error {
	for _, id := range ids {
		if err := s.TouchChannel(ctx, id, at); err != nil {
			return err
		}
	}
	return nil
}

// TouchChannel records the channel poll on the fake session.
func (s sessions) TouchChannel(_ context.Context, id string, at time.Time) error {
	if v, ok := s[id]; ok {
		v.ChannelSeenAt = &at
	}
	return nil
}

// inbox fakes the agent inbox: msgs are task messages, direct holds the
// direct messages per session; both are acked when returned.
type inbox struct {
	msgs   []agentmsg.Message
	direct map[string][]agentmsg.Message
	vias   []string // the via of every ForSession call, in order
	// replies are the stored answers (ReplyFromSession).
	replies []agentmsg.Message
}

func (i *inbox) ReplyAndForwardOnce(_ context.Context, sid, text, _, replyID string) (*agentmsg.Message, error) {
	if sid == "unknown" {
		return nil, errx.NotFound("session not found")
	}
	// Like the service: the same reply id returns the stored answer.
	for k := range i.replies {
		if replyID != "" && i.replies[k].ReplyID == replyID {
			return &i.replies[k], nil
		}
	}
	m := agentmsg.Message{ID: bson.NewObjectID(), SessionID: sid, Kind: agentmsg.KindReply, Text: text, ReplyID: replyID}
	i.replies = append(i.replies, m)
	return &m, nil
}

func (i *inbox) ForSession(_ context.Context, sid, via string) ([]agentmsg.Message, error) {
	i.vias = append(i.vias, via)
	out := i.direct[sid]
	delete(i.direct, sid)
	return out, nil
}

func (i *inbox) ForHook(_ context.Context, _ bson.ObjectID) ([]agentmsg.Message, error) {
	out := i.msgs
	i.msgs = nil // acked
	return out, nil
}

func get(t *testing.T, app *fiber.App, url string) (int, handlers.PendingResponse) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(fiber.MethodGet, url, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var out handlers.PendingResponse
	if resp.StatusCode == 200 {
		require.NoError(t, json.Unmarshal(b, &out))
	}
	return resp.StatusCode, out
}

func TestPending_BoundSessionGetsContextOnce(t *testing.T) {
	tid := bson.NewObjectID()
	in := &inbox{msgs: []agentmsg.Message{{TaskKey: "HERO-93", Kind: agentmsg.KindComment, Text: "check the hook", By: "the owner"}}}
	app := fiber.New()
	handlers.New(sessions{"s1": {TaskID: &tid}, "s2": {}}, in).RegisterRoutes(app)

	code, out := get(t, app, "/api/v1/agent-messages?session_id=s1")
	assert.Equal(t, 200, code)
	assert.Equal(t, 1, out.Count)
	assert.Contains(t, out.Context, "HERO-93: the owner commented: check the hook")
	assert.Contains(t, out.Context, "not typed here")

	_, out = get(t, app, "/api/v1/agent-messages?session_id=s1")
	assert.Empty(t, out.Context, "shown once")

	_, out = get(t, app, "/api/v1/agent-messages?session_id=s2")
	assert.Zero(t, out.Count, "unbound session")
	_, out = get(t, app, "/api/v1/agent-messages?session_id=nope")
	assert.Zero(t, out.Count, "unknown session")
	code, _ = get(t, app, "/api/v1/agent-messages")
	assert.NotEqual(t, 200, code)
}

func TestPending_DirectMessageReachesUnboundSession(t *testing.T) {
	tid := bson.NewObjectID()
	in := &inbox{
		msgs: []agentmsg.Message{{TaskKey: "HERO-1", Kind: agentmsg.KindStatus, Text: "todo → review", By: "the owner"}},
		direct: map[string][]agentmsg.Message{
			"free":  {{Kind: agentmsg.KindDirect, Text: "stop and commit", By: "the owner"}},
			"bound": {{Kind: agentmsg.KindDirect, Text: "run the tests", By: "dispatcher"}},
		},
	}
	app := fiber.New()
	handlers.New(sessions{"free": {}, "bound": {TaskID: &tid}}, in).RegisterRoutes(app)

	_, out := get(t, app, "/api/v1/agent-messages?session_id=free")
	assert.Equal(t, 1, out.Count, "a session without a task still gets its direct message")
	assert.Contains(t, out.Context, "the owner says: stop and commit")
	assert.Contains(t, out.Context, `reply_to_owner {"session_id":"free"`, "a direct message says how to answer")
	_, out = get(t, app, "/api/v1/agent-messages?session_id=free")
	assert.Zero(t, out.Count, "shown once")

	_, out = get(t, app, "/api/v1/agent-messages?session_id=bound")
	assert.Equal(t, 2, out.Count, "direct and task messages together")
	assert.Contains(t, out.Context, "dispatcher says: run the tests")
	assert.Contains(t, out.Context, "HERO-1: status todo → review")
}

// Task messages alone do not mention reply_to_owner: a task comment is
// answered on the task.
func TestPending_TaskMessagesHaveNoReplyHint(t *testing.T) {
	tid := bson.NewObjectID()
	in := &inbox{msgs: []agentmsg.Message{{TaskKey: "HERO-1", Kind: agentmsg.KindComment, Text: "looks good", By: "the owner"}}}
	app := fiber.New()
	handlers.New(sessions{"bound": {TaskID: &tid}}, in).RegisterRoutes(app)
	_, out := get(t, app, "/api/v1/agent-messages?session_id=bound")
	assert.Equal(t, 1, out.Count)
	assert.NotContains(t, out.Context, "reply_to_owner")
}

// A message pushed through the channel is not handed to the hook again,
// and the channel poll marks the session as having a live channel.
func TestPending_ChannelDeliversOnceAndMarksSession(t *testing.T) {
	in := &inbox{direct: map[string][]agentmsg.Message{
		"s1": {{Kind: agentmsg.KindDirect, Text: "wake up", By: "the owner"}},
	}}
	ss := sessions{"s1": {}}
	app := fiber.New()
	handlers.New(ss, in).RegisterRoutes(app)

	_, out := get(t, app, "/api/v1/agent-messages?session_id=s1&via=channel")
	assert.Equal(t, 1, out.Count)
	assert.Contains(t, out.Context, "the owner says: wake up")
	require.NotNil(t, ss["s1"].ChannelSeenAt, "the poll is the channel heartbeat")

	_, out = get(t, app, "/api/v1/agent-messages?session_id=s1")
	assert.Zero(t, out.Count, "the hook does not get it a second time")
	assert.Equal(t, []string{"channel", "hook"}, in.vias)

	code, _ := get(t, app, "/api/v1/agent-messages?session_id=s1&via=carrier-pigeon")
	assert.NotEqual(t, 200, code, "unknown via is refused")
}

// The channel posts a session's socket answer; it is stored as a reply.
func TestReply_StoresAnswer(t *testing.T) {
	in := &inbox{}
	app := fiber.New(fiber.Config{ErrorHandler: errStatus})
	handlers.New(sessions{}, in).RegisterRoutes(app)
	post := func(body string) int {
		req := httptest.NewRequest(fiber.MethodPost, "/api/v1/agent-messages/reply", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		return resp.StatusCode
	}
	assert.Equal(t, 201, post(`{"session_id":"s1","text":"done"}`))
	require.Len(t, in.replies, 1)
	assert.Equal(t, "done", in.replies[0].Text)
	assert.Equal(t, 404, post(`{"session_id":"unknown","text":"x"}`))
	assert.Equal(t, 422, post(`not json`))
	assert.Len(t, in.replies, 1)
}

// A post that repeats a reply_id gets the same message id back and stores
// nothing new: the relay retries after a lost response.
func TestReply_SameReplyIDIsOneReply(t *testing.T) {
	in := &inbox{}
	app := fiber.New(fiber.Config{ErrorHandler: errStatus})
	handlers.New(sessions{}, in).RegisterRoutes(app)
	post := func() string {
		req := httptest.NewRequest(fiber.MethodPost, "/api/v1/agent-messages/reply", strings.NewReader(`{"session_id":"s1","text":"done","reply_id":"r-1234567890"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.Equal(t, 201, resp.StatusCode)
		var out handlers.ReplyResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
		return out.MessageID
	}
	first := post()
	assert.Equal(t, first, post())
	assert.Len(t, in.replies, 1)
}
