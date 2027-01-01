//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

// A session that waits asks what comes next before it has a place: a message that the
// agent has must not hide the one behind it, which Next would hand over.
func TestPendingIsWhatNextComesTo(t *testing.T) {
	db := dockermongo.OwnDatabase(t)
	runs, cmds := NewRunStorage(db), NewSessionStore(db)
	ctx := proto.WithLeaseEpoch(t.Context(), 3)
	now := utc.Now()
	item := func(kind, state string) proto.SessionCommand {
		c := proto.SessionCommand{ID: kind + "-" + state, Kind: kind, State: state, Expires: now.Add(time.Minute)}
		if state == proto.CommandExecuted {
			c.FinishedAt = &now
		}
		return c
	}
	steer := func(state string) proto.SessionCommand { return item(proto.CommandSteer, state) }
	tick := func(state string) proto.SessionCommand { return item(proto.CommandTick, state) }
	for name, c := range map[string]struct {
		items []proto.SessionCommand
		want  string
		grant bool
	}{
		"nothing":                            {},
		"all settled":                        {items: []proto.SessionCommand{steer(proto.CommandExecuted)}},
		"a queued tick":                      {items: []proto.SessionCommand{tick(proto.CommandQueued)}, want: "tick-queued", grant: true},
		"a tick behind a delivered message":  {items: []proto.SessionCommand{steer(proto.CommandDelivered), tick(proto.CommandQueued)}, want: "tick-queued", grant: true},
		"a tick behind one that is sent now": {items: []proto.SessionCommand{steer(proto.CommandSending), tick(proto.CommandQueued)}, want: "steer-sending"},
		"a tick being sent behind one":       {items: []proto.SessionCommand{steer(proto.CommandDelivered), tick(proto.CommandSending)}, want: "tick-sending"},
		"only a delivered message":           {items: []proto.SessionCommand{steer(proto.CommandDelivered)}, want: "steer-delivered"},
		"only a delivered retry":             {items: []proto.SessionCommand{item(proto.CommandRetry, proto.CommandDelivered)}},
	} {
		t.Run(name, func(t *testing.T) {
			runner := bson.NewObjectID()
			r := &model.Run{ID: bson.NewObjectID(), RunnerID: &runner, TaskID: bson.NewObjectID(), TenantID: "tenant", State: model.RunRunning, KeeperSession: true, LeaseEpoch: 3, SessionID: "session", LastBeatAt: &now}
			require.NoError(t, runs.Create(ctx, r))
			require.NoError(t, runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: fieldCommands, Value: sessionOutbox{Version: 1, Items: c.items}}}))
			ask := func(op string) proto.CommandReply {
				reply, err := cmds.Commands(ctx, r, &proto.CommandRequest{Op: op})
				require.NoError(t, err)
				if c.want == "" {
					require.Nil(t, reply.Command, op)
				} else {
					require.NotNil(t, reply.Command, op)
					require.Equal(t, c.want, reply.Command.ID, op)
				}
				return reply
			}
			require.False(t, ask(proto.CommandPending).Grant)
			var stored struct {
				Box sessionOutbox `bson:"sessionCommands"`
			}
			require.NoError(t, db.Collection("agent_runs").FindOne(ctx, bson.M{"_id": r.ID}).Decode(&stored))
			require.EqualValues(t, 1, stored.Box.Version, "asking changes nothing")
			require.Len(t, stored.Box.Items, len(c.items))
			require.Equal(t, c.grant, ask(proto.CommandNext).Grant)
		})
	}
}
