package live

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// countsRetry is how long a failed recount waits before the next try.
const countsRetry = time.Minute

// countsGroup is every open stream that sees the same numbers: the same
// tenant, area scope, focus and person. The group recounts once per burst of
// changes (and at the next time boundary) and hands the result to each of its
// streams, so ten tabs cost one recount, not ten.
type countsGroup struct {
	key    string
	ctx    context.Context // tenant, scope, focus and person of the group
	counts CountsFunc
	log    *zap.Logger
	drop   func() // removes the group from its registry once it is empty

	calc sync.Mutex // one recount at a time

	mu        sync.Mutex
	members   map[*countsMember]struct{}
	last      countsResult // the latest result, good while valid
	valid     bool
	pending   bool // a recount is armed and has not started yet
	computing bool // a recount is running; a stream that joins gets its result
	gen       int  // bumped by every change; a result is good only if no change came while it was computed
	debounce  *time.Timer
	boundary  *time.Timer
}

// countsResult is one recount and when it began.
type countsResult struct {
	Counts
	at time.Time
}

// staleBefore says whether lists read at the time seen may be out of date: a date
// passed since (a due time, a defer, midnight). Nothing was written then, so no
// change was announced, and the page has to be told. It also returns the time
// that the page is told of everything up to.
func (r countsResult) staleBefore(seen time.Time) (stale bool, told time.Time) {
	stale = r.Passed.After(seen)
	for _, t := range []time.Time{r.at, r.Passed} {
		if t.After(seen) {
			seen = t
		}
	}
	return stale, seen
}

// countsMember is one stream's inbox of results: it holds only the newest.
type countsMember struct{ ch chan countsResult }

func newCountsMember() *countsMember { return &countsMember{ch: make(chan countsResult, 1)} }

func (m *countsMember) put(r countsResult) {
	select {
	case <-m.ch: // an unread older result is replaced
	default:
	}
	m.ch <- r
}

// countsKey names what the numbers depend on: the tenant, the area scope,
// the focus and the signed-in person.
func countsKey(ctx context.Context) string {
	var b strings.Builder
	b.WriteString(tenant.Get(ctx))
	b.WriteString("|")
	if sc := areascope.From(ctx); sc != nil {
		areas := make([]string, 0, len(sc.Areas))
		for _, a := range sc.Areas {
			areas = append(areas, strings.ToLower(a))
		}
		sort.Strings(areas)
		ids := make([]string, 0, len(sc.ProjectIDs))
		for _, id := range sc.ProjectIDs {
			ids = append(ids, id.Hex())
		}
		sort.Strings(ids)
		b.WriteString("scope:" + strings.Join(areas, ",") + ":" + strings.Join(ids, ","))
	}
	b.WriteString("|" + areascope.Focus(ctx) + "|" + actor.Person(ctx))
	return b.String()
}

// countsGroups are the open groups of one handler.
type countsGroups struct {
	mu sync.Mutex
	m  map[string]*countsGroup
}

// join adds a stream to the group of its session, making the group when it
// is the first. A group that already has a good result gives it right away;
// otherwise a recount starts now.
func (gs *countsGroups) join(ctx context.Context, f CountsFunc, log *zap.Logger) (*countsGroup, *countsMember) {
	key := countsKey(ctx)
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if gs.m == nil {
		gs.m = map[string]*countsGroup{}
	}
	g := gs.m[key]
	if g == nil {
		g = &countsGroup{key: key, ctx: streamContext(ctx), counts: f, log: log, members: map[*countsMember]struct{}{}}
		g.drop = func() {
			gs.mu.Lock()
			defer gs.mu.Unlock()
			if gs.m[key] == g {
				delete(gs.m, key)
			}
		}
		gs.m[key] = g
	}
	return g, g.add()
}

func (g *countsGroup) add() *countsMember {
	m := newCountsMember()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.members[m] = struct{}{}
	if g.valid {
		m.put(g.last)
	} else if !g.pending && !g.computing {
		g.armLocked(0) // nothing is on the way: count now
	}
	return m
}

// leave removes a stream; the last one out stops the group.
func (g *countsGroup) leave(m *countsMember) {
	g.mu.Lock()
	delete(g.members, m)
	empty := len(g.members) == 0
	if empty {
		for _, t := range []*time.Timer{g.debounce, g.boundary} {
			if t != nil {
				t.Stop()
			}
		}
	}
	g.mu.Unlock()
	if empty {
		g.drop()
	}
}

// touch says the numbers may have changed: the result is no longer good and
// a recount follows once the burst is over. Every stream of the group calls
// it for the same change; the timer reset makes that one recount.
func (g *countsGroup) touch() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.valid = false
	g.gen++
	g.armLocked(countsDebounce)
}

// armLocked starts (or restarts) the recount timer; g.mu is held.
func (g *countsGroup) armLocked(d time.Duration) {
	g.pending = true
	if g.debounce == nil {
		g.debounce = time.AfterFunc(d, g.recount)
		return
	}
	g.debounce.Reset(d)
}

// recount computes the numbers once and hands them to every stream.
func (g *countsGroup) recount() {
	g.calc.Lock()
	defer g.calc.Unlock()
	g.mu.Lock()
	if len(g.members) == 0 {
		g.mu.Unlock()
		return
	}
	gen := g.gen
	g.pending, g.computing = false, true
	g.mu.Unlock()

	ctx, cancel := context.WithTimeout(g.ctx, countsTimeout)
	defer cancel()
	at := utc.Now()
	c, err := g.counts(ctx)

	g.mu.Lock()
	defer g.mu.Unlock()
	g.computing = false
	if err != nil {
		logctx.L(ctx, g.log).Warn("live: counts", zap.Error(err)) // the pages keep their numbers meanwhile
		c.Next = utc.Now().Add(countsRetry)
	} else {
		r := countsResult{Counts: c, at: at}
		if g.gen == gen {
			g.last, g.valid = r, true
		}
		for m := range g.members {
			m.put(r)
		}
	}
	d := max(c.Next.Sub(utc.Now()), time.Second) + 200*time.Millisecond
	if g.boundary == nil {
		g.boundary = time.AfterFunc(d, g.recount)
	} else {
		g.boundary.Reset(d)
	}
}
