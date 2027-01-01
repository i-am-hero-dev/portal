package mcpserver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver/toollists"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

const guideCall = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"guide","arguments":{"topic":"review"}}}`

// hubOf is a hub of one build, for the session named in the X-Session header.
func hubOf(t *testing.T, lists ToolLists, build string, more ...func(*Server)) *fiber.App {
	t.Helper()
	s := fullServer(t).WithToolNews(lists, build)
	for _, f := range more {
		f(s)
	}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		id := "token1"
		if v := c.Get("X-Session"); v != "" {
			id += "#" + v
		}
		c.SetContext(actor.Set(tenant.Set(c.Context(), "tenant1"), actor.Actor{ID: id, Type: actor.TypeAgent}))
		return c.Next()
	})
	s.RegisterRoutes(app)
	return app
}

func newLists(t *testing.T) (*toollists.Redis, *miniredis.Miniredis) {
	t.Helper()
	m := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: m.Addr()})
	t.Cleanup(func() { assert.NoError(t, rdb.Close()) })
	return toollists.NewRedis(rdb), m
}

func askHub(t *testing.T, app *fiber.App, session, accept, body string) (contentType, answer string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", accept)
	req.Header.Set("X-Session", session)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.Header.Get("Content-Type"), string(raw)
}

const bothKinds = "application/json, text/event-stream"

func told(t *testing.T, app *fiber.App, session string) bool {
	t.Helper()
	kind, answer := askHub(t, app, session, bothKinds, guideCall)
	assert.Contains(t, answer, `"id":7`, "the call itself is answered")
	news := strings.Contains(answer, "notifications/tools/list_changed")
	assert.Equal(t, news, strings.HasPrefix(kind, "text/event-stream"))
	return news
}

// A session connected to the hub of build A stays open while the hub of build B,
// with one more tool, takes over.
func TestToolNews_ANewBuildTellsARunningSession(t *testing.T) {
	t.Parallel()
	lists, _ := newLists(t)
	a := hubOf(t, lists, "aaaa")
	b := hubOf(t, lists, "bbbb", func(s *Server) {
		mcp.AddTool(s.mcp, &mcp.Tool{Name: "brand_new"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{}, nil, nil
		})
	})
	_, list := askHub(t, a, "s1", bothKinds, listTools)
	assert.NotContains(t, list, `"brand_new"`)
	assert.False(t, told(t, a, "s1"), "it has the tools of this build")

	kind, answer := askHub(t, b, "s1", bothKinds, guideCall)
	assert.Equal(t, "text/event-stream", kind)
	events := strings.Split(strings.TrimSuffix(answer, "\n\n"), "\n\n")
	require.Len(t, events, 2)
	assert.Equal(t, "event: message\ndata: "+toolsChanged, events[0])
	assert.True(t, strings.HasPrefix(events[1], `event: message`+"\n"+`data: {"jsonrpc":"2.0","id":7,"result":`), events[1])

	_, list = askHub(t, b, "s1", bothKinds, listTools)
	assert.Contains(t, list, `"brand_new"`)
	assert.False(t, told(t, b, "s1"), "it has read them")
}

func TestToolNews_ASessionFromBefore(t *testing.T) {
	t.Parallel()
	lists, _ := newLists(t)
	app := hubOf(t, lists, "bbbb")
	assert.True(t, told(t, app, "s1"))
	assert.False(t, told(t, app, ""), "a client without a name of its own")
}

func TestToolNews_ToldAgainOnlyLater(t *testing.T) {
	t.Parallel()
	lists, clock := newLists(t)
	app := hubOf(t, lists, "bbbb")
	assert.True(t, told(t, app, "s1"))
	assert.False(t, told(t, app, "s1"))
	assert.True(t, told(t, app, "s2"), "another session of the token")
	clock.FastForward(toldAgainAfter + time.Second)
	assert.True(t, told(t, app, "s1"))
	_, _ = askHub(t, app, "s1", bothKinds, listTools)
	clock.FastForward(toldAgainAfter + time.Second)
	assert.False(t, told(t, app, "s1"))
}

func TestToolNews_CallsAtTheSameTimeAreToldOnce(t *testing.T) {
	t.Parallel()
	lists, _ := newLists(t)
	app := hubOf(t, lists, "bbbb")
	var yes atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if told(t, app, "s1") {
				yes.Add(1)
			}
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, yes.Load())
}

func TestToolNews_ARefusedListIsNotRead(t *testing.T) {
	t.Parallel()
	lists, _ := newLists(t)
	app := hubOf(t, lists, "bbbb")
	_, answer := askHub(t, app, "s1", bothKinds, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"cursor":"no such page"}}`)
	require.Contains(t, answer, `"error"`)
	assert.True(t, told(t, app, "s1"))
}

func TestTakesStream(t *testing.T) {
	t.Parallel()
	for accept, want := range map[string]bool{
		bothKinds: true, "text/event-stream;q=0.1": true, "Text/Event-Stream; Q=1": true, "application/json;q=0, text/event-stream": true,
		"": false, "*/*": false, "application/json": false, "text/event-streams": false, "text/event-stream;q=0": false,
		"text/event-stream; q=0.000": false, "text/event-stream;q=x": false, "application/json, text/event-stream;q=0": false,
	} {
		assert.Equal(t, want, takesStream(accept), accept)
	}
}

func TestToolNews_OnlyAGoodAnswerCarriesIt(t *testing.T) {
	t.Parallel()
	lists, _ := newLists(t)
	app := hubOf(t, lists, "bbbb")
	for name, c := range map[string]struct{ accept, body string }{
		"no call":         {bothKinds, `{"jsonrpc":"2.0","id":7,"method":"ping"}`},
		"a batch":         {bothKinds, "[" + guideCall + "]"},
		"takes no stream": {"application/json", guideCall},
		"refuses streams": {"application/json, text/event-stream;q=0", guideCall},
	} {
		_, answer := askHub(t, app, "s1", c.accept, c.body)
		assert.NotContains(t, answer, "list_changed", name)
	}
	assert.True(t, told(t, app, "s1"), "none of them used the turn up")
}
