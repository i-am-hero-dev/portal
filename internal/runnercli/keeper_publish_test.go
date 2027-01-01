package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestKeeperStopBeforeExit(t *testing.T) {
	const run = "0123456789abcdef01234567"
	var calls []string
	var lost bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "7", r.Header.Get(proto.LeaseHeader))
		if r.URL.Path == fmt.Sprintf(proto.PathReportFmt, run) {
			var rep proto.Report
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&rep))
			assert.Equal(t, model.RunExited, rep.State)
			calls = append(calls, "exit")
			assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{}))
			return
		}
		assert.Equal(t, fmt.Sprintf(proto.PathSessionEventsFmt, run), r.URL.Path)
		var batch proto.SessionBatch
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&batch)) || !assert.NotEmpty(t, batch.Events) {
			return
		}
		for i := range batch.Events {
			calls = append(calls, string(batch.Events[i].Kind))
		}
		if batch.LastSeq == 3 && !lost {
			lost = true
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		assert.NoError(t, json.NewEncoder(w).Encode(proto.SessionAck{Confirmed: batch.LastSeq}))
	}))
	defer srv.Close()
	p := KeeperPublisher{hub: NewClient(srv.URL, "paired"), run: run, session: "a", epoch: 7, commit: func(ctx context.Context, s string, n int64) error {
		if n != 1 || s != "a" {
			return errors.New("wrong commit")
		}
		calls = append(calls, "commit")
		return nil
	}}
	log := agent.NewEventLog(100, 100000)
	log.Append(agent.Event{Kind: agent.EventStarted, Source: &agent.Source{Keeper: "k", Seq: 1}})
	log.Append(agent.Event{Kind: agent.EventTurnEnd})
	log.Append(agent.Event{Kind: agent.EventStopped})
	ctx := context.Background()
	require.Error(t, p.Finish(ctx, log, 0, ""))
	require.EqualValues(t, 2, p.confirmed)
	require.Equal(t, []string{"started", "turn_end", "commit", "stopped"}, calls)
	require.NoError(t, p.Finish(ctx, log, 0, ""))
	require.Equal(t, []string{"started", "turn_end", "commit", "stopped", "stopped", "exit"}, calls)
}

func TestKeeperNoExitOnDetachOrBadAck(t *testing.T) {
	const run = "0123456789abcdef01234567"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, fmt.Sprintf(proto.PathSessionEventsFmt, run), r.URL.Path)
		assert.NoError(t, json.NewEncoder(w).Encode(proto.SessionAck{Confirmed: 100}))
	}))
	defer srv.Close()
	p := KeeperPublisher{hub: NewClient(srv.URL, "paired"), run: run, epoch: 7}
	ctx := context.Background()
	log := agent.NewEventLog(10, 10000)
	log.Append(agent.Event{Kind: agent.EventStopped})
	require.ErrorContains(t, p.Finish(ctx, log, 0, ""), "hub confirmed")
	require.Zero(t, p.confirmed)
	log = agent.NewEventLog(10, 10000)
	log.Append(agent.Event{Kind: agent.EventExited, Detached: true})
	require.ErrorContains(t, p.Finish(ctx, log, 0, ""), "detached")
	require.Zero(t, p.confirmed)
}

func TestKeeperFirstGapAndUnexpectedExit(t *testing.T) {
	const run = "0123456789abcdef01234567"
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		assert.NoError(t, json.NewEncoder(w).Encode(proto.SessionAck{Confirmed: 1}))
	}))
	defer srv.Close()
	p := KeeperPublisher{hub: NewClient(srv.URL, "paired"), run: run, epoch: 7}
	ctx := context.Background()
	require.ErrorContains(t, p.Publish(ctx, &agent.Event{Seq: 2}), "gap")
	log := agent.NewEventLog(10, 10000)
	log.Append(agent.Event{Kind: agent.EventExited, Err: "killed"})
	require.NoError(t, p.Finish(ctx, log, -1, "killed"))
	require.Equal(t, []string{fmt.Sprintf(proto.PathSessionEventsFmt, run), fmt.Sprintf(proto.PathReportFmt, run)}, paths)
}
