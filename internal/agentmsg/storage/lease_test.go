//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Runner leases: one request for several sessions, each message to one
// consumer only, settled per message, uncertain ones never handed out
// again, and the older pull channels skip what a runner holds.
func TestInbox_RunnerLeaseAndSettle(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agentmsg_lease")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{
		Storage: store, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(),
		Sessions: knownSessions{"a": "u1", "b": "u1", "c": "u1", "x": "u2"},
	})
	require.NoError(t, err)
	tok := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok1", Type: actor.TypeAgent})
	other := actor.Set(tenant.Set(context.Background(), "u2"), actor.Actor{ID: "tok2", Type: actor.TypeAgent})

	send := func(ctx context.Context, sid, text string) string {
		m, sendErr := svc.SendToSession(ctx, sid, text, "the owner")
		require.NoError(t, sendErr)
		return m.ID.Hex()
	}
	idA, idB := send(tok, "a", "to a"), send(tok, "b", "to b")
	idX := send(other, "x", "to x")

	// S1: one request, both sessions, each message with its session.
	got, err := svc.LeaseForSessions(tok, "r1", "", []string{"a", "b", "x"}, time.Minute)
	require.NoError(t, err)
	require.Len(t, got, 2, "another tenant's session gives nothing")
	assert.Equal(t, "a", got[0].SessionID)
	assert.Equal(t, idA, got[0].Message.ID.Hex())
	assert.Equal(t, "b", got[1].SessionID)
	again, err := svc.LeaseForSessions(tok, "r2", "", []string{"a", "b"}, time.Minute)
	require.NoError(t, err)
	assert.Empty(t, again, "leased messages are not handed out twice")

	// S6: the older pull channel skips what a runner holds.
	old, err := svc.ForSession(tok, "a", "channel")
	require.NoError(t, err)
	assert.Empty(t, old)

	// S2: failed goes back to the queue at once.
	res, err := svc.Settle(tok, "r1", []string{idB}, []string{agentmsg.OutcomeFailed})
	require.NoError(t, err)
	assert.True(t, res[0].OK)
	res, err = svc.Settle(tok, "r1", []string{"000000000000000000000000"}, []string{agentmsg.OutcomeFailed})
	require.NoError(t, err)
	assert.False(t, res[0].OK, "an id this runner never held")
	again, err = svc.LeaseForSessions(tok, "r2", "", []string{"b"}, time.Minute)
	require.NoError(t, err)
	require.Len(t, again, 1)
	assert.Equal(t, idB, again[0].Message.ID.Hex())

	// S4: delivered is idempotent; a runner that does not hold it is told so.
	for range 2 {
		res, err = svc.Settle(tok, "r1", []string{idA}, []string{agentmsg.OutcomeDelivered})
		require.NoError(t, err)
		assert.True(t, res[0].OK, "repeat of the same outcome is fine")
	}
	res, err = svc.Settle(tok, "r9", []string{idA}, []string{agentmsg.OutcomeDelivered})
	require.NoError(t, err)
	assert.False(t, res[0].OK, "not this runner's lease")
	res, err = svc.Settle(tok, "r1", []string{idX}, []string{agentmsg.OutcomeDelivered})
	require.NoError(t, err)
	assert.False(t, res[0].OK, "another tenant's message")
	hist, err := svc.SessionHistory(tok, "a", 1)
	require.NoError(t, err)
	require.NotNil(t, hist[0].AckAt)
	assert.Equal(t, agentmsg.ViaRunner, hist[0].DeliveredVia)

	// HERO-479: a read confirmation counts only from the session the
	// message was for; repeats change nothing.
	n, err := svc.MarkSeen(tok, "b", []string{idA})
	require.NoError(t, err)
	assert.Zero(t, n, "another session's message")
	n, err = svc.MarkSeen(other, "a", []string{idA})
	require.NoError(t, err)
	assert.Zero(t, n, "another tenant")
	n, err = svc.MarkSeen(tok, "a", []string{idA})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, err = svc.MarkSeen(tok, "a", []string{idA})
	require.NoError(t, err)
	assert.Zero(t, n, "already seen")
	_, err = svc.MarkSeen(tok, "a", []string{"zz"})
	assert.Equal(t, 422, errx.HTTPStatus(err))
	hist, err = svc.SessionHistory(tok, "a", 1)
	require.NoError(t, err)
	require.NotNil(t, hist[0].SeenAt)
	assert.Equal(t, "a", hist[0].LeaseSession)

	// S5: uncertain stays out of every queue.
	res, err = svc.Settle(tok, "r2", []string{idB}, []string{agentmsg.OutcomeUncertain})
	require.NoError(t, err)
	assert.True(t, res[0].OK)
	again, err = svc.LeaseForSessions(tok, "r3", "", []string{"b"}, time.Minute)
	require.NoError(t, err)
	assert.Empty(t, again)
	old, err = svc.ForSession(tok, "b", "hook")
	require.NoError(t, err)
	assert.Empty(t, old)

	// Bad input is refused before anything changes.
	_, err = svc.Settle(tok, "r1", []string{idA}, []string{"read"})
	assert.Equal(t, 422, errx.HTTPStatus(err))
	_, err = svc.LeaseForSessions(tok, "bad id!", "", []string{"a"}, time.Minute)
	assert.Equal(t, 422, errx.HTTPStatus(err))
}

