package live

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/tenant"
)

func streamApp(h *Handler, tenantID string) *fiber.App {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), tenantID))
		return c.Next()
	})
	h.RegisterRoutes(app)
	return app
}

func TestHandler_Stream_SendsRetryEventAndHeartbeat(t *testing.T) {
	hub := NewHub(0, 0, nil)
	h := NewHandler(hub, nil).WithHeartbeat(10 * time.Millisecond)
	app := streamApp(h, "t1")

	go func() { // publish once the stream is open, then end it
		for i := 0; i < 100; i++ {
			hub.mu.Lock()
			n := len(hub.subs["t1"])
			hub.mu.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		hub.Publish("t1", Message{Event: EventAgentActivity, Data: hexID})
		hub.Publish("t2", Message{Event: EventAgentActivity, Data: "other-tenant"})
		time.Sleep(60 * time.Millisecond) // a few heartbeats
		ctx, cancel := contextWithTimeout()
		defer cancel()
		_ = hub.Close(ctx)
	}()

	resp, err := app.Test(httptest.NewRequest("GET", "/events/stream", nil), fiber.TestConfig{Timeout: 3 * time.Second})
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))
	assert.Contains(t, resp.Header.Get("Cache-Control"), "no-transform")

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	s := string(body)
	assert.Contains(t, s, "retry: 3000")
	assert.Contains(t, s, "event: agent-activity\ndata: "+hexID+"\n\n")
	assert.Contains(t, s, "event: ping")
	assert.NotContains(t, s, "other-tenant")
}

func TestHandler_Stream_TooManyStreams(t *testing.T) {
	hub := NewHub(1, 0, nil)
	_, err := hub.Subscribe("t1")
	require.NoError(t, err)
	app := streamApp(NewHandler(hub, nil), "t1")
	app.Use(func(c fiber.Ctx) error { return c.Next() })

	resp, err := app.Test(httptest.NewRequest("GET", "/events/stream", nil))
	require.NoError(t, err)
	// Without the hub error handler errx maps to 500 in a bare app; the
	// stream must in any case not be opened.
	assert.NotEqual(t, "text/event-stream", resp.Header.Get("Content-Type"))
}

func contextWithTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), time.Second)
}
