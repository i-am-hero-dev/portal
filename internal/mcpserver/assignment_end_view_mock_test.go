package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// An assignment that ran out is in the list of the ended ones, with what became of its
// message, and no longer among those in flight.
func TestMCP_WorkInFlight_ShowsHowAnAssignmentEnded(t *testing.T) {
	h := newHandRig(t)
	message := bson.NewObjectID()
	h.work.Assignment = &taskmodel.Assignment{
		ID: bson.NewObjectID(), SessionID: "s-codex", MessageID: message.Hex(),
		AssignedAt: utc.Now().Add(-3 * time.Minute), ExpiresAt: utc.Now().Add(-time.Minute),
	}
	h.hands.EXPECT().InFlight(mock.Anything, "").Return([]*taskmodel.Task{h.work}, nil).Once()
	h.hands.EXPECT().Ended(mock.Anything, "").Return([]*taskmodel.Task{h.work}, nil).Once()
	h.queue.EXPECT().MessageStatus(mock.Anything, message.Hex()).Return(&agentmsg.Message{ID: message, CreatedAt: utc.Now().Add(-3 * time.Minute)}, nil, nil).Once()
	h.serve()
	got := h.must("work_in_flight", map[string]any{})
	for _, want := range []string{`"tasks":[]`, `"assignment_ended"`, `"how":"expired"`, `"cause":"pending"`, `"pending_until"`, `"session_id":"s-codex"`} {
		assert.Contains(t, got, want)
	}
}

// A refusal keeps what the session wrote before it, and shows that its message may still come.
func TestMCP_GetTask_ShowsARefusedAssignment(t *testing.T) {
	h := newHandRig(t)
	message, comment := bson.NewObjectID(), bson.NewObjectID()
	h.work.LastAssignmentEnd = &taskmodel.AssignmentEnd{
		ID: bson.NewObjectID(), SessionID: "s-codex", MessageID: message.Hex(), How: taskmodel.EndRefused,
		AssignedAt: utc.Now().Add(-time.Minute), EndedAt: utc.Now(), Comment: &comment,
	}
	h.queue.EXPECT().MessageStatus(mock.Anything, message.Hex()).Return(&agentmsg.Message{ID: message, CreatedAt: utc.Now()}, nil, nil).Once()
	h.serve()
	got := h.must("get_task", map[string]any{"task_key": "WORK-1"})
	for _, want := range []string{`"how":"refused"`, `"cause":"pending"`, comment.Hex()} {
		assert.Contains(t, got, want)
	}
}

// A session that ended gets nothing: no message, and the record of the hand-out is dropped.
func TestMCP_AssignTask_AnEndedSessionIsRefused(t *testing.T) {
	h := newHandRig(t)
	ended := utc.Now()
	h.open[0].Closed, h.open[0].EndedAt, h.open[0].ChannelSeenAt = true, &ended, nil
	a := h.assigns(func(task.AssignInput) bool { return true })
	h.queue.EXPECT().Recall(mock.Anything, mock.Anything).Return(false, nil).Maybe()
	h.givesUp(a, true)
	h.hands.EXPECT().CancelAssignment(mock.Anything, h.work.ID.Hex(), a).Return(nil).Once()
	h.serve()
	assert.Contains(t, h.refused("assign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"}), "ended")
}
