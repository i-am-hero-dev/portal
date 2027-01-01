package devicelogin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/demomode"
)

func TestApprove_ThenOnlyTheCookieHolderSignsIn(t *testing.T) {
	e := newEnv(t)
	cookie, lookup := e.startBrowser(t, chromeMac)

	code, _, _ := e.do(t, form("/approve", url.Values{"l": {lookup}, "decision": {"approve"}, "mode": {"only"}, "areas": {"Work"}, "days": {"7"}}, ownerID.Hex()))
	require.Equal(t, http.StatusOK, code)

	// Another browser (no cookie, or somebody else's) gets nothing.
	other := httptest.NewRequest(http.MethodGet, "/auth/device/poll", nil)
	code, body, resp := e.do(t, other)
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "expired")
	require.Empty(t, resp.header.Get("HX-Redirect"))
	require.Empty(t, e.starter.got, "no session was created for the stranger")

	forged := httptest.NewRequest(http.MethodGet, "/auth/device/poll", nil)
	forged.AddCookie(&http.Cookie{Name: deviceCookie, Value: lookup}) //nolint:gosec // a forged request cookie
	_, body, resp = e.do(t, forged)
	require.Contains(t, body, "expired")
	require.Empty(t, resp.header.Get("HX-Redirect"))
	require.Empty(t, e.starter.got, "the lookup id from the QR code is not the device code")

	// The real browser completes, once.
	mine := httptest.NewRequest(http.MethodGet, "/auth/device/poll", nil)
	mine.AddCookie(cookie)
	code, _, resp = e.do(t, mine)
	require.Equal(t, http.StatusNoContent, code)
	require.Equal(t, "/today", resp.header.Get("HX-Redirect"))
	require.Len(t, e.starter.got, 1)
	in := e.starter.got[0]
	require.Equal(t, ownerID.Hex(), in.UserID)
	require.Equal(t, "device", in.Method)
	require.Equal(t, []string{"Work"}, in.Areas)
	require.Equal(t, 7*24*60*60, int(in.Lifetime.Seconds()))

	again := httptest.NewRequest(http.MethodGet, "/auth/device/poll", nil)
	again.AddCookie(cookie)
	_, body, resp = e.do(t, again)
	require.Contains(t, body, "expired")
	require.Empty(t, resp.header.Get("HX-Redirect"))
	require.Len(t, e.starter.got, 1, "single use")
}

// A sign-in that another page asked for (an app that wants access, say) ends on
// that page, whichever way in the person chose.
func TestApprove_GoesBackToThePageThatAsked(t *testing.T) {
	e := newEnv(t)
	for next, want := range map[string]string{
		"/oauth/authorize?client_id=x": "/oauth/authorize?client_id=x",
		"https://evil.example.com":     "/today",
	} {
		cookie, lookup := e.startBrowser(t, chromeMac)
		code, _, _ := e.do(t, form("/approve", url.Values{"l": {lookup}, "decision": {"approve"}, "mode": {"all"}, "days": {"7"}}, ownerID.Hex()))
		require.Equal(t, http.StatusOK, code)

		req := httptest.NewRequest(http.MethodGet, "/auth/device/poll", nil)
		req.AddCookie(cookie)
		req.AddCookie(&http.Cookie{Name: authmw.AfterLoginCookie, Value: next}) //nolint:gosec // a request cookie
		_, _, resp := e.do(t, req)
		require.Equal(t, want, resp.header.Get("HX-Redirect"))
	}
}

func TestDeny_PollShowsMessage(t *testing.T) {
	e := newEnv(t)
	cookie, lookup := e.startBrowser(t, chromeMac)
	code, _, _ := e.do(t, form("/approve", url.Values{"l": {lookup}, "decision": {"deny"}}, ownerID.Hex()))
	require.Equal(t, http.StatusOK, code)

	req := httptest.NewRequest(http.MethodGet, "/auth/device/poll", nil)
	req.AddCookie(cookie)
	_, body, resp := e.do(t, req)
	require.Contains(t, body, "denied")
	require.Contains(t, body, "Start again")
	require.Empty(t, resp.header.Get("HX-Redirect"))
	require.Empty(t, e.starter.got)
}

func TestApprove_LimitedSessionCannotChooseAllAreas(t *testing.T) {
	e := newEnv(t)
	_, lookup := e.startBrowser(t, chromeMac)
	req := form("/approve", url.Values{"l": {lookup}, "decision": {"approve"}, "mode": {"all"}, "days": {"7"}}, ownerID.Hex())
	req.Header.Set("X-Test-Areas", "Work")
	code, body, _ := e.do(t, req)
	require.Equal(t, http.StatusForbidden, code)
	require.Contains(t, body, "cannot grant access to all areas")

	r, err := e.svc.Pending(context.Background(), homeIP, lookup)
	require.NoError(t, err)
	require.Equal(t, StatusPending, r.Status, "still open")
}

