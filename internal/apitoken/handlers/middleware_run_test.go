package handlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/actor"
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

// In a shared tenant the agent of a run acts for the person who started it.
func TestRunToken_ActsForTheRunsOwner(t *testing.T) {
	app, svc := newApp(t)
	app.Post("/mcp", func(c fiber.Ctx) error { return c.SendString(actor.Owner(c.Context())) })
	plain, _, err := svc.MintRun(context.Background(), &apitoken.RunTokenInput{TenantID: "team", UserID: "alice", RunID: "r1", TaskID: "t1", TaskKey: "DEMO-1", ProjectID: "p1"})
	require.NoError(t, err)
	code, who := call(t, app, http.MethodPost, "/mcp", plain)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "alice", who)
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

// The token of an orchestrator run names its project and no task, and is a run
// token everywhere else: /mcp only, and it dies with the run.
func TestOrchestratorToken_IsARunToken(t *testing.T) {
	app, svc := newApp(t)
	var got *model.Token
	app.Post("/mcp", func(c fiber.Ctx) error {
		got = handlers.TokenFromContext(c.Context())
		return c.SendString("mcp")
	})
	in := &apitoken.OrchestratorTokenInput{TenantID: "u1", UserID: "alice", RunID: "r1", ProjectID: "p1", ProjectKey: "DEMO"}
	plain, _, err := svc.MintOrchestrator(context.Background(), in)
	require.NoError(t, err)
	code, _ := call(t, app, http.MethodPost, "/mcp", plain)
	require.Equal(t, http.StatusOK, code)
	require.True(t, got.IsOrchestrator())
	require.Equal(t, "DEMO", got.ProjectKey)
	require.Empty(t, got.TaskKey)
	require.True(t, got.HasScope(model.ScopeReleasesWrite))
	code, _ = call(t, app, http.MethodPost, "/api/v1/deploys", plain)
	require.Equal(t, http.StatusForbidden, code, "a deploy marker is a rollout's")

	require.NoError(t, svc.RevokeRun(context.Background(), "u1", "r1"))
	code, _ = call(t, app, http.MethodPost, "/mcp", plain)
	require.Equal(t, http.StatusUnauthorized, code)

	in.ProjectKey = ""
	_, _, err = svc.MintOrchestrator(context.Background(), in)
	require.Error(t, err)
}
