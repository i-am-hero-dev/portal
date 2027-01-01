package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/pkg/utc"
)

// An owner comment shows once; with ack it is not returned again.
func TestMyMessages_ShowsThenAcks(t *testing.T) {
	pending := []agentmsg.Message{
		{ID: bson.NewObjectID(), TaskKey: "HERO-12", Kind: agentmsg.KindPause, Text: "moved in_progress → todo", By: "the owner", CreatedAt: utc.Now()},
		{ID: bson.NewObjectID(), TaskKey: "HERO-12", Kind: agentmsg.KindComment, Text: "also the hook", By: "the owner", CreatedAt: utc.Now()},
	}
	// The first read has both, the ack takes both, the next read has none.
	inbox := mocks.NewAgentMessages(t)
	inbox.EXPECT().ForCaller(mock.Anything, mock.Anything, "mcp").Return(pending, nil).Once()
	inbox.EXPECT().AckForCaller(mock.Anything, mock.Anything, []string{pending[0].ID.Hex(), pending[1].ID.Hex()}).Return(2, nil).Once()
	inbox.EXPECT().ForCaller(mock.Anything, mock.Anything, "mcp").Return(nil, nil).Once()
	s := mcpserver.Bare(&mcpserver.Config{Messages: inbox})

	_, out, err := mcpserver.MyMessages(s, context.Background(), nil, mcpserver.MyMessagesIn{Ack: true})
	require.NoError(t, err)
	require.Len(t, out.Messages, 2)
	assert.Equal(t, 2, out.Acked)
	assert.Contains(t, out.Messages[0].Line, "STOP working")

	_, out, err = mcpserver.MyMessages(s, context.Background(), nil, mcpserver.MyMessagesIn{})
	require.NoError(t, err)
	assert.Empty(t, out.Messages, "acked messages are not returned again")
	assert.NotNil(t, out.Messages, "empty list, not null")
}
