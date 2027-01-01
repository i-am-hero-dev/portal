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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/hookpair/handlers"
	"iamhero.dev/internal/hookpair/proto"
	"iamhero.dev/internal/hookpair/service"
	rmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// minter records the tokens it hands out and the tenant they were made for.
type minter struct {
	made    []apitoken.CreateInput
	tenants []string
	// stored are the tokens List shows; revoked ones are dropped.
	stored []*model.Token
}

func (m *minter) Create(ctx context.Context, in *apitoken.CreateInput) (*model.Token, string, error) {
	m.made = append(m.made, *in)
	m.tenants = append(m.tenants, tenant.Get(ctx))
	t := &model.Token{ID: bson.NewObjectID(), Name: in.Name, Prefix: "ihr_abcd", Purpose: in.Purpose, CreatedAt: utc.Now()}
	m.stored = append(m.stored, t)
	return t, "ihr_testtoken", nil
}

func (m *minter) List(context.Context) ([]*model.Token, error) { return m.stored, nil }

func (m *minter) Revoke(_ context.Context, id string) error {
	for i, t := range m.stored {
		if t.ID.Hex() == id {
			m.stored = append(m.stored[:i], m.stored[i+1:]...)
			return nil
		}
	}
	return errx.NotFound("token not found")
}

type env struct {
	app *fiber.App
	tok *minter
	rdb *redis.Client
	svc *service.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	tok := &minter{}
	svc, err := service.New(service.Config{
		Pairings: storage.NewNamedPairingStore(rdb, "hookpair"), Limiter: devicelogin.NewLimiter(rdb), Tokens: tok, Log: zap.NewNop(),
	})
	require.NoError(t, err)
	h := handlers.New(svc, tok, "https://hub.example.com/")
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		code := errx.HTTPStatus(err)
		if fe, ok := err.(*fiber.Error); ok {
			code = fe.Code
		}
		return c.Status(code).SendString(err.Error())
	}})
	h.RegisterPublicRoutes(app)
	protected := app.Group("", func(c fiber.Ctx) error {
		u := c.Get("X-Test-User")
		if u == "" {
			return c.SendStatus(http.StatusUnauthorized)
		}
		c.SetContext(tenant.Set(c.Context(), u))
		return c.Next()
	})
	h.RegisterProtectedRoutes(protected)
	return &env{app: app, tok: tok, rdb: rdb, svc: svc}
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

func post(path, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func owner(method, path string, form url.Values) *http.Request {
	var r *http.Request
	if form != nil {
		r = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, path, http.NoBody)
	}
	r.Header.Set("X-Test-User", "owner")
	return r
}

func (e *env) start(t *testing.T) proto.StartResponse {
	t.Helper()
	status, body := e.do(t, post(proto.PathStart, `{"name":"hook @ MacBook","host":"MacBook.local"}`))
	require.Equal(t, http.StatusCreated, status, body)
	var out proto.StartResponse
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	return out
}

func (e *env) poll(t *testing.T, secret string) (int, proto.PollResponse) {
	t.Helper()
	status, body := e.do(t, post(proto.PathPoll, `{"secret":"`+secret+`"}`))
	var out proto.PollResponse
	if status == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &out))
	}
	return status, out
}

// The whole login: the machine gets a code, the owner approves it, the
// machine collects a token exactly once, minted for the approving tenant.
func TestLogin_ApprovedTokenIsHandedOutOnce(t *testing.T) {
	e := newEnv(t)
	p := e.start(t)
	assert.Regexp(t, `^[A-Z0-9]{4}-[A-Z0-9]{4}$`, p.Code)
	assert.Equal(t, "https://hub.example.com/settings/hook-login", p.URL, "the approval page, no code in the link")

	status, got := e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, proto.StatePending, got.State)
	assert.Empty(t, got.Token)

	// The owner types the code (lower case, with a space) and sees the machine.
	status, body := e.do(t, owner(http.MethodGet, "/settings/hook-login/code?code="+url.QueryEscape(strings.ToLower(p.Code[:4])+" "+p.Code[5:]), nil))
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Give this computer a hook token?")
	assert.Contains(t, body, "hook @ MacBook")

	status, body = e.do(t, owner(http.MethodPost, "/settings/hook-login/decide", url.Values{"code": {p.Code}, "approve": {"true"}}))
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Approved")

	status, got = e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, proto.StateApproved, got.State)
	assert.Equal(t, "ihr_testtoken", got.Token)

	status, _ = e.poll(t, p.Secret)
	assert.Equal(t, http.StatusGone, status, "the token is collected once")

	require.Len(t, e.tok.made, 1)
	assert.Equal(t, "hook @ MacBook", e.tok.made[0].Name)
	assert.Equal(t, "agent", e.tok.made[0].ActorType)
	assert.Equal(t, []string{model.ScopeTasksRead, model.ScopeTasksWrite}, e.tok.made[0].Scopes)
	assert.Equal(t, []string{"owner"}, e.tok.tenants)
	assert.Equal(t, apitoken.PurposeComputer, e.tok.made[0].Purpose, "the Computers page recognises the token by this")
}

