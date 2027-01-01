package github

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/github/mocks"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// verification is what the one verification of an installation was given and says.
type verification struct {
	gotID   int64
	gotCode string
	state   string
	err     error
}

func (v *verification) begin(_ context.Context, id int64, code string) (string, error) {
	v.gotID, v.gotCode = id, code
	return "680000000000000000000001", v.err
}

func (v *verification) status(context.Context, string) (ghinstall.Verification, error) {
	if v.state == "" {
		return ghinstall.Verification{State: "pending"}, nil
	}
	return ghinstall.Verification{State: v.state}, nil
}

func (v *verification) jobs(t *testing.T) *mocks.VerificationJobs {
	jobs := mocks.NewVerificationJobs(t)
	jobs.EXPECT().Begin(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(v.begin).Maybe()
	jobs.EXPECT().Status(mock.Anything, "680000000000000000000001").RunAndReturn(v.status).Maybe()
	return jobs
}

func newCallbackApp(t *testing.T, v *verification) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	authorize := func(state string) string { return "https://github.test/authorize?state=" + state }
	NewCallback(v.jobs(t), authorize, zap.NewNop()).Register(app)
	return app
}

// reply is the part of a response the tests look at (body already closed).
type reply struct {
	StatusCode int
	Location   string
	Cookies    []*http.Cookie
}

func get(t *testing.T, app *fiber.App, query, cookie string) reply {
	t.Helper()
	req := httptest.NewRequest("GET", CallbackPath+query, nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: stateCookie, Value: cookie}) //nolint:gosec // request cookie in a test
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return reply{StatusCode: resp.StatusCode, Location: resp.Header.Get("Location"), Cookies: resp.Cookies()}
}

func stateFrom(t *testing.T, resp reply) (nonce, cookie string) {
	t.Helper()
	loc := resp.Location
	require.Contains(t, loc, "https://github.test/authorize?state=")
	nonce = strings.TrimPrefix(loc, "https://github.test/authorize?state=")
	for _, ck := range resp.Cookies {
		if ck.Name == stateCookie {
			assert.True(t, ck.HttpOnly)
			assert.True(t, ck.Secure, "Secure by default")
			return nonce, ck.Value
		}
	}
	require.Fail(t, "state cookie not set")
	return "", ""
}

// TestCallback_StartsAuthorizeWithRandomState: a request naming an
// installation (with or without a code, since a code without our state is
// anybody's) never binds; it sends the person to GitHub with a fresh random
// state that is also stored in the browser's cookie.
func TestCallback_StartsAuthorizeWithRandomState(t *testing.T) {
	for _, q := range []string{
		"?installation_id=10000001&setup_action=update",
		"?installation_id=10000001&setup_action=install&code=attacker-code",
		"?installation_id=10000001&code=attacker-code&state=guess",
	} {
		b := &verification{}
		app := newCallbackApp(t, b)
		resp := get(t, app, q, "")
		assert.Equal(t, 303, resp.StatusCode, q)
		nonce, cookie := stateFrom(t, resp)
		assert.Len(t, nonce, 32)
		assert.Equal(t, nonce+".10000001", cookie)
		assert.Zero(t, b.gotID, "nothing bound: %s", q)
	}
	a, _ := stateFrom(t, get(t, newCallbackApp(t, &verification{}), "?installation_id=1", ""))
	c, _ := stateFrom(t, get(t, newCallbackApp(t, &verification{}), "?installation_id=1", ""))
	assert.NotEqual(t, a, c, "every start gets its own state")
}

