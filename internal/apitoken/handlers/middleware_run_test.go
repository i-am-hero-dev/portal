package handlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/pkg/tenant"
)

func TestRunToken_OnlyMCPAndDeadAfterExpiryOrRevoke(t *testing.T) {
	app, svc := newApp(t)
	app.Post("/mcp", func(c fiber.Ctx) error { return c.SendString("mcp") })
	ctx := context.Background()
	plain, exp, err := svc.MintRun(ctx, &apitoken.RunTokenInput{TenantID: "u1", RunID: "r1", TaskID: "t1", TaskKey: "HERO-1", ProjectID: "p1"})
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(apitoken.RunTokenTTL), exp, time.Minute)

	code, _ := call(t, app, http.MethodGet, "/api/v1/tasks", plain)
	require.Equal(t, http.StatusForbidden, code, "a run token cannot use the REST API")
	code, body := call(t, app, http.MethodPost, "/mcp", plain)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "mcp", body)

	// The runner polls owner messages for its agent with the run token.
	app.Get("/api/v1/agent-messages", func(c fiber.Ctx) error { return c.SendString("msgs") })
	app.Post("/api/v1/agent-messages", func(c fiber.Ctx) error { return c.SendString("w") })
	code, _ = call(t, app, http.MethodGet, "/api/v1/agent-messages", plain)
	require.Equal(t, http.StatusOK, code, "the agent-messages poll is open to the run token")
	code, _ = call(t, app, http.MethodPost, "/api/v1/agent-messages", plain)
	require.Equal(t, http.StatusForbidden, code, "GET only")
	app.Post("/api/v1/agent-messages/reply", func(c fiber.Ctx) error { return c.SendString("r") })
	code, _ = call(t, app, http.MethodPost, "/api/v1/agent-messages/reply", plain)
	require.Equal(t, http.StatusForbidden, code, "a run agent cannot post replies in the owner's sessions")

	// Past expiry it is refused at once, though the document still exists.
	svc.SetTimeFn(func() time.Time { return exp.Add(time.Second) })
	code, _ = call(t, app, http.MethodPost, "/mcp", plain)
	require.Equal(t, http.StatusUnauthorized, code)
	svc.SetTimeFn(time.Now)

	require.NoError(t, svc.RevokeRun(ctx, "u1", "r1"))
	code, _ = call(t, app, http.MethodPost, "/mcp", plain)
	require.Equal(t, http.StatusUnauthorized, code, "revoked when the run ends")
}

// Only the MCP route itself is the run token's door; a path that merely
// starts with /mcp is not (HERO-220).
func TestRunToken_PathPrefixOfMCPIsNotMCP(t *testing.T) {
	app, svc := newApp(t)
	app.Post("/mcpfoo", func(c fiber.Ctx) error { return c.SendString("x") })
	app.Post("/mcp/", func(c fiber.Ctx) error { return c.SendString("slash") })
	plain, _, err := svc.MintRun(context.Background(), &apitoken.RunTokenInput{TenantID: "u1", RunID: "r1", TaskID: "t1", TaskKey: "HERO-1", ProjectID: "p1"})
	require.NoError(t, err)
	code, _ := call(t, app, http.MethodPost, "/mcpfoo", plain)
	require.Equal(t, http.StatusForbidden, code)

	// A read-only API token does not skip the scope check on /mcpfoo either.
	_, readOnly, err := svc.Create(tenant.Set(context.Background(), "u1"), &apitoken.CreateInput{Name: "r", Scopes: []string{"tasks:read"}, ActorType: "agent"})
	require.NoError(t, err)
	code, _ = call(t, app, http.MethodPost, "/mcpfoo", readOnly)
	require.Equal(t, http.StatusForbidden, code)
}
