package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
)

// The token of an epic review carries its role and its subtasks to the MCP gate,
// and is dead once the run ends.
func TestReviewerToken_RoleUntilRevoked(t *testing.T) {
	app, svc := newApp(t)
	var seen *model.Token
	app.Post("/mcp", func(c fiber.Ctx) error {
		seen = handlers.TokenFromContext(c.Context())
		return c.SendString("mcp")
	})
	ctx := context.Background()
	plain, _, err := svc.MintRun(ctx, &apitoken.RunTokenInput{TenantID: "u1", RunID: "r1", TaskID: "t1", TaskKey: "DEMO-1", ProjectID: "p1", ReviewKeys: []string{"DEMO-2"}})
	require.NoError(t, err)
	code, _ := call(t, app, http.MethodPost, "/mcp", plain)
	require.Equal(t, http.StatusOK, code)
	require.True(t, seen.IsReviewer())
	require.Equal(t, []string{"DEMO-2"}, seen.ReviewKeys)
	code, _ = call(t, app, http.MethodGet, "/api/v1/tasks", plain)
	require.Equal(t, http.StatusForbidden, code)

	require.NoError(t, svc.RevokeRun(ctx, "u1", "r1"))
	code, _ = call(t, app, http.MethodPost, "/mcp", plain)
	require.Equal(t, http.StatusUnauthorized, code)

	_, _, err = svc.MintRun(ctx, &apitoken.RunTokenInput{TenantID: "u1", RunID: "r2", TaskID: "t1", TaskKey: "DEMO-1", ProjectID: "p1"})
	require.NoError(t, err)
}
