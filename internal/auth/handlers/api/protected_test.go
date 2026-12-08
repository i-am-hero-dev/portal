package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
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
	resp, err := app.Test(req)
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
	resp, err := app.Test(req)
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
	resp, err := app.Test(req)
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
	svc.EXPECT().LinkProvider(mock.Anything, userID, "github", "auth-code-123").Return(nil)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	req := httptest.NewRequest(http.MethodPost, "/auth/link/github?code=auth-code-123", nil)
	resp, err := app.Test(req)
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
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// TestLinkProvider_ServiceError verifies that when the service returns an error
// (e.g. provider already linked), the error is propagated to the response.
func TestLinkProvider_ServiceError(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().LinkProvider(mock.Anything, userID, "github", "some-code").Return(auth.ErrProviderAlreadyLinked)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	req := httptest.NewRequest(http.MethodPost, "/auth/link/github?code=some-code", nil)
	resp, err := app.Test(req)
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
	resp, err := app.Test(req)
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
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	// errx errors are not *fiber.Error, so the test error handler maps them to 500.
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}
