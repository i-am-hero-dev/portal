package view

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// HERO-361: projectID goes into Back/Cancel links, so only a hex ID passes.
func TestCreateForm_RejectsNonHexProjectID(t *testing.T) {
	var gotErr error
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		gotErr = err
		return c.SendStatus(422)
	}})
	h := &Handler{}
	app.Get("/tasks/new", h.createForm)

	resp, err := app.Test(httptest.NewRequest("GET", "/tasks/new?projectID=x%26evil%3D1%23", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test response
	assert.Equal(t, 422, resp.StatusCode)
	require.Error(t, gotErr)

	resp, err = app.Test(httptest.NewRequest("GET", "/tasks/new?projectID=0123456789abcdef01234567", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test response
	assert.Equal(t, 200, resp.StatusCode)
}
