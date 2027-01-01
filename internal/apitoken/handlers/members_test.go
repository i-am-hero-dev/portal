package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/service"
	"iamhero.dev/internal/apitoken/testutil"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type aliceOwns struct{}

func (aliceOwns) OwnerOf(context.Context, string) (string, error) { return "alice", nil }

// The page gives the tenant's owner a revoke button for a member's key, and
// neither the key's name nor its prefix.
func TestTokensPage_OwnerRevokesAMembersKey(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	svc.SetTenantOwners(aliceOwns{})
	open := "team" // the tenant open in the browser; alice owns every one
	as := func(ctx context.Context, who string) context.Context {
		return actor.WithPerson(tenant.Set(ctx, open), who)
	}
	tok, _, err := svc.Create(as(context.Background(), "bob"), &apitoken.CreateInput{Name: "bobs-laptop", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(as(c.Context(), c.Get("X-Test-Person")))
		return c.Next()
	})
	h := handlers.New(svc, noAreas{}, zap.NewNop())
	h.SetMembers(svc, func(context.Context) (map[string]string, error) { return map[string]string{"bob": "Bob B."}, nil })
	h.RegisterRoutes(app)
	do := func(method, path, who string) (int, string) {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Test-Person", who)
		resp, rerr := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, rerr)
		body, rerr := io.ReadAll(resp.Body)
		require.NoError(t, rerr)
		require.NoError(t, resp.Body.Close())
		return resp.StatusCode, string(body)
	}
	path := "/settings/tokens/members/" + tok.ID.Hex()

	_, page := do(http.MethodGet, "/settings/tokens", "alice")
	require.Contains(t, page, path)
	require.Contains(t, page, "Bob B.")
	require.Contains(t, page, "Revoke key "+tok.KeyID()+" of Bob B.? The agent or script")
	require.Contains(t, page, `data-dialog-open="help-member-keys"`)
	require.Contains(t, page, `<dialog id="help-member-keys"`)
	require.NotContains(t, page, "bobs-laptop")
	require.NotContains(t, page, tok.Prefix)
	_, page = do(http.MethodGet, "/settings/tokens", "carol")
	require.NotContains(t, page, tok.KeyID())
	require.NotContains(t, page, `<h2 id="member-keys-h"`)

	code, _ := do(http.MethodDelete, path, "carol")
	require.Equal(t, http.StatusNotFound, code)
	open = "club" // switched in another tab, this one still shows the team
	code, page = do(http.MethodDelete, path, "alice")
	require.Equal(t, http.StatusNotFound, code, "the key still works, so nothing may say it is revoked")
	require.NotContains(t, page, "already revoked")
	open = "team"
	code, page = do(http.MethodDelete, path, "alice")
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, page, "The member&#39;s key is revoked.")
	require.NotContains(t, page, path)

	code, page = do(http.MethodDelete, path, "alice")
	require.Equal(t, http.StatusOK, code, "revoked in another tab: a fresh list, not an error")
	require.Contains(t, page, "That key was already revoked.")
	require.NotContains(t, page, path)
	code, _ = do(http.MethodDelete, path, "carol")
	require.Equal(t, http.StatusNotFound, code)
}
