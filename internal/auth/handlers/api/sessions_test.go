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
	"iamhero.dev/pkg/dockertool"
)

type fakeSessions struct{}

func (fakeSessions) List(context.Context) ([]*usersession.Session, error) { return nil, nil }
func (fakeSessions) Revoke(context.Context, string, string) error         { return nil }

// revoke sends DELETE /auth/sessions/s1 and returns the status and the headers.
func revoke(t *testing.T) (int, http.Header) {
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
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, resp.Header
}

// The list reads itself again; the page is not loaded anew, or a code typed in it
// would be lost.
func TestRevokeSession_OnlyTheListIsReadAgain(t *testing.T) {
	status, header := revoke(t)
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, header.Get("HX-Redirect"))
	assert.Equal(t, "settings-list-browsers", header.Get("HX-Trigger"))
}
