package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	agentmsg "iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Both reads say that the assignment ended as silent.
func TestMCP_ASilentEndIsReadByGetTaskAndWorkInFlight(t *testing.T) {
	h := newHandRig(t)
	message := bson.NewObjectID()
	h.work.LastAssignmentEnd = &taskmodel.AssignmentEnd{
		ID: bson.NewObjectID(), SessionID: "s-codex", MessageID: message.Hex(), How: taskmodel.EndSilent,
		AssignedAt: utc.Now().Add(-time.Hour), EndedAt: utc.Now(),
	}
	h.hands.EXPECT().InFlight(mock.Anything, "").Return(nil, nil).Once()
	h.hands.EXPECT().Ended(mock.Anything, "").Return([]*taskmodel.Task{h.work}, nil).Once()
	h.queue.EXPECT().MessageStatus(mock.Anything, message.Hex()).Return(&agentmsg.Message{ID: message, CreatedAt: utc.Now()}, nil, nil).Maybe()
	h.serve()
	for tool, args := range map[string]map[string]any{"get_task": {"task_key": "WORK-1"}, "work_in_flight": {}} {
		got := h.must(tool, args)
		assert.Contains(t, got, `"how":"silent"`, tool)
		assert.Contains(t, got, `"session_id":"s-codex"`, tool)
	}
}
