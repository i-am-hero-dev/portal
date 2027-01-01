package runnercli

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// hungHub answers the first `answers` reports and then none until their context ends.
type hungHub struct{ sent, flying atomic.Int32 }

func (h *hungHub) script(answers int32) hubScript {
	return hubScript{report: func(ctx context.Context, _ string, _ *proto.Report) (*proto.ReportReply, error) {
		h.flying.Add(1)
		defer h.flying.Add(-1)
		if h.sent.Add(1) <= answers {
			return &proto.ReportReply{}, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
}

// The reports and the box share one deadline: a second full wait would pass the tolerance.
func TestWarmGivesWay_AHungReportDoesNotLengthenTheWait(t *testing.T) {
	t.Parallel()
	const tolerance = 1500 * time.Millisecond
	for name, c := range map[string]struct {
		answers int32
		stays   bool
		limit   time.Duration
	}{
		"the first one, the box stays":     {0, true, 2 * time.Second},
		"a later one, the box stays":       {1, true, 2 * time.Second},
		"the first one, the box ends soon": {0, false, time.Minute},
		"a later one, the box ends late":   {1, false, time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWarmRig(t, true)
			r.l.Beat, r.l.warmWait = time.Millisecond, c.limit
			h := &hungHub{}
			r.l.Hub = hubMock(t, h.script(c.answers))
			wait := r.l.makeRoom(context.Background(), &proto.Run{ID: warmRunA, LeaseEpoch: 1})
			r.l.mu.Lock()
			deadline := r.l.warm.deadline
			r.l.mu.Unlock()
			done := make(chan time.Time, 1)
			go func() { wait(); done <- utc.Now() }() // stamped by the waiter, not by who looks later
			require.Eventually(t, func() bool { return h.sent.Load() > c.answers }, 10*time.Second, time.Millisecond)
			from := deadline
			if !c.stays {
				from = utc.Now()
				r.box.release <- struct{}{} // the box ends while that report hangs
			}
			var ended time.Time
			select {
			case ended = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("the run still waits")
			}
			require.False(t, ended.Before(from), "it went on before the box ended or the deadline passed")
			require.Less(t, ended.Sub(from), tolerance, "not long after it")
			require.Zero(t, h.flying.Load())
			require.Greater(t, h.sent.Load(), c.answers, "a report did hang")
			sent := h.sent.Load()
			time.Sleep(10 * time.Millisecond)
			require.Equal(t, sent, h.sent.Load(), "no report after the wait")
		})
	}
}

// The warm-up can give up just before a run asks: its end is not a removed box.
func TestWarmGivesWay_AWarmUpThatGaveUpStillWarns(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, false)
	r.l.stopWarm("test").wait()
	stop := make(chan struct{})
	r.l.WarmGoCache = func(context.Context) []MirrorResult {
		<-stop
		return []MirrorResult{{BoxStays: true}}
	}
	r.l.warmNotBefore = time.Time{}
	r.l.Work.warmDue.Store(true)
	require.True(t, r.l.warmIfDue(context.Background()))
	stopped := r.l.stopWarm("run " + warmRunA)
	close(stop)
	stopped.wait()
	require.Equal(t, 1, r.logged("the container of the go cache warm-up still runs"))
}
