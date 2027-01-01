package apps

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

func TestExactMetricsPath_OnlyLowercaseServed(t *testing.T) {
	app := fiber.New()
	app.Use(exactMetricsPath)
	app.Get("/metrics", func(c fiber.Ctx) error { return c.SendString("m") })
	app.Get("/other", func(c fiber.Ctx) error { return c.SendString("o") })

	for path, want := range map[string]int{
		"/metrics": 200, "/Metrics": 404, "/METRICS": 404, "/metrics/": 404, "/other": 200,
	} {
		resp, err := app.Test(httptest.NewRequest("GET", path, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, want, resp.StatusCode, path)
	}
}
