package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

type fakeBinder struct {
	gotID   int64
	gotCode string
	err     error
}

func (f *fakeBinder) Bind(_ context.Context, id int64, code string) (*ghinstall.Installation, error) {
	f.gotID, f.gotCode = id, code
	return &ghinstall.Installation{}, f.err
}

func newCallbackApp(b *fakeBinder) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	authorize := func(state string) string { return "https://github.test/authorize?state=" + state }
	NewCallback(b, authorize, zap.NewNop()).Register(app)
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
	resp, err := app.Test(req)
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
		"?installation_id=113912133&setup_action=update",
		"?installation_id=113912133&setup_action=install&code=attacker-code",
		"?installation_id=113912133&code=attacker-code&state=guess",
	} {
		b := &fakeBinder{}
		app := newCallbackApp(b)
		resp := get(t, app, q, "")
		assert.Equal(t, 303, resp.StatusCode, q)
		nonce, cookie := stateFrom(t, resp)
		assert.Len(t, nonce, 32)
		assert.Equal(t, nonce+".113912133", cookie)
		assert.Zero(t, b.gotID, "nothing bound: %s", q)
	}
	a, _ := stateFrom(t, get(t, newCallbackApp(&fakeBinder{}), "?installation_id=1", ""))
	c, _ := stateFrom(t, get(t, newCallbackApp(&fakeBinder{}), "?installation_id=1", ""))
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
		{"matching state", "?code=c1&state=abc", "abc.113912133", nil, 303, 113912133},
		{"state of another browser", "?code=c1&state=abc&installation_id=9", "zzz.113912133", nil, 303, 0},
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
			b := &fakeBinder{err: tc.bindErr}
			resp := get(t, newCallbackApp(b), tc.query, tc.cookie)
			assert.Equal(t, tc.want, resp.StatusCode)
			assert.Equal(t, tc.wantID, b.gotID)
		})
	}
}

// TestCallback_FullRoundTrip: start, then come back with the issued state.
func TestCallback_FullRoundTrip(t *testing.T) {
	b := &fakeBinder{}
	app := newCallbackApp(b)
	nonce, cookie := stateFrom(t, get(t, app, "?installation_id=42&setup_action=install", ""))

	resp := get(t, app, "?code=c1&state="+nonce, cookie)
	assert.Equal(t, 303, resp.StatusCode)
	assert.Equal(t, "/", resp.Location)
	assert.Equal(t, int64(42), b.gotID)
	assert.Equal(t, "c1", b.gotCode)
}

func TestCallback_NotConfigured(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
	NewCallback(&fakeBinder{}, nil, zap.NewNop()).Register(app)
	resp := get(t, app, "?installation_id=1", "")
	assert.Equal(t, 500, resp.StatusCode)
}

// TestCallback_AreaLimitedSessionRefused: an area-limited session may not bind
// a GitHub App installation (HERO-331).
func TestCallback_AreaLimitedSessionRefused(t *testing.T) {
	b := &fakeBinder{}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(areascope.With(c.Context(), &areascope.Scope{Areas: []string{"home"}}))
		return c.Next()
	})
	NewCallback(b, func(s string) string { return "https://github.test/a?state=" + s }, zap.NewNop()).Register(app)
	resp := get(t, app, "?installation_id=5", "")
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Zero(t, b.gotID)
}
