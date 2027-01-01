package handlers_test

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/handlers"
	apitokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// runSessions fakes the run storage: run id -> the agent session it reported.
type runSessions map[string]string

func (r runSessions) RunSessionID(_ context.Context, _, runID string) (string, error) {
	return r[runID], nil
}

// A run token reads its own agent's messages and nothing else: the poll acks
// what it returns, so another session's messages must stay in the queue.
func TestPending_RunTokenOnlyItsOwnSession(t *testing.T) {
	in := &inbox{direct: map[string][]agentmsg.Message{
		"agent-1": {{Kind: agentmsg.KindDirect, Text: "for the run", By: "the owner"}},
		"other":   {{Kind: agentmsg.KindDirect, Text: "for someone else", By: "the owner"}},
	}}
	tok := &tokenmodel.Token{ID: bson.NewObjectID(), TenantID: "u1", RunID: "r1"}
	app := fiber.New(fiber.Config{ErrorHandler: errStatus})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(apitokenhandlers.WithToken(c.Context(), tok))
		return c.Next()
	})
	handlers.New(sessions{"agent-1": {}, "other": {}}, in).WithRuns(runSessions{"r1": "agent-1"}).RegisterRoutes(app)

	code, _ := get(t, app, "/api/v1/agent-messages?session_id=other&via=channel")
	assert.Equal(t, fiber.StatusForbidden, code)
	require.Len(t, in.direct["other"], 1, "a refused poll acks nothing")

	code, out := get(t, app, "/api/v1/agent-messages?session_id=agent-1&via=channel")
	require.Equal(t, fiber.StatusOK, code)
	assert.Equal(t, 1, out.Count)
	assert.Contains(t, out.Context, "for the run")
}

// Without the run lookup wired, a run token is refused outright.
func TestPending_RunTokenWithoutLookupRefused(t *testing.T) {
	tok := &tokenmodel.Token{ID: bson.NewObjectID(), TenantID: "u1", RunID: "r1"}
	app := fiber.New(fiber.Config{ErrorHandler: errStatus})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(apitokenhandlers.WithToken(c.Context(), tok))
		return c.Next()
	})
	handlers.New(sessions{"agent-1": {}}, &inbox{}).RegisterRoutes(app)
	code, _ := get(t, app, "/api/v1/agent-messages?session_id=agent-1&via=channel")
	assert.Equal(t, fiber.StatusForbidden, code)
}

// errStatus answers with the status errx maps the error to, as the hub does.
func errStatus(c fiber.Ctx, err error) error {
	return c.SendStatus(errx.HTTPStatus(err))
}
