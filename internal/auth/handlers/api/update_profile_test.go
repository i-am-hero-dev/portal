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
	"iamhero.dev/pkg/errx"
)

// ----------------------------------------------------------------------------
// UpdateProfile tests
// ----------------------------------------------------------------------------

// TestUpdateProfile_JSON_Success verifies that PUT /auth/profile with a valid JSON
// body returns 200 and the updated user as JSON.
func TestUpdateProfile_JSON_Success(t *testing.T) {
	userID := bson.NewObjectID()
	svc := newMockAuthService(t)
	svc.EXPECT().UpdateProfile(mock.Anything, userID.Hex(), mock.Anything).
		Return(&model.User{ID: userID, Email: "hero@example.com", DisplayName: "Updated Name"}, nil)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID.Hex())

	body := strings.NewReader(`{"displayName":"Updated Name"}`)
	req := httptest.NewRequest(http.MethodPut, "/auth/profile", body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")
}

// TestUpdateProfile_Form_HTMX verifies that PUT /auth/profile from an HTMX form
// submission returns HTML (not JSON).
func TestUpdateProfile_Form_HTMX(t *testing.T) {
	userID := bson.NewObjectID()
	svc := newMockAuthService(t)
	svc.EXPECT().UpdateProfile(mock.Anything, userID.Hex(), mock.Anything).
		Return(&model.User{
			ID:          userID,
			Email:       "hero@example.com",
			DisplayName: "Hero",
			Preferences: model.Preferences{DigestFrequency: "none"},
		}, nil)

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID.Hex())

	body := strings.NewReader("displayName=Hero&bio=Hello&avatarURL=&emailNotifications=on&digestFrequency=daily")
	req := httptest.NewRequest(http.MethodPut, "/auth/profile", body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
}

// TestUpdateProfile_ValidationError verifies that a validation error from the
// service results in a 422 Unprocessable Entity response.
func TestUpdateProfile_ValidationError(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().UpdateProfile(mock.Anything, userID, mock.Anything).
		Return(nil, errx.Validation("display name must be 100 characters or fewer"))

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	body := strings.NewReader(`{"displayName":"` + strings.Repeat("x", 101) + `"}`)
	req := httptest.NewRequest(http.MethodPut, "/auth/profile", body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

// TestUpdateProfile_NotFoundError verifies that a not-found error from the
// service results in a 404 response.
func TestUpdateProfile_NotFoundError(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().UpdateProfile(mock.Anything, userID, mock.Anything).
		Return(nil, errx.NotFound("user not found"))

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	body := strings.NewReader(`{"displayName":"Test"}`)
	req := httptest.NewRequest(http.MethodPut, "/auth/profile", body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// TestUpdateProfile_InternalError verifies that an unexpected service error
// results in a 500 Internal Server Error.
func TestUpdateProfile_InternalError(t *testing.T) {
	userID := bson.NewObjectID().Hex()
	svc := newMockAuthService(t)
	svc.EXPECT().UpdateProfile(mock.Anything, userID, mock.Anything).
		Return(nil, errors.New("database unavailable"))

	app := newTestAppWithProtectedRoutes(svc, newGithubRegistry(), userID)

	body := strings.NewReader(`{"displayName":"Test"}`)
	req := httptest.NewRequest(http.MethodPut, "/auth/profile", body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}
