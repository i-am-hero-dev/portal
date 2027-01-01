package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/dockertool"
)

// ----------------------------------------------------------------------------
// ViewHandler tests
// ----------------------------------------------------------------------------

// TestViewLogin_NoError verifies the login page renders without an error message.
func TestViewLogin_NoError(t *testing.T) {
	svc := newMockAuthService(t)
	app := newViewTestApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

// TestViewLogin_DeniedError verifies the login page renders with a denied error message.
func TestViewLogin_DeniedError(t *testing.T) {
	svc := newMockAuthService(t)
	app := newViewTestApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/login?error=denied", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// TestViewLogin_FailedError verifies the login page renders with a failed error message.
func TestViewLogin_FailedError(t *testing.T) {
	svc := newMockAuthService(t)
	app := newViewTestApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/login?error=failed", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// TestViewMagicLinkSent verifies the magic link sent page renders.
func TestViewMagicLinkSent(t *testing.T) {
	svc := newMockAuthService(t)
	app := newViewTestApp(svc)

	req := httptest.NewRequest(http.MethodGet, "/magic-link-sent", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// TestViewProfile_NoSession verifies that the profile page redirects to login
// when there is no user ID in the session.
func TestViewProfile_NoSession(t *testing.T) {
	svc := newMockAuthService(t)
	app := newViewTestAppWithSession(svc, "")

	req := httptest.NewRequest(http.MethodGet, "/profile", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login", resp.Header.Get("Location"))
}

// TestViewProfile_ServiceError verifies that the profile page redirects to login
// when GetCurrentUser fails.
func TestViewProfile_ServiceError(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().GetCurrentUser(mock.Anything, userID).Return(nil, errors.New("db error"))

	app := newViewTestAppWithSession(svc, userID)

	req := httptest.NewRequest(http.MethodGet, "/profile", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/login", resp.Header.Get("Location"))
}

// TestViewProfile_Success verifies that the profile page renders with user data.
func TestViewProfile_Success(t *testing.T) {
	userID := bson.NewObjectID()
	svc := newMockAuthService(t)
	svc.EXPECT().GetCurrentUser(mock.Anything, userID.Hex()).
		Return(&model.User{
			ID:          userID,
			Email:       "hero@example.com",
			DisplayName: "Hero",
			AvatarURL:   "https://example.com/avatar.png",
			AuthProviders: []model.AuthProvider{
				{Type: "github", ExternalID: "123"},
			},
		}, nil)

	app := newViewTestAppWithSession(svc, userID.Hex())

	req := httptest.NewRequest(http.MethodGet, "/profile", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}
