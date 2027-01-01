//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"go.uber.org/zap"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runnercli/mocks"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// recordedHost takes writes, loses the answer, and later knows the first of them.
type recordedHost struct {
	writes []agent.Command
	lost   error
}

func (h *recordedHost) mock(t *testing.T) *mocks.CommandHost {
	t.Helper()
	m := mocks.NewCommandHost(t)
	m.EXPECT().SendCommand(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.send).Maybe()
	m.EXPECT().CommandOutcome(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(h.outcome).Maybe()
	return m
}

func (h *recordedHost) send(_ context.Context, _ string, c agent.Command) (agent.Outcome, error) {
	h.writes = append(h.writes, c)
	return agent.Outcome{Keeper: c.Keeper, State: agent.Uncertain}, h.lost
}

func (h *recordedHost) outcome(_ context.Context, _, id string) (agent.Outcome, error) {
	if len(h.writes) == 1 && id == h.writes[0].ID {
		return agent.Outcome{Keeper: h.writes[0].Keeper, State: agent.Accepted}, nil
	}
	return agent.Outcome{}, errors.New("unknown command")
}

func commandFixture(t *testing.T) (service.SessionCommands, *model.Runner, *model.Run) {
	t.Helper()
	svc, rn, r, _ := commandFixtureDB(t)
	return svc, rn, r
}

// commandFixtureDB also returns the database, for the collections of others.
func commandFixtureDB(t *testing.T) (service.SessionCommands, *model.Runner, *model.Run, *mg.Session) {
	t.Helper()
	db := dockermongo.OwnDatabase(t)
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "test", OwnerID: "alice"}
	now := utc.Now()
	runs := storage.NewRunStorage(db)
	r := &model.Run{ID: bson.NewObjectID(), RunnerID: &rn.ID, TenantID: rn.TenantID, OwnerID: rn.OwnerID, KeeperSession: true, SessionID: "session", LeaseEpoch: 3, LastBeatAt: &now, State: model.RunRunning, Title: "hello"}
	require.NoError(t, runs.Create(t.Context(), r))
	svc := service.SessionCommands{Runs: runs, Store: storage.NewSessionStore(db)}
	return svc, rn, r, db
}

func TestHostedCommandReceipts(t *testing.T) {
	t.Parallel()
	svc, rn, r := commandFixture(t)
	var err error
	ctx := proto.WithLeaseEpoch(t.Context(), 3)
	exchange := func(q *proto.CommandRequest) (proto.CommandReply, error) {
		copyReq := *q
		q = &copyReq
		q.Session = r.SessionID
		return svc.Exchange(ctx, rn, r.ID.Hex(), q)
	}
	call := func(q *proto.CommandRequest) proto.CommandReply {
		v, e := exchange(q)
		require.NoError(t, e)
		return v
	}
	open := &proto.CommandRequest{Op: proto.CommandOpen, Session: r.SessionID, Keeper: "original"}
	_, err = svc.Exchange(proto.WithLeaseEpoch(ctx, 2), rn, r.ID.Hex(), open)
	require.Error(t, err)
	_, err = svc.Exchange(ctx, &model.Runner{ID: rn.ID, TenantID: "other"}, r.ID.Hex(), open)
	require.Error(t, err)
	require.Equal(t, proto.CommandQueued, call(open).Command.State)
	open.Keeper = "replacement"
	_, err = exchange(open)
	require.Error(t, err)
	next := &proto.CommandRequest{Op: proto.CommandNext}
	first := call(next)
	require.True(t, first.Grant)
	lost := errors.New("lost keeper response")
	h := &recordedHost{lost: lost}
	host := h.mock(t)
	require.ErrorIs(t, handleCommand(ctx, host, r.SessionID, first, func(*proto.CommandRequest) error {
		return errors.New("premature receipt")
	}), lost)
	// Lose a hub acknowledgement too, after it committed delivery.
	replay := call(next)
	require.False(t, replay.Grant)
	require.ErrorIs(t, handleCommand(ctx, host, r.SessionID, replay, func(q *proto.CommandRequest) error {
		require.Equal(t, proto.CommandDelivered, q.State)
		call(q)
		return lost
	}), lost)
	again := call(next)
	require.False(t, again.Grant)
	require.NoError(t, handleCommand(ctx, host, r.SessionID, again, func(q *proto.CommandRequest) error {
		v, e := exchange(q)
		if e == nil {
			require.Equal(t, q.State, v.Command.State)
		}
		return e
	}))
	require.Equal(t, []agent.Command{{ID: r.ID.Hex(), Keeper: "original", Text: "hello"}}, h.writes)
	status := call(&proto.CommandRequest{Op: proto.CommandStatus, ID: r.ID.Hex()}).Command
	require.Equal(t, proto.CommandExecuted, status.State)
	require.NotNil(t, status.DeliveredAt)
	require.NotNil(t, status.FinishedAt)

	q := &proto.CommandRequest{Op: proto.CommandEnqueue, ID: "race", Kind: "interrupt", Expires: utc.Now().Add(3 * time.Second)} // it has to be sent before
	call(q)
	call(q)
	var wg sync.WaitGroup
	results := make(chan proto.CommandReply, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := exchange(next)
			if e != nil {
				t.Error(e)
			}
			results <- v
		}()
	}
	wg.Wait()
	a, b := <-results, <-results
	require.NotEqual(t, a.Grant, b.Grant)
	time.Sleep(time.Until(q.Expires))
	require.Equal(t, proto.CommandSending, call(&proto.CommandRequest{Op: proto.CommandCancel, ID: q.ID}).Command.State)
	call(&proto.CommandRequest{Op: proto.CommandReceipt, ID: q.ID, Keeper: "original", State: proto.CommandDelivered})
	call(&proto.CommandRequest{Op: proto.CommandReceipt, ID: q.ID, Keeper: "original", State: proto.CommandExecuted})
	q.ID = "expired"
	q.Expires = utc.Now().Add(500 * time.Millisecond)
	call(q)
	time.Sleep(time.Until(q.Expires))
	require.Nil(t, call(next).Command)
	require.Equal(t, proto.CommandExpired, call(&proto.CommandRequest{Op: proto.CommandStatus, ID: q.ID}).Command.State)
}

