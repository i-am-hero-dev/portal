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

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

const (
	inAreaID  = "aaaaaaaaaaaaaaaaaaaaaaaa"
	outAreaID = "bbbbbbbbbbbbbbbbbbbbbbbb"
)

// An area-limited session's stream never names a task outside its areas (HERO-264).
func TestHandler_Stream_AreaScopedSessionOnlyGetsVisibleTasks(t *testing.T) {
	hub := NewHub(0, 0, nil)
	var sawScope bool
	h := NewHandler(hub, nil).WithHeartbeat(time.Hour).WithTaskVisibility(func(ctx context.Context, id string) bool {
		sawScope = areascope.From(ctx) != nil && tenant.Get(ctx) == "t1"
		return id == inAreaID
	})
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		ctx := tenant.Set(c.Context(), "t1")
		c.SetContext(areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}}))
		return c.Next()
	})
	h.RegisterRoutes(app)

	go func() {
		for i := 0; i < 100; i++ {
			hub.mu.Lock()
			n := len(hub.subs["t1"])
			hub.mu.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		hub.Publish("t1", Message{Event: EventTaskChanged, Data: outAreaID})
		hub.Publish("t1", Message{Event: EventTaskChanged, Data: inAreaID})
		hub.Publish("t1", Message{Event: EventGTDChanged})
		time.Sleep(60 * time.Millisecond)
		ctx, cancel := contextWithTimeout()
		defer cancel()
		_ = hub.Close(ctx)
	}()

	resp, err := app.Test(httptest.NewRequest("GET", "/events/stream", nil), fiber.TestConfig{Timeout: 3 * time.Second})
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	s := string(body)
	assert.Contains(t, s, "event: task-changed\ndata: "+inAreaID)
	assert.Contains(t, s, "event: gtd-changed")
	assert.NotContains(t, s, outAreaID)
	assert.True(t, sawScope, "the check ran with the session's tenant and area scope")
}