func TestApprove_WrongInputShowsMessageInTheForm(t *testing.T) {
	e := newEnv(t)
	_, lookup := e.startBrowser(t, chromeMac)
	code, body, _ := e.do(t, form("/approve", url.Values{"l": {lookup}, "decision": {"approve"}, "mode": {"only"}, "days": {"7"}}, ownerID.Hex()))
	require.Equal(t, http.StatusUnprocessableEntity, code)
	require.Contains(t, body, "pick at least one area")
	require.Contains(t, body, `name="decision"`, "the form is shown again, not an empty page")
}

func TestEnterCode_WrongAndRightAndLimited(t *testing.T) {
	e := newEnv(t)
	cookie, lookup := e.startBrowser(t, chromeMac)
	r, err := e.svc.ForDevice(context.Background(), cookie.Value)
	require.NoError(t, err)

	code, body, _ := e.do(t, form("/approve/code", url.Values{"code": {"AAAA-AAAA"}}, ownerID.Hex()))
	require.Equal(t, http.StatusUnprocessableEntity, code)
	require.Contains(t, body, "No sign-in is waiting for that code")

	code, _, resp := e.do(t, form("/approve/code", url.Values{"code": {strings.ToLower(FormatUserCode(r.UserCode))}}, ownerID.Hex()))
	require.Equal(t, http.StatusSeeOther, code)
	require.Equal(t, "/approve?l="+lookup, resp.header.Get("Location"))

	for range codeLimit {
		e.do(t, form("/approve/code", url.Values{"code": {"CCCC-CCCC"}}, ownerID.Hex()))
	}
	code, body, _ = e.do(t, form("/approve/code", url.Values{"code": {"CCCC-CCCC"}}, ownerID.Hex()))
	require.Equal(t, http.StatusTooManyRequests, code)
	require.Contains(t, body, "Too many tries")
}

func TestCrossSiteFormIsRefused(t *testing.T) {
	e := newEnv(t)
	_, lookup := e.startBrowser(t, chromeMac)
	req := form("/approve", url.Values{"l": {lookup}, "decision": {"approve"}, "mode": {"all"}, "days": {"7"}}, ownerID.Hex())
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	code, _, _ := e.do(t, req)
	require.Equal(t, http.StatusForbidden, code)
	r, err := e.svc.Pending(context.Background(), homeIP, lookup)
	require.NoError(t, err)
	require.Equal(t, StatusPending, r.Status)
}

func TestQR_OnlyForTheCookieHolder(t *testing.T) {
	e := newEnv(t)
	cookie, _ := e.startBrowser(t, chromeMac)

	code, _, _ := e.do(t, httptest.NewRequest(http.MethodGet, "/auth/device/qr", nil))
	require.Equal(t, http.StatusNotFound, code)

	req := httptest.NewRequest(http.MethodGet, "/auth/device/qr", nil)
	req.AddCookie(cookie)
	code, body, resp := e.do(t, req)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "image/png", resp.header.Get("Content-Type"))
	require.True(t, strings.HasPrefix(body, "\x89PNG"))
}

func TestWait_ExpiredShowsStartAgain(t *testing.T) {
	e := newEnv(t)
	code, body, _ := e.do(t, httptest.NewRequest(http.MethodGet, "/auth/device/wait", nil))
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "expired")
	require.Contains(t, body, "Start again")
}

func TestWait_ShowsCodeAndPoller(t *testing.T) {
	e := newEnv(t)
	cookie, _ := e.startBrowser(t, chromeMac)
	r, err := e.svc.ForDevice(context.Background(), cookie.Value)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, "/auth/device/wait", nil)
	req.AddCookie(cookie)
	_, body, _ := e.do(t, req)
	require.Contains(t, body, FormatUserCode(r.UserCode))
	require.Contains(t, body, `hx-get="/auth/device/poll"`)
	require.Contains(t, body, `every 2s`)
	require.NotContains(t, body, cookie.Value, "the device code is never in the page")
}

// The shared demo user must never turn a device login into a normal session
// on the demo tenant (HERO-264): even if the approval got through, signIn
// refuses and no session is begun.
func TestPoll_RefusesSignInApprovedByDemoUser(t *testing.T) {
	e := newEnv(t)
	cookie, lookup := e.startBrowser(t, chromeMac)
	code, _, _ := e.do(t, form("/approve", url.Values{"l": {lookup}, "decision": {"approve"}, "mode": {"all"}, "days": {"7"}}, demomode.UserID))
	require.Equal(t, http.StatusOK, code)

	req := httptest.NewRequest(http.MethodGet, "/auth/device/poll", nil)
	req.AddCookie(cookie)
	_, body, resp := e.do(t, req)
	require.Contains(t, body, "Could not finish")
	require.Empty(t, resp.header.Get("HX-Redirect"))
	require.Empty(t, e.starter.got)
}
