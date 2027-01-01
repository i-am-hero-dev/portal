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

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/handlers"
	"iamhero.dev/internal/agentmsg/service"
	apitokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/dockertool"
)

// runner fakes the lease side of the inbox: one message for session "a".
type runner struct {
	leased, settled int
	machine         string
	msgs            []agentmsg.Message // when set, leased instead of the default "hi"
}

func (r *runner) LeaseForSessions(_ context.Context, _, machine string, _ []string, _ time.Duration) ([]service.Leased, error) {
	r.leased++
	r.machine = machine
	if r.msgs != nil {
		out := make([]service.Leased, len(r.msgs))
		for i := range r.msgs {
			out[i] = service.Leased{SessionID: "a", Message: r.msgs[i]}
		}
		return out, nil
	}
	return []service.Leased{{SessionID: "a", Message: agentmsg.Message{
		ID: bson.NewObjectID(), Kind: agentmsg.KindDirect, Text: "hi", By: "the owner",
	}}}, nil
}

func (r *runner) Settle(_ context.Context, _ string, ids, _ []string) ([]service.SettleResult, error) {
	r.settled++
	return []service.SettleResult{{ID: ids[0], OK: true}}, nil
}

func (r *runner) MarkSeen(_ context.Context, _ string, ids []string) (int, error) {
	return len(ids), nil
}

func leaseApp(tok *tokenmodel.Token, ss sessions, r *runner) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: errStatus})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(apitokenhandlers.WithToken(c.Context(), tok))
		return c.Next()
	})
	handlers.New(ss, &inbox{}).WithRunner(r).RegisterRoutes(app)
	return app
}

func post(t *testing.T, app *fiber.App, path, body string) (code int, respBody string) {
	t.Helper()
	req := httptest.NewRequest(fiber.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

// The runner gets each message with its session and the line to show; the
// poll is the session's channel heartbeat.
func TestLease_ReturnsMessagesAndTouchesChannel(t *testing.T) {
	ss := sessions{"a": &eventmodel.Session{}}
	r := &runner{}
	app := leaseApp(&tokenmodel.Token{ID: bson.NewObjectID(), TenantID: "u1"}, ss, r)

	code, body := post(t, app, "/api/v1/agent-messages/lease", `{"runner_id":"r1","session_ids":["a","unknown"]}`)
	require.Equal(t, fiber.StatusOK, code)
	var out handlers.LeaseResponse
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	require.Len(t, out.Messages, 1)
	assert.Equal(t, "a", out.Messages[0].SessionID)
	assert.Equal(t, "the owner says: hi", out.Messages[0].Text)
	assert.NotNil(t, ss["a"].ChannelSeenAt)
	assert.NotContains(t, ss, "unknown", "an unknown session gets no row")

	code, _ = post(t, app, "/api/v1/agent-messages/settle", `{"runner_id":"r1","results":[{"id":"`+out.Messages[0].ID+`","outcome":"delivered"}]}`)
	assert.Equal(t, fiber.StatusOK, code)
}

// An auto run's token cannot lease or settle: it would drain the owner's
// messages for other sessions.
func TestLease_RunTokenRefused(t *testing.T) {
	r := &runner{}
	app := leaseApp(&tokenmodel.Token{ID: bson.NewObjectID(), TenantID: "u1", RunID: "run1"}, sessions{}, r)
	code, _ := post(t, app, "/api/v1/agent-messages/lease", `{"runner_id":"r1","session_ids":["a"]}`)
	assert.Equal(t, fiber.StatusForbidden, code)
	code, _ = post(t, app, "/api/v1/agent-messages/settle", `{"runner_id":"r1","results":[]}`)
	assert.Equal(t, fiber.StatusForbidden, code)
	assert.Zero(t, r.leased+r.settled)
}

// The runner's X-Machine label reaches the lease, so the hub can leave
// out sessions that run on another machine.
func TestLease_PassesTheMachineLabel(t *testing.T) {
	r := &runner{}
	app := leaseApp(&tokenmodel.Token{ID: bson.NewObjectID(), TenantID: "u1"}, sessions{"a": &eventmodel.Session{}}, r)
	req := httptest.NewRequest(fiber.MethodPost, "/api/v1/agent-messages/lease", strings.NewReader(`{"runner_id":"r1","session_ids":["a"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Machine", " laptop ")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, "laptop", r.machine)
}

// "!steer " in front of a direct message becomes the steer flag and the
// text goes out without it, in the formatted line, for an owner message and
// for a session-to-session one. Other kinds and plain texts never steer.
func TestLease_SteerFlagFromStoredText(t *testing.T) {
	r := &runner{msgs: []agentmsg.Message{
		{ID: bson.NewObjectID(), Kind: agentmsg.KindDirect, By: "the owner", Text: "!steer stop now"},
		// As SendFromSession stores it: header in front, steer kept apart.
		{ID: bson.NewObjectID(), Kind: agentmsg.KindDirect, By: "session pi-x", FromSession: "pi-x", Steer: true, Text: "[from session pi-x on laptop; …]\nlook here"},
		{ID: bson.NewObjectID(), Kind: agentmsg.KindDirect, By: "the owner", Text: "later"},
		{ID: bson.NewObjectID(), Kind: agentmsg.KindComment, By: "bob", TaskKey: "HERO-1", Text: "!steer nope"},
	}}
	app := leaseApp(&tokenmodel.Token{ID: bson.NewObjectID(), TenantID: "u1"}, sessions{"a": &eventmodel.Session{}}, r)

	code, body := post(t, app, "/api/v1/agent-messages/lease", `{"runner_id":"r1","session_ids":["a"]}`)
	require.Equal(t, fiber.StatusOK, code)
	var out handlers.LeaseResponse
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	require.Len(t, out.Messages, 4)
	assert.True(t, out.Messages[0].Steer)
	assert.Equal(t, "the owner says: stop now", out.Messages[0].Text)
	assert.True(t, out.Messages[1].Steer)
	assert.Equal(t, "session pi-x says: [from session pi-x on laptop; …]\nlook here", out.Messages[1].Text)
	assert.Equal(t, "pi-x", out.Messages[1].FromSession, "the sender is kept")
	assert.False(t, out.Messages[2].Steer)
	assert.Equal(t, "the owner says: later", out.Messages[2].Text)
	assert.False(t, out.Messages[3].Steer)
	assert.Contains(t, out.Messages[3].Text, "!steer nope")
}
