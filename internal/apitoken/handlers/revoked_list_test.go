package handlers_test

import (
	"context"
	"errors"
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
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type noAreas struct{}

func (noAreas) Areas(context.Context) ([]string, error) { return nil, nil }

// revokedApp has two tokens for u1: "live" and the revoked "old ci", plus a
// revoked run token and a revoked "Assistant" token that must never be listed.
func revokedApp(t *testing.T) *fiber.App {
	t.Helper()
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")
	in := func(n string) *apitoken.CreateInput {
		return &apitoken.CreateInput{Name: n, Scopes: []string{"tasks:read"}, ActorType: "user"}
	}
	_, _, err = svc.Create(ctx, in("live"))
	require.NoError(t, err)
	old, _, err := svc.Create(ctx, in("old ci"))
	require.NoError(t, err)
	require.NoError(t, svc.Revoke(ctx, old.ID.Hex()))
	asst, _, err := svc.Create(ctx, in("Assistant"))
	require.NoError(t, err)
	require.NoError(t, svc.Revoke(ctx, asst.ID.Hex()))
	_, _, err = svc.MintRun(ctx, &apitoken.RunTokenInput{TenantID: "u1", RunID: "r1", TaskID: "t", TaskKey: "HERO-1", ProjectID: "p"})
	require.NoError(t, err)
	require.NoError(t, svc.RevokeRun(ctx, "u1", "r1"))

	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		var de *errx.Error
		if errors.As(err, &de) && de.Kind() == errx.KindValidation {
			return c.SendStatus(http.StatusUnprocessableEntity)
		}
		return c.SendStatus(http.StatusInternalServerError)
	}})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "u1"))
		return c.Next()
	})
	handlers.New(svc, noAreas{}, zap.NewNop()).RegisterRoutes(app)
	return app
}

func get(t *testing.T, app *fiber.App, path string) (status int, body string) {
	t.Helper()
	return send(t, app, http.MethodGet, path)
}

func send(t *testing.T, app *fiber.App, method, path string) (status int, body string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(method, path, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func TestTokensPage_HidesRevokedByDefaultAndCountsThem(t *testing.T) {
	app := revokedApp(t)
	code, body := get(t, app, "/settings/tokens")
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "live")
	require.NotContains(t, body, "old ci")
	require.NotContains(t, body, "REVOKED")
	// one revoked token worth showing; the run and assistant ones do not count
	require.Contains(t, body, "revoked (1)")
	require.Contains(t, body, "/settings/tokens?revoked=1")
}

func TestTokensPage_RevokedParamShowsThem(t *testing.T) {
	app := revokedApp(t)
	code, body := get(t, app, "/settings/tokens?revoked=1")
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "live")
	require.Contains(t, body, "old ci")
	require.Contains(t, body, "REVOKED")
	require.Contains(t, body, "hide revoked")
	require.NotContains(t, body, ">Assistant<", "per-turn assistant tokens stay hidden")
	require.NotContains(t, body, "run HERO-1", "run tokens stay hidden")
}

func TestTokensPage_RevokedParamIsValidated(t *testing.T) {
	app := revokedApp(t)
	for _, bad := range []string{"yes", "true", "2", "$ne"} {
		code, _ := get(t, app, "/settings/tokens?revoked="+bad)
		require.Equal(t, http.StatusUnprocessableEntity, code, bad)
	}
	code, _ := get(t, app, "/settings/tokens?revoked=0")
	require.Equal(t, http.StatusOK, code)
}

// Two tabs show the same token: the second revoke gets a fresh list and a
// notice. The JSON API still answers with an error.
func TestTokensPage_RevokingTwiceRefreshesTheList(t *testing.T) {
	svc, err := service.New(testutil.NewMemStore(), zap.NewNop())
	require.NoError(t, err)
	tok, _, err := svc.Create(tenant.Set(context.Background(), "u1"), &apitoken.CreateInput{Name: "backup", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)
	account := "u1"
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), account))
		return c.Next()
	})
	handlers.New(svc, noAreas{}, zap.NewNop()).RegisterRoutes(app)
	path := "/settings/tokens/" + tok.ID.Hex()
	_, page := send(t, app, http.MethodGet, "/settings/tokens")
	require.Contains(t, page, path)

	account = "u2" // another account signed in in this browser meanwhile
	code, page := send(t, app, http.MethodDelete, path)
	require.Equal(t, http.StatusNotFound, code, "the token still works, so nothing may say it is revoked")
	require.NotContains(t, page, "already revoked")

	account = "u1"
	code, page = send(t, app, http.MethodDelete, path)
	require.Equal(t, http.StatusOK, code)
	require.NotContains(t, page, path)
	require.NotContains(t, page, "already revoked")

	code, page = send(t, app, http.MethodDelete, path)
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, page, `tabindex="-1" autofocus>That token was already revoked.`)
	require.NotContains(t, page, path)
	require.NotContains(t, page, "<!--", "notes for developers stay out of the page")

	code, _ = send(t, app, http.MethodDelete, "/api/tokens/"+tok.ID.Hex())
	require.Equal(t, http.StatusNotFound, code)
}
