package view_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const (
	alice = "alice" // owns every task here
	bob   = "bob"   // another tenant
)

func as(user string) context.Context {
	return actor.Set(tenant.Set(context.Background(), user), actor.Actor{ID: user, Type: actor.TypeUser})
}

// newApp answers as the user named in the request, with the status of the error.
func newApp() *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(as(c.Get("X-Test-User")))
		return c.Next()
	})
	return app
}

// ask makes the request "METHOD /path" with a form.
func ask(t *testing.T, app *fiber.App, user, route, body string) (code int, page string) {
	t.Helper()
	method, path, _ := strings.Cut(route, " ")
	var req *http.Request
	if method == http.MethodDelete { // htmx puts the values of a DELETE into the address
		req = httptest.NewRequest(method, path+"?"+body, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("X-Test-User", user)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

func form(kv ...string) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v.Encode()
}
