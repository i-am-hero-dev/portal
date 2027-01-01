package api_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/dockertool"
)

// ----------------------------------------------------------------------------
// Logout tests
// ----------------------------------------------------------------------------

// TestLogout verifies that posting to /auth/logout destroys the session and
// redirects the user to /login.
func TestLogout(t *testing.T) {
	svc := newMockAuthService(t)
	app := newTestAppWithSession(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login", resp.Header.Get("Location"))
}

// TestLogout_NoSession verifies that logout works gracefully even without
// session middleware (sess == nil path in Logout).
func TestLogout_NoSession(t *testing.T) {
	svc := newMockAuthService(t)
	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login", resp.Header.Get("Location"))
}

// ----------------------------------------------------------------------------
// RegisterProtectedRoutes tests
// ----------------------------------------------------------------------------

// TestRegisterProtectedRoutes verifies that the protected routes are properly
// registered and accessible on the expected paths.
func TestRegisterProtectedRoutes(t *testing.T) {
	userID := bson.NewObjectID()
	svc := newMockAuthService(t)
	svc.EXPECT().GetCurrentUser(mock.Anything, userID.Hex()).
		Return(&model.User{ID: userID, Email: "test@example.com"}, nil)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID.Hex())

	req := httptest.NewRequest(http.MethodGet, "/auth/profile", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// ----------------------------------------------------------------------------
// LinkProvider tests
// ----------------------------------------------------------------------------

// TestLinkProvider_Success verifies that a POST to /auth/link/:provider with
// a valid code and authenticated session successfully links the provider.
func TestLinkProvider_Success(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().ConsumeLinkState(mock.Anything, userID, "github", "st1").Return(nil)
	svc.EXPECT().LinkProvider(mock.Anything, userID, "github", "auth-code-123").Return(nil)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	req := httptest.NewRequest(http.MethodPost, "/auth/link/github?code=auth-code-123&state=st1", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// TestLinkProvider_MissingCode verifies that a POST to /auth/link/:provider
// without a code parameter returns 400 Bad Request.
func TestLinkProvider_MissingCode(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	req := httptest.NewRequest(http.MethodPost, "/auth/link/github", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// TestLinkProvider_RefusedWithoutValidState: when the state is missing, wrong
// or reused the service refuses it and the provider is never linked (HERO-325).
func TestLinkProvider_RefusedWithoutValidState(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t) // no LinkProvider expectation: a call fails the test
	svc.EXPECT().ConsumeLinkState(mock.Anything, userID, "github", "").Return(auth.ErrInvalidToken)
	svc.EXPECT().ConsumeLinkState(mock.Anything, userID, "github", "bad").Return(auth.ErrInvalidToken)
	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	for _, q := range []string{"?code=c", "?code=c&state=bad"} {
		req := httptest.NewRequest(http.MethodPost, "/auth/link/github"+q, nil)
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.NotEqual(t, http.StatusOK, resp.StatusCode, q)
	}
}

// TestLinkStart_ReturnsState: the start call hands out the state the link POST needs.
func TestLinkStart_ReturnsState(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().NewLinkState(mock.Anything, userID, "github").Return("st1", nil)
	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/auth/link/github/start", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"state":"st1"}`, string(body))
}

// TestLinkProvider_ServiceError verifies that when the service returns an error
// (e.g. provider already linked), the error is propagated to the response.
func TestLinkProvider_ServiceError(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().ConsumeLinkState(mock.Anything, userID, "github", "st1").Return(nil)
	svc.EXPECT().LinkProvider(mock.Anything, userID, "github", "some-code").Return(auth.ErrProviderAlreadyLinked)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	req := httptest.NewRequest(http.MethodPost, "/auth/link/github?code=some-code&state=st1", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	// errx errors are not *fiber.Error, so the test error handler maps them to 500.
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

// ----------------------------------------------------------------------------
// Profile tests
// ----------------------------------------------------------------------------

// TestProfile_Success verifies that GET /auth/profile returns the current
// user's profile as JSON when the user is authenticated.
func TestProfile_Success(t *testing.T) {
	userID := bson.NewObjectID()
	svc := newMockAuthService(t)
	svc.EXPECT().GetCurrentUser(mock.Anything, userID.Hex()).
		Return(&model.User{ID: userID, Email: "hero@example.com", DisplayName: "Hero"}, nil)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID.Hex())

	req := httptest.NewRequest(http.MethodGet, "/auth/profile", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// TestProfile_UserNotFound verifies that when GetCurrentUser returns an error
// (e.g. user deleted), the error is propagated.
func TestProfile_UserNotFound(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().GetCurrentUser(mock.Anything, userID).Return(nil, auth.ErrUserNotFound)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	req := httptest.NewRequest(http.MethodGet, "/auth/profile", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	// errx errors are not *fiber.Error, so the test error handler maps them to 500.
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}
