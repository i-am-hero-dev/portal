package live

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Sessions that see different numbers never share a recount.
func TestCountsKey_SeparatesWhatTheNumbersDependOn(t *testing.T) {
	base := tenant.Set(context.Background(), "t1")
	scoped := areascope.With(base, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{bson.NewObjectID()}})
	assert.Equal(t, countsKey(base), countsKey(tenant.Set(context.Background(), "t1")))
	assert.NotEqual(t, countsKey(base), countsKey(tenant.Set(context.Background(), "t2")))
	assert.NotEqual(t, countsKey(base), countsKey(scoped))
	assert.NotEqual(t, countsKey(base), countsKey(areascope.WithFocus(base, "Work")))
}

// The counts of a person's tabs outlive the request of the first one: the focus
// it named stays, whatever the next request leaves in that memory.
func TestStreamContext_KeepsNothingOfTheRequestBuffer(t *testing.T) {
	cookie := []byte("Work")
	ctx := streamContext(areascope.WithFocus(tenant.Set(context.Background(), "t1"), unsafe.String(&cookie[0], len(cookie))))
	copy(cookie, "Home")
	assert.Equal(t, "Work", areascope.Focus(ctx))
}

// A due time or a defer that passes is no write, so nothing announces it: the
// pages hear of it with the new numbers, and that costs no further recount.
func TestStream_ADatePasses(t *testing.T) {
	hub := NewHub(0, 0, nil)
	var calls atomic.Int32
	var soon time.Time // after the first count began, however late that is: else its numbers know the date
	h := NewHandler(hub, nil).WithCounts(func(context.Context) (Counts, error) {
		if calls.Add(1) == 1 {
			soon = utc.Now().Add(100 * time.Millisecond)
			return Counts{Data: `{"overdue":0}`, Next: soon}, nil
		}
		return Counts{Data: `{"overdue":1}`, Passed: soon, Next: utc.Now().Add(time.Hour)}, nil
	})
	out := readUntil(t, h, "event: gtd-changed\n", 2*countsDebounce) // a further recount would follow by then
	assert.Equal(t, 1, strings.Count(out, "event: gtd-changed\n"), out)
	require.Contains(t, out, `{"overdue":1}`)
	assert.Less(t, strings.Index(out, `{"overdue":1}`), strings.Index(out, "event: gtd-changed"), "the numbers come first")
	assert.EqualValues(t, 2, calls.Load(), "one recount for the date")
}

// The stream opens late, and a date has passed since the page was read: the
// first numbers already know it, the lists do not.
func TestStream_ADatePassedBeforeItOpened(t *testing.T) {
	passed := utc.Now().Add(-time.Minute)
	since := func(d time.Duration) string {
		return "/events/stream?since=" + strconv.FormatInt(passed.Add(d).UnixMilli(), 10)
	}
	for name, tc := range map[string]struct {
		url  string
		news int
	}{
		"page read before it": {since(-time.Second), 1},
		"page read after it":  {since(time.Second), 0},
		"no time given":       {"/events/stream", 0},
		"not a time":          {"/events/stream?since=x", 0},
	} {
		t.Run(name, func(t *testing.T) {
			hub := NewHub(0, 0, nil)
			h := NewHandler(hub, nil).WithCounts(func(context.Context) (Counts, error) {
				return Counts{Data: "{}", Passed: passed, Next: utc.Now().Add(time.Hour)}, nil
			})
			// A change follows: the date is told once all the same.
			change := func() {
				time.Sleep(50 * time.Millisecond)
				hub.Publish("t1", Message{Event: EventTaskChanged, Data: strings.Repeat("a", 24)})
				h.groups.mu.Lock()
				defer h.groups.mu.Unlock()
				for _, g := range h.groups.m {
					g.touch()
				}
			}
			out := readStream(t, tc.url, streamApp(h), hub, change, 600*time.Millisecond)
			assert.Equal(t, 2, strings.Count(out, "event: counts\n"), out)
			assert.Equal(t, tc.news, strings.Count(out, "event: gtd-changed\n"), out)
		})
	}
}

// A page that joins an open group gets the numbers of the last recount, and
// hears of a date that they know and its lists do not.
func TestCountsGroup_AResultKnowsWhatPassed(t *testing.T) {
	now := utc.Now()
	passed := now.Add(-time.Minute)
	next, fail := Counts{Data: "{}", Passed: passed, Next: now.Add(time.Hour)}, error(nil)
	g := &countsGroup{ctx: context.Background(), counts: func(context.Context) (Counts, error) { return next, fail }, log: zap.NewNop(), drop: func() {}, members: map[*countsMember]struct{}{}}
	first := newCountsMember()
	g.members[first] = struct{}{}
	defer g.leave(first)
	g.recount()

	late := g.add()
	defer g.leave(late)
	stale, told := (<-late.ch).staleBefore(passed.Add(-time.Second))
	require.True(t, stale)
	require.False(t, told.Before(now), "everything up to the recount is told")

	// A recount that fails when the next date passes swallows nothing.
	next.Passed, fail = now.Add(time.Second), errors.New("no database")
	<-first.ch
	g.recount()
	require.Empty(t, first.ch)
	fail = nil
	g.recount()
	stale, _ = (<-first.ch).staleBefore(now)
	require.True(t, stale)
}