// TestCallback_BindsOnlyWithMatchingState: the return from GitHub binds the
// installation stored in the cookie, only when state equals the cookie nonce.
func TestCallback_BindsOnlyWithMatchingState(t *testing.T) {
	cases := []struct {
		name, query, cookie string
		bindErr             error
		want                int
		wantID              int64
	}{
		{"matching state", "?code=c1&state=abc", "abc.10000001", nil, 303, 10000001},
		{"state of another browser", "?code=c1&state=abc&installation_id=9", "zzz.10000001", nil, 303, 0},
		{"no cookie (login CSRF)", "?code=c1&state=abc&installation_id=9", "", nil, 303, 0},
		{"no cookie and no installation", "?code=c1&state=abc", "", nil, 422, 0},
		{"installation id is taken from the cookie, not the URL", "?code=c1&state=abc&installation_id=9", "abc.5", nil, 303, 5},
		{"no access", "?code=c1&state=abc", "abc.5", ghinstall.ErrNoAccess, 403, 5},
		{"not admin", "?code=c1&state=abc", "abc.5", ghinstall.ErrNotAdmin, 403, 5},
		{"already bound elsewhere", "?code=c1&state=abc", "abc.5", ghinstall.ErrAlreadyBound, 409, 5},
		{"malformed cookie", "?code=c1&state=abc", "abc", nil, 422, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &verification{err: tc.bindErr}
			resp := get(t, newCallbackApp(t, b), tc.query, tc.cookie)
			assert.Equal(t, tc.want, resp.StatusCode)
			assert.Equal(t, tc.wantID, b.gotID)
		})
	}
}

// TestCallback_FullRoundTrip: start, then come back with the issued state.
func TestCallback_FullRoundTrip(t *testing.T) {
	b := &verification{}
	app := newCallbackApp(t, b)
	nonce, cookie := stateFrom(t, get(t, app, "?installation_id=42&setup_action=install", ""))

	resp := get(t, app, "?code=c1&state="+nonce, cookie)
	assert.Equal(t, 303, resp.StatusCode)
	assert.Equal(t, CallbackPath+"?verification=680000000000000000000001", resp.Location)
	assert.Equal(t, 202, get(t, app, "?verification=680000000000000000000001", "").StatusCode)
	assert.Equal(t, int64(42), b.gotID)
	assert.Equal(t, "c1", b.gotCode)
}

func TestCallback_NotConfigured(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
	NewCallback(mocks.NewVerificationJobs(t), nil, zap.NewNop()).Register(app)
	resp := get(t, app, "?installation_id=1", "")
	assert.Equal(t, 500, resp.StatusCode)
}

// TestCallback_AreaLimitedSessionRefused: an area-limited session may not bind
// a GitHub App installation (HERO-331).
func TestCallback_AreaLimitedSessionRefused(t *testing.T) {
	b := &verification{}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(areascope.With(c.Context(), &areascope.Scope{Areas: []string{"home"}}))
		return c.Next()
	})
	NewCallback(b.jobs(t), func(s string) string { return "https://github.test/a?state=" + s }, zap.NewNop()).Register(app)
	resp := get(t, app, "?installation_id=5", "")
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Zero(t, b.gotID)
}

func TestCallback_PollsOnlyWhileVerificationPending(t *testing.T) {
	b := &verification{}
	app := newCallbackApp(t, b)
	fetch := func(poll bool) (reply, http.Header, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, CallbackPath+"?verification=680000000000000000000001", nil)
		if poll {
			req.Header.Set("HX-Request", "true")
		}
		r, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		defer r.Body.Close()
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		return reply{StatusCode: r.StatusCode, Location: r.Header.Get("Location")}, r.Header, string(raw)
	}
	r, headers, body := fetch(false)
	require.Equal(t, http.StatusAccepted, r.StatusCode)
	require.Contains(t, headers.Get("Content-Type"), "text/html")
	require.Equal(t, "no-store", headers.Get("Cache-Control"))
	require.Contains(t, body, `hx-trigger="every 2s, fresh-refresh"`)
	b.state = "failed"
	r, _, body = fetch(true)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.Contains(t, body, "Verification did not succeed")
	require.NotContains(t, body, "hx-trigger")
	r, _, _ = fetch(false)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	b.state = "bound"
	r, headers, _ = fetch(true)
	require.Equal(t, http.StatusNoContent, r.StatusCode)
	require.Equal(t, "/", headers.Get("HX-Redirect"))
	r, _, _ = fetch(false)
	require.Equal(t, http.StatusSeeOther, r.StatusCode)
	require.Equal(t, "/", r.Location)
}
