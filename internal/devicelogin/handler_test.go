package devicelogin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

var ownerID = bson.NewObjectID()

type fakeUsers struct{}

func (fakeUsers) GetCurrentUser(_ context.Context, id string) (*model.User, error) {
	if id != ownerID.Hex() {
		return nil, errx.NotFound("user not found")
	}
	return &model.User{ID: ownerID, Email: "owner@example.com", DisplayName: "Owner"}, nil
}

type fakeAreas struct{}

func (fakeAreas) Areas(context.Context) ([]string, error) { return []string{"Home", "Work"}, nil }

// recordingStarter remembers what Begin was asked to do instead of touching sessions.
type recordingStarter struct{ got []usersession.BeginInput }

func (r *recordingStarter) Begin(_ fiber.Ctx, in usersession.BeginInput) error {
	r.got = append(r.got, in)
	return nil
}

type testEnv struct {
	app     *fiber.App
	svc     *Service
	starter *recordingStarter
}

// newEnv builds the flow's routes. A request is "signed in" when it has the
// X-Test-User header (the session middleware is not under test here), and
// area-limited when it also has X-Test-Areas.
func newEnv(t *testing.T) *testEnv {
	t.Helper()
	svc, _ := newTestService(t)
	starter := &recordingStarter{}
	h, err := NewHandler(HandlerConfig{
		Service: svc, Users: fakeUsers{}, Areas: fakeAreas{}, Sessions: starter,
		Log: zap.NewNop(), BaseURL: "https://app.example.com",
	})
	require.NoError(t, err)

	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		code := errx.HTTPStatus(err)
		if fe, ok := err.(*fiber.Error); ok {
			code = fe.Code
		}
		return c.Status(code).SendString(err.Error())
	}})
	sessionHandler, _ := session.NewWithStore()
	app.Use(sessionHandler)
	app.Use(func(c fiber.Ctx) error {
		if u := c.Get("X-Test-User"); u != "" {
			c.SetContext(tenant.Set(c.Context(), u))
			if a := c.Get("X-Test-Areas"); a != "" {
				c.SetContext(areascope.With(c.Context(), &areascope.Scope{Areas: strings.Split(a, ",")}))
			}
			session.FromContext(c).Set(authmw.SessionKeyUserID, u)
		}
		return c.Next()
	})
	h.RegisterPublicRoutes(app)
	protected := app.Group("", authmw.RequireAuth())
	h.RegisterProtectedRoutes(protected)
	return &testEnv{app: app, svc: svc, starter: starter}
}

// reply is what the tests need of a response (the body is already read and closed).
type reply struct {
	header  http.Header
	cookies []*http.Cookie
}

func (e *testEnv) do(t *testing.T, req *http.Request) (code int, body string, r reply) {
	t.Helper()
	resp, err := e.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(raw), reply{header: resp.Header, cookies: resp.Cookies()}
}

func (e *testEnv) startBrowser(t *testing.T, ua string) (cookie *http.Cookie, lookup string) { //nolint:unparam // lookup is used by most tests
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/auth/device/start", nil)
	req.Header.Set("User-Agent", ua)
	code, _, resp := e.do(t, req)
	require.Equal(t, http.StatusSeeOther, code)
	require.Equal(t, "/auth/device/wait", resp.header.Get("Location"))
	for _, c := range resp.cookies {
		if c.Name == deviceCookie {
			cookie = c
		}
	}
	require.NotNil(t, cookie)
	r, err := e.svc.ForDevice(context.Background(), cookie.Value)
	require.NoError(t, err)
	return cookie, r.LookupID
}

func form(path string, v url.Values, user string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	return req
}

func TestStart_CookieIsHttpOnlyStrictAndScopedToDevicePaths(t *testing.T) {
	e := newEnv(t)
	cookie, _ := e.startBrowser(t, chromeMac)
	require.True(t, cookie.HttpOnly)
	require.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
	require.Equal(t, "/auth/device", cookie.Path)
	require.GreaterOrEqual(t, len(cookie.Value), 22)
}

func TestApprovePage_RequiresSignIn(t *testing.T) {
	e := newEnv(t)
	_, lookup := e.startBrowser(t, chromeMac)

	code, _, resp := e.do(t, httptest.NewRequest(http.MethodGet, "/approve?l="+lookup, nil))
	require.Equal(t, http.StatusUnauthorized, code, "RequireAuth answers; the hub error handler turns it into a /login redirect")
	var remembered string
	for _, c := range resp.cookies {
		if c.Name == authmw.AfterLoginCookie {
			remembered = c.Value
		}
	}
	require.Equal(t, "/approve?l="+lookup, remembered, "sign-in brings the phone back to this request")

	for _, req := range []*http.Request{
		form("/approve", url.Values{"l": {lookup}, "decision": {"approve"}, "mode": {"all"}, "days": {"7"}}, ""),
		form("/approve/code", url.Values{"code": {"AAAA-AAAA"}}, ""),
	} {
		code, _, _ := e.do(t, req)
		require.Equal(t, http.StatusUnauthorized, code, req.URL.Path)
	}
	r, err := e.svc.Pending(context.Background(), homeIP, lookup)
	require.NoError(t, err)
	require.Equal(t, StatusPending, r.Status, "nothing was approved without a sign-in")
}

// The browser's User-Agent is attacker-controlled text shown to the person
// who decides: it must come out escaped.
func TestApprovePage_UserAgentIsEscaped(t *testing.T) {
	e := newEnv(t)
	payloads := []string{`<img src=x onerror=alert(1)>`, `<script>alert(1)</script>`, `"><svg onload=alert(1)>`}
	for _, ua := range payloads {
		_, lookup := e.startBrowser(t, ua)
		req := httptest.NewRequest(http.MethodGet, "/approve?l="+lookup, nil)
		req.Header.Set("X-Test-User", ownerID.Hex())
		code, body, _ := e.do(t, req)
		require.Equal(t, http.StatusOK, code)
		require.NotContains(t, body, "<img src=x", ua)
		require.NotContains(t, body, "<script>alert", ua)
		require.NotContains(t, body, "<svg onload", ua)
		require.NotContains(t, body, `"><svg`, ua)
		require.Contains(t, body, "Unknown device", "the big label is built from fixed words")
	}
}

func TestApprovePage_ShowsDeviceCodeAndAddress(t *testing.T) {
	e := newEnv(t)
	cookie, lookup := e.startBrowser(t, chromeMac)
	r, err := e.svc.ForDevice(context.Background(), cookie.Value)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/approve?l="+lookup, nil)
	req.Header.Set("X-Test-User", ownerID.Hex())
	_, body, _ := e.do(t, req)
	require.Contains(t, body, FormatUserCode(r.UserCode))
	require.Contains(t, body, "Chrome on macOS")
	require.Contains(t, body, "all areas")
}
