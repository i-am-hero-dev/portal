package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// A refused token answers 422, so the page keeps the form as it was typed.
func TestCreateForm_ARefusalIsNotSwappedIn(t *testing.T) {
	for _, body := range []string{
		"name=deploy&scopes=tasks:read&scopes=releases:write",
		"name=laptop&scopes=tasks:read&areaMode=only",
		"name=money&role=finance&scopes=tasks:read",
	} {
		app := revokedApp(t)
		req := httptest.NewRequest(http.MethodPost, "/settings/tokens", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode, body)
	}
}

// The ticks of the hidden access list do not count next to a role.
func TestCreateForm_ARoleBringsItsScopes(t *testing.T) {
	app := revokedApp(t)
	req := httptest.NewRequest(http.MethodPost, "/settings/tokens", strings.NewReader("name=manager&role=project_manager&scopes=tasks:read&scopes=tasks:write&actorType=agent"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	html, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode, string(html))
	assert.Contains(t, string(html), `title="the role of this key">Project manager`)
	assert.Contains(t, string(html), ">orchestrator:manage<")
}

// Taking a task over REST needs the right to do tasks, as claim_task does.
func TestToken_ClaimOverREST(t *testing.T) {
	app, svc := newApp(t)
	app.All("/api/v1/*", func(c fiber.Ctx) error { return c.SendString("in") })
	ctx := tenant.Set(context.Background(), "u1")
	for role, want := range map[string][2]int{
		model.KeyExecutor:       {http.StatusOK, http.StatusOK},
		model.KeyProjectManager: {http.StatusForbidden, http.StatusOK},
		model.KeyTechnicalLead:  {http.StatusForbidden, http.StatusForbidden},
	} {
		_, plain, err := svc.Create(ctx, &apitoken.CreateInput{Name: role, Role: role})
		require.NoError(t, err)
		for i, path := range []string{"/api/v1/tasks/1/claim", "/api/v1/tasks/1/comments"} {
			code, _ := call(t, app, http.MethodPost, path, plain)
			assert.Equal(t, want[i], code, role+path)
		}
		code, _ := call(t, app, http.MethodPost, "/api/v1/Tasks/1/Claim/", plain)
		assert.Equal(t, want[0], code, role)
	}
}
