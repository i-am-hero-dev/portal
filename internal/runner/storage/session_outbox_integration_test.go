//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/utc"
)

// commandQueue runs operations of one hosted run's command list.
type commandQueue struct {
	t        *testing.T
	run      *model.Run
	runs     *storage.RunStorage
	sessions *storage.SessionStore
	do       func(q proto.CommandRequest) (proto.CommandReply, error)
}

func newCommandQueue(t *testing.T) *commandQueue {
	t.Helper()
	ctx, runs, sessions, r := hostedRun(t)
	return &commandQueue{t: t, run: r, runs: runs, sessions: sessions, do: func(q proto.CommandRequest) (proto.CommandReply, error) {
		return sessions.Commands(ctx, r, &q)
	}}
}

func (c *commandQueue) ok(q proto.CommandRequest) proto.CommandReply {
	c.t.Helper()
	reply, err := c.do(q)
	require.NoError(c.t, err, q.Op)
	return reply
}

func (c *commandQueue) receipts(id string, states ...string) {
	c.t.Helper()
	for _, s := range states {
		c.ok(proto.CommandRequest{Op: proto.CommandReceipt, ID: id, Keeper: "keeper-one", State: s})
	}
}

func (c *commandQueue) sent() ([]proto.SessionCommand, bool) {
	c.t.Helper()
	sent, open, err := c.sessions.SentCommands(c.t.Context(), c.run)
	require.NoError(c.t, err)
	return sent, open
}

// open is a list whose first message the agent has.
func (c *commandQueue) open() {
	c.t.Helper()
	c.ok(proto.CommandRequest{Op: proto.CommandOpen, Keeper: "keeper-one"})
	c.ok(proto.CommandRequest{Op: proto.CommandNext})
	c.receipts(c.run.ID.Hex(), proto.CommandDelivered, proto.CommandExecuted)
}

func message(id, text string, expires time.Time) proto.CommandRequest {
	return proto.CommandRequest{Op: proto.CommandEnqueue, ID: id, Kind: proto.CommandSteer, Text: text, By: "alice", Expires: expires}
}

// Every field of a sent message comes back, it is queued once and granted once,
// and an uncertain one is never handed out again.
func TestSessionStore_AMessageFromQueueToReceipt(t *testing.T) {
	c := newCommandQueue(t)
	_, open := c.sent()
	require.False(t, open, "nothing can be sent before the runner opens the list")
	_, err := c.do(message("early", "too early", utc.Now().Add(time.Minute)))
	require.ErrorIs(t, err, runner.ErrSessionStarting)
	c.open()
	expires := utc.Now().Add(time.Minute).Truncate(time.Millisecond)
	for range 2 { // the form sent twice
		c.ok(message("one", "look at this", expires))
	}
	_, err = c.do(message("one", "another text", expires))
	require.ErrorContains(t, err, "command ID already used")
	sent, open := c.sent()
	require.True(t, open)
	require.Len(t, sent, 1, "the first message is not one that a person sent")
	got := sent[0]
	require.NotNil(t, got.QueuedAt)
	require.WithinDuration(t, utc.Now(), *got.QueuedAt, time.Minute)
	got.QueuedAt, got.Expires = nil, got.Expires.UTC()
	require.Equal(t, proto.SessionCommand{ID: "one", Keeper: "keeper-one", Kind: proto.CommandSteer, Text: "look at this", State: proto.CommandQueued, Expires: expires.UTC(), By: "alice"}, got)

	next := c.ok(proto.CommandRequest{Op: proto.CommandNext})
	require.True(t, next.Grant)
	require.Equal(t, "one", next.Command.ID)
	require.False(t, c.ok(proto.CommandRequest{Op: proto.CommandNext}).Grant, "one grant")
	c.receipts("one", proto.CommandDelivered)
	sent, _ = c.sent()
	require.Equal(t, proto.CommandDelivered, sent[0].State)
	require.NotNil(t, sent[0].DeliveredAt)
	c.receipts("one", proto.CommandExecuted)
	sent, _ = c.sent()
	require.Equal(t, proto.CommandExecuted, sent[0].State)
	require.NotNil(t, sent[0].FinishedAt)

	c.ok(message("two", "one more thing", expires))
	require.True(t, c.ok(proto.CommandRequest{Op: proto.CommandNext}).Grant)
	c.receipts("two", proto.CommandUncertain)
	require.Nil(t, c.ok(proto.CommandRequest{Op: proto.CommandNext}).Command)
}

// A closed list and a run that lost its agent or is stopping take no message.
func TestSessionStore_AMessageIsRefused(t *testing.T) {
	soon := func() time.Time { return utc.Now().Add(time.Minute) }
	c := newCommandQueue(t)
	c.open()
	for name, set := range map[string]bson.E{
		"agent lost": {Key: "keeperIssue", Value: model.KeeperLost},
		"stopping":   {Key: "cancelRequested", Value: true},
		"exited":     {Key: "state", Value: model.RunExited},
		"new lease":  {Key: "leaseEpoch", Value: 2},
	} {
		c := newCommandQueue(t)
		c.open()
		require.NoError(t, c.runs.Set(t.Context(), "alice", c.run.ID, bson.D{set}))
		_, err := c.do(message("late", "half a day of thoughts", soon()))
		require.ErrorIs(t, err, runner.ErrRunNotFound, name)
		sent, _ := c.sent()
		require.Empty(t, sent, name)
	}
	c.ok(proto.CommandRequest{Op: proto.CommandClose})
	_, err := c.do(message("late", "half a day of thoughts", soon()))
	require.ErrorContains(t, err, "takes no more messages")

	expired := newCommandQueue(t)
	expired.open()
	expired.ok(message("slow", "never taken", utc.Now().Add(200*time.Millisecond)))
	require.Eventually(t, func() bool {
		sent, _ := expired.sent()
		return sent[0].State == proto.CommandExpired
	}, 5*time.Second, 20*time.Millisecond, "a runner that never came back")
}
