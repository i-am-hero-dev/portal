package task_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// The caller retries at the time the refusal names, so it must not be cut to the minute.
func TestPendingMessage_NamesTheDeadlineToTheSecond(t *testing.T) {
	end := &model.AssignmentEnd{SessionID: "s1", SessionName: "alice", How: model.EndRefused}
	until := time.Date(2026, 1, 2, 13, 34, 59, 0, time.FixedZone("east", 3600))

	err := task.PendingMessage(end, until)

	assert.ErrorContains(t, err, "can arrive until 2026-01-02T12:34:59Z")
	assert.ErrorIs(t, err, task.ErrMessagePending)
}