func TestLogin_DeniedMintsNothing(t *testing.T) {
	e := newEnv(t)
	p := e.start(t)
	status, body := e.do(t, owner(http.MethodPost, "/settings/hook-login/decide", url.Values{"code": {p.Code}, "approve": {"false"}}))
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Denied")

	status, got := e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, proto.StateDenied, got.State)
	assert.Empty(t, e.tok.made)

	// A second decision on the same code is refused.
	_, body = e.do(t, owner(http.MethodPost, "/settings/hook-login/decide", url.Values{"code": {p.Code}, "approve": {"true"}}))
	assert.Contains(t, body, "already approved or denied")
}

// Approving needs a signed-in owner, and an unknown code or secret is not
// a way to learn anything.
func TestLogin_NeedsOwnerAndKnownCode(t *testing.T) {
	e := newEnv(t)
	p := e.start(t)
	req := httptest.NewRequest(http.MethodPost, "/settings/hook-login/decide", strings.NewReader("code="+p.Code+"&approve=true"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, _ := e.do(t, req)
	assert.Equal(t, http.StatusUnauthorized, status, "no session: no approval")
	status, got := e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, proto.StatePending, got.State)

	_, body := e.do(t, owner(http.MethodGet, "/settings/hook-login/code?code=ZZZZ-ZZZZ", nil))
	assert.Contains(t, body, "No machine is waiting with this code")
	status, _ = e.poll(t, "not-a-secret")
	assert.Equal(t, http.StatusGone, status)
}

// A runner pairing code is not a hook login code: the two live in separate
// Redis namespaces, so one page can never approve the other kind.
func TestLogin_RunnerCodeIsNotAHookCode(t *testing.T) {
	e := newEnv(t)
	runnerStore := storage.NewPairingStore(e.rdb)
	ok, err := runnerStore.Create(context.Background(), &rmodel.Pairing{Code: "RUNR2345", SecretHash: "h", Name: "mac", State: rmodel.PairPending})
	require.NoError(t, err)
	require.True(t, ok)
	_, body := e.do(t, owner(http.MethodGet, "/settings/hook-login/code?code=RUNR2345", nil))
	assert.Contains(t, body, "No machine is waiting with this code")
}

func TestLogin_RejectsBadStart(t *testing.T) {
	e := newEnv(t)
	status, _ := e.do(t, post(proto.PathStart, `{"name":"   ","host":"h"}`))
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	status, _ = e.do(t, post(proto.PathStart, `not json`))
	assert.Equal(t, http.StatusBadRequest, status)
}

// The machine name and host come from an unauthenticated request: the
// approval page must show them as text.
func TestLogin_PageEscapesMachineText(t *testing.T) {
	e := newEnv(t)
	const img = `<img src=x onerror=alert(1)>`
	status, body := e.do(t, post(proto.PathStart, `{"name":"`+strings.ReplaceAll(img, `"`, `\"`)+`","host":"<script>alert(1)</script>"}`))
	require.Equal(t, http.StatusCreated, status, body)
	var p proto.StartResponse
	require.NoError(t, json.Unmarshal([]byte(body), &p))
	_, html := e.do(t, owner(http.MethodGet, "/settings/hook-login/code?code="+p.Code, nil))
	assert.Contains(t, html, "Give this computer a hook token?")
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>alert")
	assert.Contains(t, html, "&lt;img src=x")
}

func TestLogin_PageRendersCodeForm(t *testing.T) {
	e := newEnv(t)
	status, body := e.do(t, owner(http.MethodGet, "/settings/hook-login", nil))
	require.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "Connect a computer")
	assert.Contains(t, body, `name="code"`)
	assert.Contains(t, body, "Continue")
	assert.Contains(t, body, "help-connect")
}
