package fiberzap

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/logctx"
)

func TestNew_TraceIDFromHeaderOrNew(t *testing.T) {
	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	core, logs := observer.New(zap.InfoLevel)
	app := fiber.New()
	app.Use(New(zap.New(core), nil))
	var seen string
	app.Get("/x", func(c fiber.Ctx) error {
		seen = logctx.TraceID(c.Context())
		return c.SendStatus(200)
	})

	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("traceparent", tp)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	assert.Equal(t, "4bf92f3577b34da6a3ce929d0e0e4736", seen)
	assert.Equal(t, seen, resp.Header.Get("X-Trace-Id"))
	assert.Equal(t, seen, logs.All()[0].ContextMap()["trace_id"])

	first := seen
	// No header: a fresh id, different per request.
	resp, err = app.Test(httptest.NewRequest("GET", "/x", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	assert.Len(t, resp.Header.Get("X-Trace-Id"), 32)
	assert.NotEqual(t, first, resp.Header.Get("X-Trace-Id"))
}

func TestNew_SlowRequestWarns(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	app := fiber.New()
	app.Use(New(zap.New(core), nil))
	app.Get("/slow", func(c fiber.Ctx) error {
		time.Sleep(SlowRequest + 20*time.Millisecond)
		return c.SendStatus(200)
	})
	app.Get("/fast", func(c fiber.Ctx) error { return c.SendStatus(200) })

	_, err := app.Test(httptest.NewRequest("GET", "/slow", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	_, err = app.Test(httptest.NewRequest("GET", "/fast", nil), dockertool.RequestLimit)
	require.NoError(t, err)

	all := logs.All()
	require.Len(t, all, 2)
	assert.Equal(t, "slow request", all[0].Message)
	assert.Equal(t, zap.WarnLevel, all[0].Level)
	assert.Equal(t, "request", all[1].Message)
}

// BenchmarkRequest measures the middleware (trace id, op stats, log line)
// against a bare handler; the hub budget is 80 ms per request.
func BenchmarkRequest(b *testing.B) {
	for _, withMW := range []bool{false, true} {
		name := "bare"
		if withMW {
			name = "middleware"
		}
		b.Run(name, func(b *testing.B) {
			app := fiber.New()
			if withMW {
				app.Use(New(zap.NewNop(), nil))
			}
			app.Get("/x", func(c fiber.Ctx) error { return c.SendStatus(200) })
			req := httptest.NewRequest("GET", "/x", nil)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				resp, err := app.Test(req, dockertool.RequestLimit)
				if err != nil {
					b.Fatal(err)
				}
				_ = resp.Body.Close()
			}
		})
	}
}
