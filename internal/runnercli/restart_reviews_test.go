package runnercli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const otherRun, workRun = "1123456789abcdef01234567", "2123456789abcdef01234567"

// drainHub says that every run goes on and takes all that is told.
func drainHub(w http.ResponseWriter, r *http.Request) {
	var reply any = proto.ReportReply{State: model.RunRunning}
	var batch proto.SessionBatch
	switch {
	case strings.Contains(r.URL.Path, "lease"):
		w.WriteHeader(http.StatusInternalServerError) // the test wants none
		return
	case strings.HasSuffix(r.URL.Path, "/events") && json.NewDecoder(r.Body).Decode(&batch) == nil:
		reply = proto.SessionAck{Confirmed: batch.LastSeq}
	}
	_ = json.NewEncoder(w).Encode(reply)
}

// restarting is a loop whose restart is requested, over a pool that follows sessions.
func restarting(t *testing.T) (*Loop, *keeperPool, *httptest.Server) {
	t.Helper()
	t.Setenv("IAMHERO_RUNNER_CONFIG", t.TempDir()+"/runner.json")
	srv := httptest.NewServer(http.HandlerFunc(drainHub))
	t.Cleanup(srv.Close)
	cfg := &Config{DataDir: t.TempDir(), KeeperSessions: true, MaxRuns: 4}
	p := &keeperPool{beat: time.Hour, poll: 20 * time.Millisecond}
	_, shutdown := openKeeperPool(t.Context(), NewClient(srv.URL, "fixture"), cfg, zaptest.NewLogger(t), p)
	t.Cleanup(shutdown)
	require.NoError(t, RequestRestart(cfg.DataDir))
	return &Loop{Cfg: cfg, Log: zap.NewNop(), keepers: p}, p, srv
}

// followFake follows a session whose turn goes on until the returned log says otherwise.
func followFake(t *testing.T, p *keeperPool, run string, review bool) *agent.EventLog {
	require.NoError(t, os.MkdirAll(keeperBase(p.data, run), 0o700))
	t.Helper()
	log := agent.NewEventLog(64, 0)
	s := &loggedSession{talkingSession: talkingSession{log: log}, log: log}
	if review { // as startSession notes it, also in an earlier process
		_ = p.writeKeeper(run, reviewMark, true) //nolint:errcheck // a test without the mark fails
	}
	p.follow(&followed{run: run, id: "session", epoch: 7, next: 1, s: s}, "")
	return log
}

// The restart waits for each hosted review and for no other kept session. A review that
// ended holds nothing, also when the hub is away afterwards.
func TestRestart_WaitsForTheHostedReviews(t *testing.T) {
	l, p, srv := restarting(t)
	followFake(t, p, workRun, false)
	first, second := followFake(t, p, limitedRun, true), followFake(t, p, otherRun, true)

	for i, log := range []*agent.EventLog{first, second} {
		drain, done := l.draining()
		require.True(t, drain)
		require.False(t, done, "a review still works")
		log.Append(agent.Event{Kind: agent.EventStopped})
		log.Append(agent.Event{Kind: agent.EventExited})
		require.Eventually(t, func() bool { n, _ := p.reviewsAtWork(); return n == 1-i }, 10*time.Second, 10*time.Millisecond)
	}
	srv.Close()

	_, done := l.draining()

	assert.True(t, done)
	_, busy := p.busy.Load(workRun)
	assert.True(t, busy, "the work session is left for the next process")
}

// After the bound the restart goes on and ends nothing. Each uninterrupted wait has its own
// bound: a review that sits out a far usage limit puts the restart off meanwhile.
func TestRestart_TheBoundIsOfOneWait(t *testing.T) {
	l, p, _ := restarting(t)
	far := &followed{run: limitedRun, review: true}
	t.Cleanup(p.countReview(far))
	_, done := l.draining()
	require.False(t, done)

	l.dueSince = utc.Now().Add(-restartBound + time.Minute)
	far.limit = &hostedLimit{Until: utc.Now().Add(longWait + time.Hour), told: true}
	p.syncLimit(t.Context(), far)
	drain, _ := l.draining()
	assert.False(t, drain, "put off, new work is taken")
	far.limit = nil
	p.syncLimit(t.Context(), far)
	_, done = l.draining()
	assert.False(t, done)
	assert.WithinDuration(t, utc.Now(), l.dueSince, time.Minute, "a new wait")

	l.dueSince = utc.Now().Add(-restartBound)
	_, done = l.draining()
	assert.True(t, done)
	n, _ := p.reviewsAtWork()
	assert.Equal(t, 1, n, "left as it is")
}

// A request that cannot be removed lets work be taken again, so the next wait is a new one.
func TestRestart_AFailedRemovalEndsTheWait(t *testing.T) {
	l, _, _ := restarting(t)
	require.NoError(t, os.Remove(restartFile(l.Cfg.DataDir)))
	require.NoError(t, os.MkdirAll(restartFile(l.Cfg.DataDir)+"/kept", 0o700))
	l.dueSince = utc.Now().Add(-restartBound)

	_, done := l.draining()

	assert.False(t, done)
	assert.Zero(t, l.dueSince)
}

// The bound is for reviews that work: a run that starts holds the restart as before.
func TestRestart_AStartingRunHoldsItPastTheBound(t *testing.T) {
	l, _, _ := restarting(t)
	l.active = 1
	l.draining()
	l.dueSince = utc.Now().Add(-restartBound)

	drain, done := l.draining()

	assert.True(t, drain)
	assert.False(t, done, "the bound is of reviews that work")
}
