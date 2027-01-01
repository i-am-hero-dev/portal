package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func lifecyclePool(t *testing.T, respond func(*proto.Report) (proto.ReportReply, int)) (*keeperPool, *Config, *proto.Run) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "7", r.Header.Get(proto.LeaseHeader))
		var rep proto.Report
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&rep))
		reply, code := respond(&rep)
		w.WriteHeader(code)
		assert.NoError(t, json.NewEncoder(w).Encode(reply))
	}))
	t.Cleanup(srv.Close)
	cfg := &Config{DataDir: t.TempDir(), KeeperSessions: true, MaxRuns: 1}
	pool := &keeperPool{docker: func(_ context.Context, args ...string) (string, int, error) { // no Docker in these tests
		if args[0] == "run" {
			return "reached", 0, nil
		}
		return "", 0, nil
	}}
	_, shutdown := openKeeperPool(t.Context(), NewClient(srv.URL, "fixture"), cfg, zap.NewNop(), pool)
	t.Cleanup(shutdown)
	return pool, cfg, &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 7, TaskKey: "TEST-1", Title: "hello", MCPToken: "fixture", EndpointBase: "https://example.com", EndpointKey: "test"}
}

func TestHostedStartupRollback(t *testing.T) {
	for _, mode := range []string{"report", "cancel", "send"} {
		t.Run(mode, func(t *testing.T) {
			p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
				if rep.State == model.RunRunning && mode == "report" {
					return proto.ReportReply{}, http.StatusBadGateway
				}
				return proto.ReportReply{State: rep.State, Cancel: rep.State == model.RunRunning && mode == "cancel"}, http.StatusOK
			})
			work := filepath.Join(cfg.DataDir, "runs", r.ID)
			require.NoError(t, os.MkdirAll(work, 0o700))
			spec, sc, err := cfg.PrepareKeeper(p.binary, r, newUUID(), work, transport.Local{Binary: "missing-keeper-test-executable"})
			require.NoError(t, err)
			sc.Keeper.Launcher = nil
			sc.Keeper.KeeperArgv = []string{"/nonexistent/keeper"}
			err = p.startSession(proto.WithLeaseEpoch(t.Context(), 7), r, &spec, &sc)
			require.Error(t, err)
			require.Empty(t, p.hostOf(r.ID).List())
			require.NoFileExists(t, filepath.Join(cfg.DataDir, "keeper-registry", spec.ID+".json"))
			require.NoDirExists(t, keeperBase(cfg.DataDir, r.ID))
			require.NoDirExists(t, work)
		})
	}
}

func TestHostedStartupReservesSlotWithoutBlocking(t *testing.T) {
	blocked, release := make(chan struct{}), make(chan struct{})
	var once atomic.Bool
	p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
		if once.CompareAndSwap(false, true) {
			close(blocked)
			<-release
		}
		return proto.ReportReply{State: rep.State, Cancel: true}, http.StatusOK
	})
	var held atomic.Int32
	p.awake = func(*zap.Logger) func() { held.Add(1); return func() { held.Add(-1) } }
	l := Loop{keepers: p, Hub: p.hub, Cfg: cfg, Log: p.log, HubURL: "https://example.com", Beat: time.Minute}
	returned := make(chan struct{})
	go func() { l.startHosted(t.Context(), r, func() {}); close(returned) }()
	defer func() {
		close(release)
		<-returned
		l.wg.Wait()
		require.Zero(t, held.Load(), "a start that failed lets the machine sleep")
	}()
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("start did not reach hub")
	}
	select {
	case <-returned:
	case <-time.After(15 * time.Second):
		t.Fatal("lease loop blocked")
	}
	require.NotEmpty(t, l.full())
	require.EqualValues(t, 1, held.Load(), "a start can take minutes: the machine stays awake")
}

type closedEvents struct {
	agent.Session
	stopped atomic.Bool
}

func (s *closedEvents) Events(context.Context, int64) (<-chan agent.Event, error) {
	ch := make(chan agent.Event)
	close(ch)
	return ch, nil
}
func (s *closedEvents) Stop(context.Context) error { s.stopped.Store(true); return nil }

func TestHostedClosedStreamAndCleanAfterCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(proto.WithLeaseEpoch(t.Context(), 7))
	defer cancel()
	var cleaned, lost atomic.Bool
	p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
		switch rep.State {
		case model.RunExited:
			assert.Contains(t, rep.Error, "without exit")
			if lost.CompareAndSwap(false, true) {
				return proto.ReportReply{}, http.StatusBadGateway
			}
		case model.RunCleaned:
			cleaned.Store(true)
		}
		return proto.ReportReply{State: model.RunRunning}, http.StatusOK
	})
	spec, sc, err := cfg.PrepareKeeper(p.binary, r, newUUID(), filepath.Join(cfg.DataDir, "runs", r.ID), transport.Local{})
	require.NoError(t, err)
	create := func() agent.Session {
		h, e := p.openOwn(p.ctx, r.ID, func(context.Context, string, string) (client.SessionConfig, error) { return sc, nil })
		require.NoError(t, e)
		session, e := h.Create(spec)
		require.NoError(t, e)
		return session
	}
	session := create()
	s := &closedEvents{Session: session}
	require.ErrorIs(t, p.deliver(ctx, &followed{run: r.ID, id: spec.ID, epoch: 7, next: 1, s: s}), errStreamClosed)
	require.ErrorIs(t, p.abortStream(ctx, s, r.ID, spec.ID, errStreamClosed), errStreamClosed)
	require.True(t, s.stopped.Load())
	require.True(t, cleaned.Load())
	cleaned.Store(false)
	create()
	cancel()
	require.NoError(t, p.cleanAndReport(ctx, r.ID, spec.ID, false))
	require.True(t, cleaned.Load())
}

func TestKeeperGapIsPermanent(t *testing.T) {
	attempts := 0
	err := retryDelivery(t.Context(), func() error {
		attempts++
		p := KeeperPublisher{}
		return p.Publish(t.Context(), &agent.Event{Seq: 2})
	})
	require.True(t, errors.Is(err, agent.ErrGap))
	require.Equal(t, 1, attempts)
}

// A runner sets neither, so these are its intervals.
func TestKeeperPool_IntervalsOfARunner(t *testing.T) {
	p := &keeperPool{}
	require.Equal(t, 2*time.Second, p.pollEvery())
	require.Equal(t, 20*time.Second, p.beatEvery())
}
