package assistant

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unsafe"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// A turn outlives its request, so its input must not share the request's memory.
func TestTurnInput_IsACopy(t *testing.T) {
	app := fiber.New()
	app.Post("/tasks/:id/assistant", func(c fiber.Ctx) error {
		id, text := turnInput(c)
		assert.Equal(t, "42", id)
		assert.Equal(t, "paint", text)
		assert.NotSame(t, unsafe.StringData(c.Params("id")), unsafe.StringData(id))
		assert.NotSame(t, unsafe.StringData(c.FormValue("message")), unsafe.StringData(text))
		return c.SendStatus(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/tasks/42/assistant", strings.NewReader("message=paint"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
}
