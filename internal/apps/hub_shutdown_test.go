package apps

import (
	"context"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// recorder collects the order things happen in, from several goroutines.
type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) add(s string) {
	r.mu.Lock()
	r.events = append(r.events, s)
	r.mu.Unlock()
}

func (r *recorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

// serve starts app on a free port and returns its base URL.
func serve(t *testing.T, app *fiber.App) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = app.Listener(ln) }() //nolint:errcheck // returns when the test shuts the app down
	require.Eventually(t, func() bool {
		c, dErr := net.Dial("tcp", ln.Addr().String())
		if dErr != nil {
			return false
		}
		return c.Close() == nil
	}, 15*time.Second, 10*time.Millisecond)
	return "http://" + ln.Addr().String()
}

// The order a deploy needs: waiting requests are released first, the open
// request finishes, then lastSeen is flushed, then the clients close and
// Redis last, each once, however the wiring registered them.
func TestShutdownPlan_RunsInDependencyOrderAfterTheLastRequest(t *testing.T) {
	log := zap.NewNop()
	app := fiber.New()
	rec := &recorder{}
	release := make(chan struct{})
	inHandler := make(chan struct{})

	app.Use(planFor(app, log).track)
	app.Get("/slow", func(c fiber.Ctx) error {
		close(inHandler)
		<-release // a long poll: ends only when the stop step releases it
		rec.add("request finished")
		return c.SendString("ok")
	})
	// Registered in the wrong order on purpose: Redis first.
	onShutdown(app, log, phaseData, "redis", func() error { rec.add("redis closed"); return nil })
	onShutdown(app, log, phaseClients, "publisher", func() error { rec.add("publisher closed"); return nil })
	onShutdown(app, log, phaseFlush, "lastSeen", func() error { rec.add("lastSeen flushed"); return nil })
	onShutdown(app, log, phaseStopIntake, "release", func() error { rec.add("long polls released"); close(release); return nil })

	base := serve(t, app)
	done := make(chan struct{})
	go func() {
		defer close(done)
		resp, err := http.Get(base + "/slow") //nolint:gosec,noctx // test URL on loopback
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-inHandler

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, app.ShutdownWithContext(ctx))
	<-done

	require.Equal(t, []string{
		"long polls released", "request finished", "lastSeen flushed", "publisher closed", "redis closed",
	}, rec.list())
}

// A step that hangs is named in the log and does not hold back the next ones.
func TestShutdownPlan_AStuckStepIsLoggedAndSkipped(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	app := fiber.New()
	p := planFor(app, zap.New(core))
	p.timeout = 50 * time.Millisecond
	rec := &recorder{}
	block := make(chan struct{})
	defer close(block)
	onShutdown(app, zap.New(core), phaseFlush, "stuck flush", func() error { <-block; return nil })
	onShutdown(app, zap.New(core), phaseData, "redis", func() error { rec.add("redis closed"); return nil })

	base := serve(t, app)
	require.NotEmpty(t, base)
	require.NoError(t, app.ShutdownWithContext(context.Background()))

	require.Empty(t, rec.list(), "a hung step may still use Redis: it is not closed")
	require.Len(t, logs.FilterMessage("not closing: a request or step is still running and may use it").All(), 1)
	entries := logs.FilterMessage("shutdown step still running, moving on").All()
	require.Len(t, entries, 1)
	require.Equal(t, "stuck flush", entries[0].ContextMap()["step"])
}

// A shutdown that passes its deadline names the requests it was waiting for,
// without a link token in them, and does not close Redis or the clients under
// them.
func TestShutdownPlan_DeadlineLogsTheOpenRequests(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	log := zap.New(core)
	app := fiber.New()
	rec := &recorder{}
	inHandler := make(chan struct{})
	release := make(chan struct{})
	app.Use(planFor(app, log).track)
	app.Get("/hold/:token", func(c fiber.Ctx) error {
		close(inHandler)
		<-release
		return c.SendString("ok")
	})
	onShutdown(app, log, phaseFlush, "lastSeen", func() error { rec.add("lastSeen flushed"); return nil })
	onShutdown(app, log, phaseClients, "publisher", func() error { rec.add("publisher closed"); return nil })
	onShutdown(app, log, phaseData, "redis", func() error { rec.add("redis closed"); return nil })

	base := serve(t, app)
	go func() {
		resp, err := http.Get(base + "/hold/0123456789abcdef0123456789abcdef") //nolint:gosec,noctx // loopback test URL
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-inHandler

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	require.Error(t, app.ShutdownWithContext(ctx))
	close(release)

	entries := logs.FilterMessage("shutdown did not drain: requests still open, closing anyway").All()
	require.Len(t, entries, 1)
	require.Equal(t, int64(1), entries[0].ContextMap()["GET /hold/:id"], "the token segment is cut")
	// The request is still running and may use Redis: flush what is safe, close nothing shared.
	require.Equal(t, []string{"lastSeen flushed"}, rec.list())
}

func TestSafePath(t *testing.T) {
	require.Equal(t, "/api/runner", safePath("/api/runner/v1/lease"))
	require.Equal(t, "/uploads/:id", safePath("/uploads/0123456789abcdef0123456789"))
	require.Equal(t, "/", safePath("/"))
}
