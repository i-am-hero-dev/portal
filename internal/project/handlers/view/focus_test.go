package view_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	viewhandler "iamhero.dev/internal/project/handlers/view"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
)

// Opening a project is an explicit choice: the page renders under any focus,
// and when the project is outside it the bar says so.
func TestDetail_OutsideFocusShowsTheBar(t *testing.T) {
	p := sampleProject()
	p.Key, p.Area = "PADAWAN", "acme"
	svc := &mockProjectService{getByIDFn: func(context.Context, string) (*model.Project, error) { return p, nil }}
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler()})
	app.Use(tenantMiddleware("test-tenant"))
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(areascope.WithFocus(c.Context(), "SOFTHOBBY"))
		return c.Next()
	})
	viewhandler.New(svc, zap.NewNop()).RegisterRoutes(app)

	resp := doRequest(t, app, http.MethodGet, "/projects/"+p.ID.Hex())
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "PADAWAN is outside the focus SOFTHOBBY")

	p.Area = "softhobby"
	resp2 := doRequest(t, app, http.MethodGet, "/projects/"+p.ID.Hex())
	defer resp2.Body.Close()
	body, err = io.ReadAll(resp2.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "is outside the focus", "same area in another case is inside the focus")
}
