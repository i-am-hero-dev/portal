package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/utc"
)

// fakeInbox keeps pending messages in memory, like the real inbox does per
// task: returned until acked.
type fakeInbox struct {
	pending []agentmsg.Message
	via     string
}

func (f *fakeInbox) ForCaller(_ context.Context, _, via string) ([]agentmsg.Message, error) {
	f.via = via
	return append([]agentmsg.Message(nil), f.pending...), nil
}

func (f *fakeInbox) AckForCaller(_ context.Context, _ string, ids []string) (int, error) {
	n := 0
	keep := f.pending[:0]
	for i := range f.pending {
		acked := false
		for _, id := range ids {
			acked = acked || id == f.pending[i].ID.Hex()
		}
		if acked {
			n++
			continue
		}
		keep = append(keep, f.pending[i])
	}
	f.pending = keep
	return n, nil
}

// HERO-92: an owner comment shows once; with ack it is not returned again.
func TestMyMessages_ShowsThenAcks(t *testing.T) {
	inbox := &fakeInbox{pending: []agentmsg.Message{
		{ID: bson.NewObjectID(), TaskKey: "HERO-12", Kind: agentmsg.KindPause, Text: "moved in_progress → todo", By: "the owner", CreatedAt: utc.Now()},
		{ID: bson.NewObjectID(), TaskKey: "HERO-12", Kind: agentmsg.KindComment, Text: "also the hook", By: "the owner", CreatedAt: utc.Now()},
	}}
	s := &Server{cfg: Config{Messages: inbox}}

	_, out, err := s.myMessages(context.Background(), nil, MyMessagesIn{Ack: true})
	require.NoError(t, err)
	require.Len(t, out.Messages, 2)
	assert.Equal(t, "mcp", inbox.via)
	assert.Equal(t, 2, out.Acked)
	assert.Contains(t, out.Messages[0].Line, "STOP working")

	_, out, err = s.myMessages(context.Background(), nil, MyMessagesIn{})
	require.NoError(t, err)
	assert.Empty(t, out.Messages, "acked messages are not returned again")
	assert.NotNil(t, out.Messages, "empty list, not null")
}
