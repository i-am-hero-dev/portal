package live

import (
	"context"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Counts are the sidebar badges as the JSON data of a "counts" event. Passed is
// the last moment at which they changed without any write (a due date, a defer
// or a review date passing, midnight), Next the coming one.
type Counts struct {
	Data         string
	Passed, Next time.Time
}

// CountsFunc computes the badges. ctx carries the stream's tenant, area scope,
// focus and person.
type CountsFunc func(ctx context.Context) (Counts, error)

// countsDebounce collapses a burst of changes into one recount;
// countsTimeout bounds one recount.
const (
	countsDebounce = 300 * time.Millisecond
	countsTimeout  = 10 * time.Second
)

// WithCounts turns on the counts push of the stream: the page
// shows the numbers it gets here and no longer re-fetches the sidebar.
func (h *Handler) WithCounts(f CountsFunc) *Handler {
	h.counts = f
	return h
}

// pageTime reads the time the page was asked for (data-live-since, Unix
// milliseconds of this server). Without one the page is taken for a fresh one.
func pageTime(since string) time.Time {
	ms, err := strconv.ParseInt(since, 10, 64)
	if err != nil || ms <= 0 {
		return utc.Now()
	}
	return time.UnixMilli(ms).UTC()
}

// streamContext is a context for work done on behalf of a stream after the
// request is gone: it keeps the tenant, area scope and focus, the actor and
// the person, the trace id, and nothing else (the request context is recycled).
func streamContext(src context.Context) context.Context {
	ctx := tenant.Set(logctx.Detach(src), tenant.Get(src))
	if sc := areascope.From(src); sc != nil {
		ctx = areascope.With(ctx, sc)
	}
	// The focus comes from a cookie, and a cookie's text sits in the request's
	// buffer, which the next request overwrites.
	ctx = areascope.WithFocus(ctx, strings.Clone(areascope.Focus(src)))
	if a, ok := actor.Explicit(src); ok {
		ctx = actor.Set(ctx, a)
	}
	return actor.WithPerson(ctx, actor.Person(src))
}
