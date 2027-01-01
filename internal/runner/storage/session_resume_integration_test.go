//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

func (c *commandQueue) lose() {
	c.t.Helper()
	require.NoError(c.t, c.runs.Set(c.t.Context(), "alice", c.run.ID, bson.D{{Key: "keeperIssue", Value: model.KeeperLost}}))
}

func (c *commandQueue) stored() *model.Run {
	c.t.Helper()
	r, err := c.runs.Get(c.t.Context(), "alice", c.run.ID)
	require.NoError(c.t, err)
	return r
}

func retry(id string, expires time.Time) proto.CommandRequest {
	return proto.CommandRequest{Op: proto.CommandEnqueue, ID: id, Kind: proto.CommandRetry, By: "alice", Expires: expires}
}

// One retry at a time; the new keeper gets what is sent after it, and a late
// repeat of an earlier confirmation leaves a new loss alone.
func TestSessionStore_Retry(t *testing.T) {
	soon := func() time.Time { return utc.Now().Add(time.Minute) }
	c := newCommandQueue(t)
	c.open()
	_, err := c.do(retry("healthy", soon()))
	require.Error(t, err, "nothing to retry")
	asked := proto.SessionApproval{Handle: "h-1", Request: "req-1", Tool: "Bash"}
	list := &approvalList{t: t, ctx: proto.WithLeaseEpoch(t.Context(), 1), run: c.run, runs: c.runs, sessions: c.sessions}
	list.sync(asked)
	won, err := c.sessions.Answer(list.ctx, c.run, record("h-1", proto.Allow))
	require.NoError(t, err)
	require.True(t, won)
	c.ok(message("unsent", "for the lost agent", soon()))
	c.lose()
	c.ok(retry("first", soon()))
	_, err = c.do(retry("second", soon()))
	require.ErrorContains(t, err, "already on its way")
	sent, _ := c.sent()
	require.Equal(t, proto.CommandCancelled, sent[0].State, "it was meant for the lost agent")

	require.Equal(t, "first", c.ok(proto.CommandRequest{Op: proto.CommandNext}).Command.ID)
	resume := proto.CommandRequest{Op: proto.CommandResume, ID: "first", Keeper: "keeper-two"}
	c.ok(resume)
	c.ok(resume) // the reply was lost
	c.ok(proto.CommandRequest{Op: proto.CommandReceipt, ID: "first", Keeper: "keeper-two", State: proto.CommandExecuted})
	require.Empty(t, c.stored().KeeperIssue)
	require.Equal(t, 1, c.stored().KeeperRetries)
	require.Empty(t, c.stored().PendingApprovals(), "nobody waits for what the lost agent asked")
	require.Equal(t, proto.Allow, list.sync(asked)[0].Decision, "a runner that only lost the connection")
	c.ok(message("after", "go on", soon()))
	next := c.ok(proto.CommandRequest{Op: proto.CommandNext})
	require.True(t, next.Grant)
	require.Equal(t, "keeper-two", next.Command.Keeper)

	c.lose()
	c.ok(retry("expires", utc.Now().Add(200*time.Millisecond)))
	time.Sleep(250 * time.Millisecond)
	c.ok(resume) // just as the new retry expires
	require.Equal(t, model.KeeperLost, c.stored().KeeperIssue)
	require.Equal(t, 1, c.stored().KeeperRetries)
	c.ok(retry("third", soon()))
	require.Equal(t, "third", c.ok(proto.CommandRequest{Op: proto.CommandNext}).Command.ID)
	c.ok(resume) // and once more while the third is being sent
	require.Equal(t, model.KeeperLost, c.stored().KeeperIssue)
	require.Equal(t, 1, c.stored().KeeperRetries)
}
