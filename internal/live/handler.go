package live

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// DefaultHeartbeat keeps proxies (Caddy, load balancers) from closing an
// idle stream; they typically cut after 30-60 s of silence.
const DefaultHeartbeat = 25 * time.Second

// retryHint is what the browser waits before reconnecting, in ms.
const retryHint = 3000

// Handler serves GET /events/stream. It is registered on the protected
// group only, and "/events" is not in the API-token path allowlist, so only
// a browser session reaches it.
type Handler struct {
	hub       *Hub
	heartbeat time.Duration
	log       *zap.Logger
	// visible says whether the tenant's task id may be seen under ctx's area
	// scope (the task service's scoped lookup). nil = nothing to filter.
	visible TaskVisibility
}

// TaskVisibility reports whether the task may be seen by the request whose
// context (tenant and area scope) is ctx.
type TaskVisibility func(ctx context.Context, taskID string) bool

// visibilityTTL is how long one answer is reused inside a stream, so a burst
// of events about one task costs one lookup, while a task moved to another
// area stops (or starts) being shown within a minute.
const visibilityTTL = time.Minute

// visibilityTimeout bounds one lookup so a slow database cannot stall the
// stream's writer.
const visibilityTimeout = 2 * time.Second

// WithTaskVisibility turns on the area filter of an area-limited session's
// stream: events naming a task outside its areas are not sent, so the ids of
// out-of-area tasks do not leak (HERO-264).
func (h *Handler) WithTaskVisibility(v TaskVisibility) *Handler {
	h.visible = v
	return h
}

// NewHandler creates the handler.
func NewHandler(hub *Hub, log *zap.Logger) *Handler {
	return &Handler{hub: hub, heartbeat: DefaultHeartbeat, log: log}
}

// WithHeartbeat overrides the heartbeat interval (tests).
func (h *Handler) WithHeartbeat(d time.Duration) *Handler {
	h.heartbeat = d
	return h
}

// RegisterRoutes registers the stream on the protected router.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/events/stream", h.stream)
}

func (h *Handler) stream(c fiber.Ctx) error {
	tid := tenant.Get(c.Context())
	sub, err := h.hub.Subscribe(tid)
	switch {
	case errors.Is(err, ErrTooManyStreams):
		return errx.Conflict("too many open live streams; close another tab")
	case err != nil:
		return errx.Internal("live updates unavailable").Wrap(err)
	}

	c.Set(fiber.HeaderContentType, "text/event-stream")
	// no-transform stops Caddy's compression from buffering the stream;
	// X-Accel-Buffering does the same for nginx-style proxies.
	c.Set(fiber.HeaderCacheControl, "no-cache, no-transform")
	c.Set(fiber.HeaderConnection, "keep-alive")
	c.Set("X-Accel-Buffering", "no")

	// The request context is recycled once this handler returns, so the
	// stream gets its own: same tenant and area scope, no request values.
	allow := h.allowFunc(tid, areascope.From(c.Context()))
	return c.SendStreamWriter(func(w *bufio.Writer) {
		defer sub.Close()
		h.pump(w, sub, allow)
	})
}

// pump writes until the client leaves (a write fails), the hub drops the
// stream, or shutdown closes it.
func (h *Handler) pump(w *bufio.Writer, sub *Subscription, allow func(Message) bool) {
	// The comment line makes the first flush immediate so the browser fires
	// "open" without waiting for the first event.
	if !write(w, fmt.Sprintf("retry: %d\n: connected\n\n", retryHint)) {
		return
	}
	tick := time.NewTicker(h.heartbeat)
	defer tick.Stop()
	for {
		select {
		case m := <-sub.C:
			if !allow(m) {
				continue
			}
			if !write(w, format(m)) {
				return
			}
		case <-tick.C:
			// A named event, not a comment: comments are invisible to the browser's
			// EventSource, and the page's watchdog (app.js) needs to see the heartbeat
			// to notice a half-open connection (sleep, proxy) that never reports an error.
			if !write(w, "event: ping\ndata: 1\n\n") {
				return
			}
		case <-sub.Done():
			return
		}
	}
}

// allowFunc returns the per-message filter of one stream. Without an area
// scope (or without a visibility check wired) everything passes. With one,
// a message whose Data is a task id passes only when that task is visible;
// messages without data (gtd-changed) carry no task id and pass.
func (h *Handler) allowFunc(tid string, sc *areascope.Scope) func(Message) bool {
	if sc == nil || h.visible == nil {
		return func(Message) bool { return true }
	}
	base := areascope.With(tenant.Set(context.Background(), tid), sc)
	type verdict struct {
		ok      bool
		expires time.Time
	}
	cache := map[string]verdict{}
	return func(m Message) bool {
		if m.Event == EventRoomLine {
			// Data is a room name, not a task id: the visibility check cannot
			// judge it, so an area-limited stream gets no room pushes (its
			// panels refresh on the freshness dot) rather than leak names.
			return false
		}
		if m.Data == "" {
			return true
		}
		now := utc.Now()
		if v, hit := cache[m.Data]; hit && now.Before(v.expires) {
			return v.ok
		}
		ctx, cancel := context.WithTimeout(base, visibilityTimeout)
		defer cancel()
		ok := h.visible(ctx, m.Data)
		if len(cache) > 1000 {
			clear(cache) // bounded: a long stream sees many task ids
		}
		cache[m.Data] = verdict{ok: ok, expires: now.Add(visibilityTTL)}
		return ok
	}
}

// format renders one SSE frame. Event names are constants and Data is a hex
// task id, so there is nothing to escape; a newline in Data would break the
// frame, hence the guard.
func format(m Message) string {
	return fmt.Sprintf("event: %s\ndata: %s\n\n", m.Event, sanitizeLine(m.Data))
}

func sanitizeLine(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r != '\n' && r != '\r' {
			out = append(out, r)
		}
	}
	return string(out)
}

// write sends and flushes; false means the client is gone.
func write(w *bufio.Writer, s string) bool {
	if _, err := w.WriteString(s); err != nil {
		return false
	}
	return w.Flush() == nil
}
