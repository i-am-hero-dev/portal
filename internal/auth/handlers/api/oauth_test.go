package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/dockertool"
)

// ----------------------------------------------------------------------------
// StartOAuth tests
// ----------------------------------------------------------------------------

// TestStartOAuth_Success verifies that a GET /auth/github redirects to the
// provider's authorization URL when the state token is generated successfully.
func TestStartOAuth_Success(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().GenerateOAuthState(mock.Anything, "github").Return("my-state", nil)

	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	location := resp.Header.Get("Location")
	assert.Contains(t, location, "github.com/login/oauth/authorize")
	assert.Contains(t, location, "my-state")

	// The state is also bound to this browser through a cookie.
	var got *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "oauth_state" {
			got = ck
		}
	}
	require.NotNil(t, got, "state cookie must be set")
	assert.Equal(t, "my-state", got.Value)
	assert.True(t, got.HttpOnly)
	assert.True(t, got.Secure, "Secure by default")
	assert.Equal(t, http.SameSiteLaxMode, got.SameSite)
}

// TestStartOAuth_UnknownProvider verifies that requesting an unregistered
// provider returns 400 Bad Request.
func TestStartOAuth_UnknownProvider(t *testing.T) {
	svc := newMockAuthService(t)
	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/unknown", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// TestStartOAuth_GenerateStateError verifies that a service error when
// generating the OAuth state results in a 500 Internal Server Error.
func TestStartOAuth_GenerateStateError(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().GenerateOAuthState(mock.Anything, "github").Return("", errors.New("redis unavailable"))

	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

// ----------------------------------------------------------------------------
// OAuthCallback tests
// ----------------------------------------------------------------------------

// TestOAuthCallback_MissingCode_AccessDenied verifies that when the provider
// returns error=access_denied (user declined), the handler redirects to
// /login?error=denied rather than a generic failure page.
func TestOAuthCallback_MissingCode_AccessDenied(t *testing.T) {
	svc := newMockAuthService(t)
	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?error=access_denied", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login?error=denied", resp.Header.Get("Location"))
}

// TestOAuthCallback_MissingCode verifies that a callback without a code
// parameter (and without an explicit error) redirects to /login?error=failed.
func TestOAuthCallback_MissingCode(t *testing.T) {
	svc := newMockAuthService(t)
	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}

// TestOAuthCallback_InvalidState verifies that when ValidateOAuthState fails
// (e.g. expired or tampered state), the handler redirects to /login?error=failed.
func TestOAuthCallback_InvalidState(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().ValidateOAuthState(mock.Anything, "bad-state").Return("", errors.New("invalid state"))

	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=abc&state=bad-state", nil)
	withStateCookie(req, "bad-state")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}

// TestOAuthCallback_ProviderMismatch verifies that when the validated state
// contains a different provider name than the route parameter, the handler
// redirects to /login?error=failed to prevent cross-provider confusion.
func TestOAuthCallback_ProviderMismatch(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().ValidateOAuthState(mock.Anything, "some-state").Return("google", nil)

	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=abc&state=some-state", nil)
	withStateCookie(req, "some-state")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}

// TestOAuthCallback_HandleCallbackError verifies that a failure during the
// OAuth token exchange or user upsert redirects to /login?error=failed.
func TestOAuthCallback_HandleCallbackError(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().ValidateOAuthState(mock.Anything, "valid-state").Return("github", nil)
	svc.EXPECT().HandleOAuthCallback(mock.Anything, "github", "abc", "valid-state").Return(nil, errors.New("exchange failed"))

	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=abc&state=valid-state", nil)
	withStateCookie(req, "valid-state")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}

// TestOAuthCallback_Success exercises the full happy path: valid code and state,
// successful user lookup, session creation, and redirect to /today.
func TestOAuthCallback_Success(t *testing.T) {
	userID := bson.NewObjectID()
	svc := newMockAuthService(t)
	svc.EXPECT().ValidateOAuthState(mock.Anything, "valid-state").Return("github", nil)
	svc.EXPECT().HandleOAuthCallback(mock.Anything, "github", "valid-code", "valid-state").
		Return(&model.User{ID: userID, Email: "hero@example.com"}, nil)

	app := newTestAppWithSession(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=valid-code&state=valid-state", nil)
	withStateCookie(req, "valid-state")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/today", resp.Header.Get("Location"))
}

// TestOAuthCallback_SessionCreationFails verifies that when session creation
// fails (no session middleware), the handler redirects to /login?error=failed.
func TestOAuthCallback_SessionCreationFails(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().ValidateOAuthState(mock.Anything, "valid").Return("github", nil)
	svc.EXPECT().HandleOAuthCallback(mock.Anything, "github", "valid", "valid").
		Return(&model.User{ID: bson.NewObjectID(), Email: "hero@example.com"}, nil)

	// Use newTestApp (no session middleware) so createSession returns an error.
	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=valid&state=valid", nil)
	withStateCookie(req, "valid")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}

// TestOAuthCallback_FormPost verifies that a POST callback (Apple's
// response_mode=form_post) reads code/state from the form body instead of
// being rejected as an unknown route.
func TestOAuthCallback_FormPost(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().ValidateOAuthState(mock.Anything, "form-state").Return("", errors.New("invalid state"))
	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodPost, "/auth/github/callback", strings.NewReader("code=abc&state=form-state"))
	withStateCookie(req, "form-state")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}
