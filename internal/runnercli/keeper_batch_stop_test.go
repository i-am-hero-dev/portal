package runnercli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

type busySession struct {
	talkingSession
	stopped chan struct{}
}

func (s *busySession) Stop(context.Context) error { close(s.stopped); return nil }

// A session that never stops talking, so that a batch always waits, still hears a Stop.
func TestFollow_AStopIsNotHeldBackByABusyStream(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reply any = proto.ReportReply{State: model.RunRunning, Cancel: true}
		if r.URL.Path == pathOf(proto.PathSessionEventsFmt) {
			var b proto.SessionBatch
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&b))
			reply = proto.SessionAck{Confirmed: b.LastSeq}
		}
		assert.NoError(t, json.NewEncoder(w).Encode(reply))
	}))
	t.Cleanup(srv.Close)
	p := &keeperPool{beat: 50 * time.Millisecond}
	_, shutdown := openKeeperPool(t.Context(), NewClient(srv.URL, "fixture"), &Config{DataDir: t.TempDir(), KeeperSessions: true, MaxRuns: 1}, zap.NewNop(), p)
	t.Cleanup(shutdown)
	s := &busySession{talkingSession: talkingSession{events: make(chan agent.Event)}, stopped: make(chan struct{})}
	talking, end := context.WithCancel(t.Context())
	t.Cleanup(end)
	go func() {
		for seq := int64(1); talking.Err() == nil; seq++ {
			select {
			case s.events <- agent.Event{Seq: seq, Kind: agent.EventText}:
			case <-talking.Done():
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	p.follow(&followed{run: limitedRun, id: "session", epoch: 7, next: 1, s: s}, "")
	select {
	case <-s.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("no stop within 5 s")
	}
}