func TestLostRunnerAndKeeper(t *testing.T) {
	t.Parallel()
	svc, rn, r := commandFixture(t)
	run := r.ID.Hex()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var q proto.CommandRequest
		if req.Header.Get(proto.LeaseHeader) != "3" || req.URL.Path != fmt.Sprintf(proto.PathSessionCommandsFmt, run) || json.NewDecoder(req.Body).Decode(&q) != nil {
			http.Error(w, "bad lease or command", http.StatusBadRequest)
			return
		}
		reply, err := svc.Exchange(proto.WithLeaseEpoch(req.Context(), 3), rn, run, &q)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if err = json.NewEncoder(w).Encode(reply); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	data := t.TempDir()
	ctx := proto.WithLeaseEpoch(t.Context(), 3)
	p := keeperPool{hub: NewClient(srv.URL, "paired")}
	call := func(q *proto.CommandRequest) proto.CommandReply {
		out, err := p.commandExchange(ctx, run, r.SessionID, q)
		require.NoError(t, err)
		return out
	}
	require.NoError(t, saveCommandLease(data, run, r.SessionID, r.LeaseEpoch))
	call(&proto.CommandRequest{Op: proto.CommandOpen, Keeper: "original"})
	first := call(&proto.CommandRequest{Op: proto.CommandNext})
	require.True(t, first.Grant)
	h := &recordedHost{lost: errors.New("lost keeper")}
	host := h.mock(t)
	require.ErrorIs(t, handleCommand(ctx, host, r.SessionID, first, func(*proto.CommandRequest) error { return errors.New("unexpected receipt") }), h.lost)
	status := &proto.CommandRequest{Op: proto.CommandStatus, ID: run}
	require.Equal(t, proto.CommandSending, call(status).Command.State)
	// Only the separate lease file survives a torn registry and lost keeper.
	dir := filepath.Join(data, "keeper-registry")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, r.SessionID+".json"), []byte("{"), 0600))
	for range 2 {
		_, stop := openKeeperPool(t.Context(), NewClient(srv.URL, "paired"), &Config{DataDir: data}, zap.NewNop(), nil)
		stop()
		require.Equal(t, proto.CommandUncertain, call(status).Command.State)
		require.Nil(t, call(&proto.CommandRequest{Op: proto.CommandNext}).Command)
	}
	require.Len(t, h.writes, 1)
}
