package access_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/access"
	"iamhero.dev/internal/apitoken"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/audit"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/devicelogin"
	hookpairsvc "iamhero.dev/internal/hookpair/service"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertest "iamhero.dev/internal/runner/testutil"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const owner = "owner-1"

type fakeSessions struct{ rows []*usersession.Session }

func (f *fakeSessions) List(context.Context) ([]*usersession.Session, error) { return f.rows, nil }

// fakeTokens lists a fixed set and counts the calls, so a test can see that a
// limited sign-in never reads tokens.
type fakeTokens struct {
	list  []*tokenmodel.Token
	calls int
}

func (f *fakeTokens) List(context.Context) ([]*tokenmodel.Token, error) {
	f.calls++
	return f.list, nil
}

// minter hands out a token for an approved computer pairing.
type minter struct{ made []apitoken.CreateInput }

func (m *minter) Create(_ context.Context, in *apitoken.CreateInput) (*tokenmodel.Token, string, error) {
	m.made = append(m.made, *in)
	return &tokenmodel.Token{ID: bson.NewObjectID(), Name: in.Name}, "ihr_testtoken", nil
}

type fakeUsers struct{}

func (fakeUsers) GetCurrentUser(context.Context, string) (*model.User, error) {
	return &model.User{Email: "owner@example.com"}, nil
}

type fakeAreas struct{}

func (fakeAreas) Areas(context.Context) ([]string, error) { return []string{"Home", "Work"}, nil }

type noSessions struct{}

func (noSessions) Begin(fiber.Ctx, usersession.BeginInput) error { return nil }

// env is the Access page on the real browser, hook-login and runner pairing
// services over one miniredis, with fake lists.
type env struct {
	app      *fiber.App
	sessions *fakeSessions
	tokens   *fakeTokens
	minter   *minter
	device   *devicelogin.Service
	hook     *hookpairsvc.Service
	runner   *runnersvc.Service
	rdb      *redis.Client
}

func newEnv(t *testing.T) *env {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	e := &env{sessions: &fakeSessions{}, tokens: &fakeTokens{}, minter: &minter{}, rdb: rdb}

	e.device = devicelogin.New(devicelogin.NewStore(rdb), devicelogin.NewLimiter(rdb), audit.NewNoOpService())
	devHandler, err := devicelogin.NewHandler(devicelogin.HandlerConfig{
		Service: e.device, Users: fakeUsers{}, Areas: fakeAreas{}, Sessions: noSessions{}, Log: zap.NewNop(), BaseURL: "https://app.example.com",
	})
	require.NoError(t, err)
	e.hook, err = hookpairsvc.New(hookpairsvc.Config{Pairings: runnerstore.NewNamedPairingStore(rdb, "hookpair"), Limiter: devicelogin.NewLimiter(rdb), Tokens: e.minter, Log: zap.NewNop()})
	require.NoError(t, err)
	e.runner, err = runnersvc.New(runnersvc.Config{Storage: &runnertest.MemStore{}, Pairings: runnerstore.NewPairingStore(rdb), Limiter: devicelogin.NewLimiter(rdb), Log: zap.NewNop()})
	require.NoError(t, err)

	h, err := access.New(access.Config{Sessions: e.sessions, Tokens: e.tokens, Browsers: devHandler, Computers: e.hook, Runners: e.runner, Limiter: devicelogin.NewLimiter(rdb)})
	require.NoError(t, err)

	e.app = fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		code := errx.HTTPStatus(err)
		if fe, ok := err.(*fiber.Error); ok {
			code = fe.Code
		}
		return c.Status(code).SendString(err.Error())
	}})
	sh, _ := session.NewWithStore()
	e.app.Use(sh)
	e.app.Use(func(c fiber.Ctx) error {
		if u := c.Get("X-Test-User"); u != "" {
			c.SetContext(tenant.Set(c.Context(), u))
			if p := c.Get("X-Test-Person"); p != "" {
				c.SetContext(actor.WithPerson(c.Context(), p))
			}
			if a := c.Get("X-Test-Areas"); a != "" {
				c.SetContext(areascope.With(c.Context(), &areascope.Scope{Areas: strings.Split(a, ",")}))
				c.SetContext(usersession.WithInfo(c.Context(), &usersession.Info{RowID: "mine"}))
			}
			session.FromContext(c).Set(authmw.SessionKeyUserID, u)
		}
		return c.Next()
	})
	h.RegisterRoutes(e.app.Group("", authmw.RequireAuth()))
	return e
}

// reply is a response with its body read and closed.
type reply struct {
	status int
	body   string
	header http.Header
}

func (e *env) do(t *testing.T, req *http.Request) reply {
	t.Helper()
	resp, err := e.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return reply{status: resp.StatusCode, body: string(raw), header: resp.Header}
}

// get is a signed-in GET; limited adds an area limit.
func (e *env) get(t *testing.T, path string, limited bool) reply {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	req.Header.Set("X-Test-User", owner)
	if limited {
		req.Header.Set("X-Test-Areas", "Work")
	}
	return e.do(t, req)
}

func (e *env) code(t *testing.T, typed string, limited bool) reply {
	t.Helper()
	return e.get(t, "/settings/access/code?code="+url.QueryEscape(typed), limited)
}

func (e *env) decide(t *testing.T, kind, code string, approve bool, limited bool) reply {
	t.Helper()
	form := url.Values{"kind": {kind}, "code": {code}, "approve": {map[bool]string{true: "true", false: "false"}[approve]}}
	req := httptest.NewRequest(http.MethodPost, "/settings/access/decide", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Test-User", owner)
	if limited {
		req.Header.Set("X-Test-Areas", "Work")
	}
	return e.do(t, req)
}

// session is one stored browser sign-in.
func session1(id, label string) *usersession.Session {
	now := utc.Now()
	return &usersession.Session{ID: id, Label: label, IP: "10.0.0.1", Method: "google", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.AddDate(0, 0, 1)}
}

func token(name, prefix, purpose string) *tokenmodel.Token {
	return &tokenmodel.Token{ID: bson.NewObjectID(), Name: name, Prefix: prefix, Purpose: purpose, CreatedAt: utc.Now()}
}
