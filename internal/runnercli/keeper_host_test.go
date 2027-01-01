package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestKeeperHostReadoptBeforeReplay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	run := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 7, MCPToken: "never-save-this"}
	const session = "f17bb112-5b27-4764-973b-9ced8fb45182"
	var reports atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, fmt.Sprintf(proto.PathReportFmt, run.ID), r.URL.Path)
		assert.Equal(t, "7", r.Header.Get(proto.LeaseHeader))
		var report proto.Report
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&report))
		assert.Equal(t, model.RunPreparing, report.State)
		assert.True(t, report.KeeperSession)
		switch reports.Add(1) {
		case 1:
			assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunPreparing}))
		case 2:
			w.Header().Set(proto.LeaseHeader, "stale")
			w.WriteHeader(http.StatusConflict)
		case 3:
			assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunRunning, Cancel: true}))
		case 4, 5, 6: // every try of one confirmation
			w.WriteHeader(http.StatusServiceUnavailable)
		case 7:
			assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunExited}))
		default:
			assert.NoError(t, json.NewEncoder(w).Encode(proto.ReportReply{State: model.RunWaiting}))
		}
	}))
	defer server.Close()
	hub := NewClient(server.URL, "paired")
	var opened []int32
	runtime := func(c context.Context, id, sid string) (client.SessionConfig, error) {
		epoch, ok := proto.LeaseEpoch(c)
		require.True(t, ok)
		require.Equal(t, run.LeaseEpoch, epoch)
		require.Equal(t, run.ID, id)
		require.Equal(t, session, sid)
		opened = append(opened, reports.Load())
		return client.SessionConfig{
			LockDir: filepath.Join(dir, "locks"),
			Keeper:  &transport.Keeper{Dir: filepath.Join(dir, "keeper"), Tracker: "claude"},
		}, nil
	}
	h, err := hub.OpenKeeperHost(ctx, dir, runtime, nil)
	require.NoError(t, err)
	_, err = h.Create(KeeperSpec(&proto.Run{ID: run.ID}, session))
	require.ErrorIs(t, err, ErrStaleEpoch)
	_, err = h.Create(KeeperSpec(run, session))
	require.NoError(t, err)
	require.NoError(t, h.Shutdown(ctx))
	record := filepath.Join(dir, "keeper-registry", session+".json")
	before, err := os.ReadFile(record)
	require.NoError(t, err)
	require.NotContains(t, string(before), run.MCPToken)
	for _, want := range []error{ErrStaleEpoch, ErrRunGone, nil, ErrRunGone} {
		h, err = hub.OpenKeeperHost(ctx, dir, runtime, nil)
		require.NoError(t, err)
		require.Len(t, h.LoadErrors(), 1)
		if want != nil {
			require.ErrorIs(t, h.LoadErrors()[0], want)
		}
		require.Empty(t, h.List())
		require.NoError(t, h.Shutdown(ctx))
		after, readErr := os.ReadFile(record)
		require.NoError(t, readErr)
		require.Equal(t, before, after)
	}
	h, err = hub.OpenKeeperHost(ctx, dir, runtime, nil)
	require.NoError(t, err)
	require.Empty(t, h.LoadErrors())
	require.Len(t, h.List(), 1)
	require.Equal(t, []int32{1, 8}, opened)
	require.NoError(t, h.Shutdown(ctx))
}
