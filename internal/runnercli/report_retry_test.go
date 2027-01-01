package runnercli

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// reset ends the connection as a broken network does.
func reset(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	conn, _, err := w.(http.Hijacker).Hijack()
	if assert.NoError(t, err) {
		assert.NoError(t, conn.(*net.TCPConn).SetLinger(0))
		assert.NoError(t, conn.Close())
	}
}

// cut ends the connection in the middle of the answer.
func cut(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	w.Header().Set("Content-Length", "100")
	_, err := w.Write([]byte(`{"state"`))
	assert.NoError(t, err)
}

func TestConfirmLease_AgainWhenTheConnectionBreaks(t *testing.T) {
	t.Parallel()
	status := func(code int) func(*testing.T, http.ResponseWriter) {
		return func(_ *testing.T, w http.ResponseWriter) { w.WriteHeader(code) }
	}
	for name, c := range map[string]struct {
		answer func(*testing.T, http.ResponseWriter)
		broken int32 // how many calls get that answer
		calls  int32
		ok     bool
	}{
		"one reset":           {reset, 1, 2, true},
		"two resets":          {reset, 2, 3, true},
		"the hub is away":     {reset, 9, 3, false},
		"a cut answer":        {cut, 1, 2, true},
		"a proxy says 502":    {status(http.StatusBadGateway), 1, 2, true},
		"a proxy says 503":    {status(http.StatusServiceUnavailable), 1, 2, true},
		"a proxy says 504":    {status(http.StatusGatewayTimeout), 1, 2, true},
		"the hub refuses":     {status(http.StatusBadRequest), 1, 1, false},
		"the hub has a fault": {status(http.StatusInternalServerError), 1, 1, false},
		"the run is over":     {status(http.StatusNotFound), 1, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "7", r.Header.Get(proto.LeaseHeader))
				if calls.Add(1) <= c.broken {
					c.answer(t, w)
					return
				}
				_, err := w.Write([]byte(`{"state":"preparing"}`))
				assert.NoError(t, err)
			}))
			defer hub.Close()
			reply, err := NewClient(hub.URL, "paired").Readopt(t.Context(), "run", 7)
			assert.Equal(t, c.calls, calls.Load())
			if !c.ok {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, model.RunPreparing, reply.State)
		})
	}
}

func TestConfirmLease_NotAgainForACallerThatIsGone(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		cancel()
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer hub.Close()
	_, err := NewClient(hub.URL, "paired").Readopt(ctx, "run", 7)
	require.Error(t, err)
	assert.Equal(t, int32(1), calls.Load())
}

// A hub from before the numbers cannot tell a copy of a report from a new one, so
// there is no copy.
func TestReport_IsSentOnceToAnOldHub(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(*testing.T, http.ResponseWriter){
		"a reset":          reset,
		"a cut answer":     cut,
		"a proxy says 503": func(_ *testing.T, w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					_, err := w.Write([]byte(`{"state":"preparing"}`))
					assert.NoError(t, err)
					return
				}
				answer(t, w)
			}))
			defer hub.Close()
			c := NewClient(hub.URL, "paired")
			_, err := c.Readopt(t.Context(), "run", 7)
			require.NoError(t, err)
			_, err = c.Report(t.Context(), "run", &proto.Report{State: model.RunRunning})
			require.Error(t, err)
			assert.Equal(t, int32(2), calls.Load())
		})
	}
}

// countingHub applies reports by number, as the hub does, and answers with answer.
func countingHub(t *testing.T, last int64, answer func(w http.ResponseWriter, rep proto.Report, call int) bool) (c *Client, got func() []proto.Report) {
	t.Helper()
	var mu sync.Mutex
	var all []proto.Report
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rep proto.Report
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&rep)) {
			return
		}
		mu.Lock()
		all, last = append(all, rep), max(last, rep.Number)
		n, reply := len(all), proto.ReportReply{State: rep.State, Last: last}
		mu.Unlock()
		if answer == nil || !answer(w, rep, n) {
			assert.NoError(t, json.NewEncoder(w).Encode(reply))
		}
	}))
	t.Cleanup(hub.Close)
	return NewClient(hub.URL, "paired"), func() []proto.Report { mu.Lock(); defer mu.Unlock(); return slices.Clone(all) }
}

// The copy of a report has its number; the next report a higher one.
func TestReport_IsSentAgainWithItsNumber(t *testing.T) {
	t.Parallel()
	c, got := countingHub(t, 0, func(w http.ResponseWriter, _ proto.Report, call int) bool {
		if call == 2 {
			reset(t, w)
		}
		return call == 2
	})
	_, err := c.Readopt(t.Context(), "run", 7)
	require.NoError(t, err)
	for _, state := range []string{model.RunRunning, model.RunExited} {
		_, err = c.Report(t.Context(), "run", &proto.Report{State: state})
		require.NoError(t, err)
	}
	all := got()
	require.Len(t, all, 4)
	assert.Less(t, all[0].Number, all[1].Number)
	assert.Equal(t, all[1], all[2])
	assert.Less(t, all[2].Number, all[3].Number)
}

// The clock went back over a restart: the hub knows a higher number, and the
// report is given a new one instead of being lost.
func TestReport_AfterTheClockWentBack(t *testing.T) {
	t.Parallel()
	ahead := utc.Now().Add(time.Hour).UnixMicro()
	c, got := countingHub(t, ahead, nil)
	for range 2 {
		reply, err := c.Report(t.Context(), "run", &proto.Report{State: model.RunExited})
		require.NoError(t, err)
		assert.Greater(t, reply.Last, ahead)
	}
	all := got()
	require.Len(t, all, 3, "only the first one is given a new number")
	assert.Less(t, all[0].Number, ahead)
	assert.Equal(t, []int64{ahead + 1, ahead + 2}, []int64{all[1].Number, all[2].Number})
}

// A heartbeat never overtakes the "exited" of its run, and another run does not wait.
func TestReport_OneAtATimeForARun(t *testing.T) {
	t.Parallel()
	arrived, answer := make(chan struct{}), make(chan struct{})
	c, got := countingHub(t, 0, func(_ http.ResponseWriter, rep proto.Report, _ int) bool {
		if rep.State == model.RunExited {
			close(arrived)
			<-answer
		}
		return false
	})
	send := func(ctx context.Context, run, state string) error {
		_, err := c.Report(ctx, run, &proto.Report{State: state})
		return err
	}
	exited, beat := make(chan error, 1), make(chan error, 1)
	go func() { exited <- send(t.Context(), "run", model.RunExited) }()
	<-arrived
	go func() { beat <- send(t.Context(), "run", model.RunRunning) }()
	require.NoError(t, send(t.Context(), "another", model.RunWaiting))
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, send(short, "run", model.RunRunning), context.DeadlineExceeded)
	require.Len(t, got(), 2)
	close(answer)
	require.NoError(t, <-exited)
	require.NoError(t, <-beat)
	assert.Equal(t, model.RunRunning, got()[2].State)
	assert.Empty(t, c.reports.turns)
}
