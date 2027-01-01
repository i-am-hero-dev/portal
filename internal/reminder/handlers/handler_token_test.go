package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/mocks"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/pkg/dockertool"
)

// The REST API takes the same tokens as MCP, so it has the same limit.
func TestCreateReminder_ATokenStaysInTheProject(t *testing.T) {
	for _, byToken := range []bool{true, false} {
		svc := mocks.NewService(t)
		var in *reminder.CreateInput
		svc.EXPECT().Create(mock.Anything, mock.Anything).
			Run(func(_ context.Context, got *reminder.CreateInput) { in = got }).Return(&model.Reminder{}, nil).Once()
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error {
			if byToken {
				c.SetContext(tokenhandlers.WithToken(c.Context(), &tokenmodel.Token{}))
			}
			return c.Next()
		})
		New(svc).RegisterRoutes(app)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/1/reminders", strings.NewReader(`{"channel":"session","sessionID":"s1","message":"hi"}`))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, http.StatusCreated, res.StatusCode)
		require.Equal(t, byToken, in.ProjectOnly)
	}
}
