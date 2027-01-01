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
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

const (
	inAreaID  = "aaaaaaaaaaaaaaaaaaaaaaaa"
	outAreaID = "bbbbbbbbbbbbbbbbbbbbbbbb"
	testKeyID = "cccccccccccccccccccccccc"
)

// An area-limited session's stream never names a task outside its areas (HERO-264).
func TestHandler_Stream_AreaScopedSessionOnlyGetsVisibleTasks(t *testing.T) {
	hub := NewHub(0, 0, nil)
	var sawScope bool
	h := NewHandler(hub, nil).WithHeartbeat(time.Hour).WithTaskVisibility(func(ctx context.Context, id string) bool {
		sawScope = areascope.From(ctx) != nil && tenant.Get(ctx) == "t1"
		return id == inAreaID
	})
	mine, foreign := bson.NewObjectID(), bson.NewObjectID()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		ctx := tenant.Set(c.Context(), "t1")
		c.SetContext(areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{mine}}))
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
		hub.TaskPanel("t1", outAreaID, "comments")
		hub.TaskPanel("t1", inAreaID, "comments")
		hub.Publish("t1", Message{Event: EventSettingsTestReady, Data: testKeyID})
		hub.Publish("t1", Message{Event: EventSpendChanged, Data: foreign.Hex()})
		hub.Publish("t1", Message{Event: EventOrchestratorChanged, Data: mine.Hex()})
		hub.Publish("t1", Message{Event: EventSpendChanged, Data: mine.Hex()})
		hub.Publish("t1", Message{Event: EventRoutesChanged, Data: foreign.Hex()})
		hub.Publish("t1", Message{Event: EventProjectChanged, Data: foreign.Hex()})
		hub.Publish("t1", Message{Event: EventProjectChanged, Data: mine.Hex()})
		hub.Publish("t1", Message{Event: EventGTDChanged})
		time.Sleep(60 * time.Millisecond)
		ctx, cancel := contextWithTimeout()
		defer cancel()
		_ = hub.Close(ctx)
	}()

	resp, err := app.Test(httptest.NewRequest("GET", "/events/stream", nil), fiber.TestConfig{Timeout: 30 * time.Second})
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	s := string(body)
	assert.Contains(t, s, "event: task-changed\ndata: "+inAreaID)
	assert.Contains(t, s, "event: task-panel\ndata: "+inAreaID+" comments")
	assert.Contains(t, s, "event: gtd-changed")
	assert.Contains(t, s, "event: settings-test-ready\ndata: "+testKeyID, "a settings test would wait for ever")
	assert.NotContains(t, s, outAreaID)
	assert.Contains(t, s, "event: spend-changed\ndata: "+mine.Hex())
	assert.Contains(t, s, "event: orchestrator-changed\ndata: "+mine.Hex())
	assert.Contains(t, s, "event: project-changed\ndata: "+mine.Hex())
	assert.NotContains(t, s, foreign.Hex())
	assert.True(t, sawScope, "the check ran with the session's tenant and area scope")
}
