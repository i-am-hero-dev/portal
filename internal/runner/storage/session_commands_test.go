package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

func TestCommandDeadline(t *testing.T) {
	end := utc.Now()
	for _, offset := range []time.Duration{-time.Millisecond, 0, time.Millisecond} {
		b := sessionOutbox{Items: []proto.SessionCommand{{ID: "first", Keeper: "pin", State: proto.CommandQueued, Expires: end}, {ID: "second", Keeper: "pin", State: proto.CommandQueued}}}
		run := &model.Run{}
		apply := func(op, id, state string, at time.Time) proto.CommandReply {
			reply, _, err := b.apply(run, &proto.CommandRequest{Op: op, ID: id, State: state, Keeper: "pin"}, at)
			require.NoError(t, err)
			return reply
		}
		require.Nil(t, apply(proto.CommandPeek, "", "", end.Add(-time.Second)).Command)
		r := apply(proto.CommandNext, "", "", end.Add(offset))
		require.True(t, r.Grant)
		if offset < 0 {
			require.Equal(t, "first", r.Command.ID)
			apply(proto.CommandReceipt, "first", proto.CommandDelivered, end)
			require.Equal(t, proto.CommandDelivered, apply(proto.CommandCancel, "first", "", end).Command.State)
			// The next one does not wait until the agent has read the first,
			// but nothing passes one whose delivery is unknown.
			next := apply(proto.CommandNext, "", "", end)
			require.True(t, next.Grant)
			require.Equal(t, "second", next.Command.ID)
			b.Items = append(b.Items, proto.SessionCommand{ID: "third", Keeper: "pin", State: proto.CommandQueued})
			require.False(t, apply(proto.CommandNext, "", "", end).Grant)
			apply(proto.CommandClose, "", "", end)
			require.Equal(t, proto.CommandUncertain, b.Items[0].State)
			require.Equal(t, proto.CommandUncertain, b.Items[1].State)
			require.Equal(t, proto.CommandCancelled, b.Items[2].State)
		} else {
			require.Equal(t, "second", r.Command.ID)
			require.Equal(t, proto.CommandExpired, b.Items[0].State)
			_, _, err := b.apply(run, &proto.CommandRequest{Op: proto.CommandReceipt, ID: "first", Keeper: "pin", State: proto.CommandDelivered}, end)
			require.Error(t, err)
		}
	}
}
