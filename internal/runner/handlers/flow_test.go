package handlers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/testutil"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type env struct {
	app   *fiber.App
	store *testutil.MemStore
	svc   *service.Service
}

// newEnv serves the handler with a fake session: X-Test-User sets the tenant
// on the protected routes, the way the session middleware does.
//
// setup runs before the routes are registered (e.g. h.SetRuns).
func newEnv(t *testing.T, setup ...func(*handlers.Handler)) *env {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	store := &testutil.MemStore{}
	svc, err := service.New(service.Config{
		Storage: store, Pairings: storage.NewPairingStore(rdb), Limiter: devicelogin.NewLimiter(rdb), Log: zap.NewNop(),
	})
	require.NoError(t, err)
	h := handlers.New(svc, "https://hub.example.com/", zap.NewNop())
	for _, f := range setup {
		f(h)
	}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		code := errx.HTTPStatus(err)
		if fe, ok := err.(*fiber.Error); ok {
			code = fe.Code
		}
		return c.Status(code).SendString(err.Error())
	}})
	if accessLog != nil {
		app.Use(accessLog)
	}
	h.RegisterPublicRoutes(app)
	protected := app.Group("", func(c fiber.Ctx) error {
		// Fiber reuses the memory of a header after the request, and the store
		// in memory keeps these names. A real session decodes its own copy.
		u := strings.Clone(c.Get("X-Test-User"))
		if u == "" {
			return c.SendStatus(http.StatusUnauthorized)
		}
		ctx := tenant.Set(c.Context(), u)
		// An API token has a tenant but no person behind it.
		if c.Get("X-Test-Token") == "" {
			who := u
			if p := c.Get("X-Test-Person"); p != "" { // another member of u's tenant
				who = strings.Clone(p)
			}
			ctx = actor.WithPerson(ctx, who)
		}
		if c.Get("X-Test-Areas") != "" {
			ctx = areascope.With(ctx, &areascope.Scope{})
		}
		c.SetContext(ctx)
		return c.Next()
	})
	h.RegisterProtectedRoutes(protected)
	return &env{app: app, store: store, svc: svc}
}

func (e *env) do(t *testing.T, req *http.Request) (status int, body string) {
	t.Helper()
	resp, err := e.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(raw)
}

func jsonReq(path, body, token string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func formReq(method, path string, v url.Values, user string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Test-User", user)
	return r
}

// pageReq is a button of iamhero's own page, sent by the browser.
func pageReq(path string, v url.Values, user string) *http.Request {
	r := formReq(http.MethodPost, path, v, user)
	r.Header.Set("HX-Request", "true")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return r
}

// pair starts a pairing and returns the response.
func (e *env) pair(t *testing.T) proto.PairResponse {
	t.Helper()
	code, body := e.do(t, jsonReq(proto.PathPair, `{"name":"macbook","host":"MacBook.local"}`, ""))
	require.Equal(t, http.StatusCreated, code, body)
	var p proto.PairResponse
	require.NoError(t, json.Unmarshal([]byte(body), &p))
	require.Regexp(t, `^[A-Z2-9]{4}-[A-Z2-9]{4}$`, p.Code)
	require.Equal(t, "https://hub.example.com/settings/runners", p.URL, "the link carries no code: the owner types it")
	return p
}

func (e *env) poll(t *testing.T, secret string) (int, proto.PollResponse) {
	t.Helper()
	code, body := e.do(t, jsonReq(proto.PathPairPoll, `{"secret":"`+secret+`"}`, ""))
	var out proto.PollResponse
	if code == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &out))
	}
	return code, out
}

func (e *env) decide(t *testing.T, code string, approve bool) string {
	t.Helper()
	return e.decideAs(t, "owner", code, approve)
}

func (e *env) decideAs(t *testing.T, user, code string, approve bool) string {
	t.Helper()
	status, body := e.do(t, formReq(http.MethodPost, "/settings/runners/decide", url.Values{"code": {code}, "approve": {map[bool]string{true: "true", false: "false"}[approve]}}, user))
	require.Equal(t, http.StatusOK, status)
	return body
}

func ctxFor(user string) context.Context { return tenant.Set(context.Background(), user) }

// pairAs pairs a machine for user and returns its runner token.
func (e *env) pairAs(t *testing.T, user string) string {
	t.Helper()
	p := e.pair(t)
	e.decideAs(t, user, p.Code, true)
	code, got := e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, code)
	require.NotEmpty(t, got.Token)
	return got.Token
}