// onMachine fakes a session whose newest event came from one machine.
type onMachine map[string]string // sessionID → machine

func (o onMachine) FindSession(_ context.Context, sid string) (*eventmodel.Session, error) {
	m, ok := o[sid]
	if !ok {
		return nil, agentevent.ErrSessionNotFound
	}
	now := utc.Now()
	return &eventmodel.Session{SessionID: sid, Machine: m, ChannelSeenAt: &now}, nil
}

func (onMachine) FindMCPSession(context.Context, string) (*eventmodel.Session, error) {
	return nil, agentevent.ErrSessionNotFound
}

// The same session id on two machines: only the machine the session runs
// on (or a runner that sends no label) gets its messages.
func TestInbox_RunnerLeaseMachineScope(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agentmsg_lease_machine")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{
		Storage: store, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(),
		Sessions: onMachine{"a": "laptop"},
	})
	require.NoError(t, err)
	tok := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok1", Type: actor.TypeAgent})
	_, err = svc.SendToSession(tok, "a", "hi", "the owner")
	require.NoError(t, err)

	got, err := svc.LeaseForSessions(tok, "r-desk", "desktop", []string{"a"}, time.Minute)
	require.NoError(t, err)
	assert.Empty(t, got, "another machine's runner does not take the message")
	got, err = svc.LeaseForSessions(tok, "r-lap", "laptop", []string{"a"}, time.Minute)
	require.NoError(t, err)
	assert.Len(t, got, 1, "the session's own machine does")
}

// S3: runners racing on one session never get the same message.
func TestInbox_RunnerLeaseConcurrent(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agentmsg_lease_race")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	now := utc.Now()
	svc, err := service.New(service.Config{
		Storage: store, Tasks: taskstore.NewMongoStorage(ses, zap.NewNop()), Logger: zap.NewNop(),
		Sessions: knownSessions{"a": "u1"}, Clock: func() time.Time { return now },
	})
	require.NoError(t, err)
	tok := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok1", Type: actor.TypeAgent})
	const total = 15
	for range total {
		_, err := svc.SendToSession(tok, "a", "m", "the owner")
		require.NoError(t, err)
	}

	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	// Overlapping requests can have both the same owner and the same expiry.
	for _, runnerID := range []string{"r0", "r1", "r0", "r1"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := svc.LeaseForSessions(tok, runnerID, "", []string{"a"}, time.Minute)
			assert.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			for i := range got {
				seen[got[i].Message.ID.Hex()]++
			}
		}()
	}
	wg.Wait()
	assert.Len(t, seen, total, "every message leased")
	for id, n := range seen {
		assert.Equal(t, 1, n, "message %s leased once", id)
	}
}
