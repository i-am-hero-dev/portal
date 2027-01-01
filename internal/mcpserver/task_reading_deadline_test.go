package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
)

// The deadline of the store is counted from the id of the message, however new the assignment.
func TestStepContext_TheMessageHasTheDeadlineOfItsID(t *testing.T) {
	made := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	a := &taskmodel.Assignment{AssignedAt: made.Add(48 * time.Hour), MessageID: bson.NewObjectIDFromTimestamp(made).Hex()}

	at, ok := agentmsg.StoreBeforeFrom(stepContext(context.Background(), a))

	require.True(t, ok)
	assert.True(t, at.Equal(made.Add(24*time.Hour)))
}
