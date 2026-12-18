package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	fibersession "github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/auth/handlers/api"
	"iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/auth/views"
	"iamhero.dev/internal/usersession"
)

type fakeSessions struct{}

func (fakeSessions) List(context.Context) ([]*usersession.Session, error) { return nil, nil }
func (fakeSessions) Revoke(context.Context, string, string) error         { return nil }

// revoke sends DELETE /auth/sessions/s1 and returns the status and HX-Redirect.
func revoke(t *testing.T, currentURL string) (status int, redirect string) {
	t.Helper()
	svc := newMockAuthService(t)
	svc.EXPECT().GetCurrentUser(mock.Anything, mock.Anything).Return(&model.User{ID: bson.NewObjectID()}, nil).Maybe()
	vh := api.NewViewHandler(svc, views.EnabledProviders{})
	vh.SetSessionManager(fakeSessions{})
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	handler, _ := fibersession.NewWithStore()
	app.Use(handler)
	app.Use(func(c fiber.Ctx) error {
		fibersession.FromContext(c).Set(middleware.SessionKeyUserID, "u1")
		return c.Next()
	})
	vh.RegisterProtectedRoutes(app)
	req := httptest.NewRequest(http.MethodDelete, "/auth/sessions/s1", http.NoBody)
	if currentURL != "" {
		req.Header.Set("HX-Current-URL", currentURL)
	}
	resp, err := app.Test(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, resp.Header.Get("HX-Redirect")
}

// From the Access page the card is drawn again (its count is in the header);
// any other caller keeps the plain empty answer.
func TestRevokeSession_AccessPageRedrawsItself(t *testing.T) {
	status, redirect := revoke(t, "https://app.example.com/settings/access")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "/settings/access", redirect)

	for _, from := range []string{"", "https://app.example.com/profile", "not a url ::"} {
		status, redirect = revoke(t, from)
		assert.Equal(t, http.StatusOK, status, from)
		assert.Empty(t, redirect, from)
	}
}
