package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/errx"
)

// assign_task sends nothing and records nothing when the gate refuses, and takes the
// assignment off when the last look before the message refuses.
func TestMCP_AssignRefusedByTheGate(t *testing.T) {
	t.Run("at the first look", func(t *testing.T) {
		g := newGateToolRig(t)
		g.looks("s-codex", taskread.Pass{}, errx.Conflict("nobody has read its text yet"))
		g.start()
		assert.Contains(t, g.refused("assign_task", g.assignArgs()), "nobody has read its text yet")
	})
	settle := bson.NewObjectID()
	for name, c := range map[string]struct {
		last    taskread.Pass
		refusal error
		want    string
	}{
		"the text changed meanwhile": {taskread.Pass{}, errx.Conflict("its text changed after they were read"), "changed after they were read"},
		"another step than recorded": {taskread.Pass{Settle: &settle}, nil, task.ErrHandoffChanged.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGateToolRig(t)
			g.looks("s-codex", taskread.Pass{}, nil)
			g.assigns()
			g.looks("s-codex", c.last, c.refusal)
			g.cancels()
			g.start()
			assert.Contains(t, g.refused("assign_task", g.assignArgs()), c.want)
		})
	}
}

// What the last look allowed is recorded as the first hand-out, and said in the answer.
func TestMCP_AssignRecordsWhatTheLastLookAllowed(t *testing.T) {
	g := newGateToolRig(t)
	last := taskread.Pass{Skipped: &taskmodel.ReadingSkip{Tier: "fix", From: "owner"}, Note: "passed by tier fix (set by the owner): its text was not reviewed before the work"}
	g.looks("s-codex", taskread.Pass{Skipped: &taskmodel.ReadingSkip{Tier: "fix", From: "predicted"}, Note: "predicted"}, nil)
	g.assigns()
	g.looks("s-codex", last, nil)
	g.queues("s-codex", func(ctx context.Context, _ string) error {
		assert.False(t, agentmsg.SettlesFrom(ctx), "work is shown also after a claim")
		return nil
	})
	g.reader.EXPECT().HandedOut(mock.Anything, mock.Anything, last).Return(errors.New("away")).Once()
	g.start()
	text := g.must("assign_task", g.assignArgs())
	assert.Contains(t, text, "set by the owner")
	assert.Contains(t, text, "the hand-out is not recorded")
}

// A message that could not be queued may still be stored: it is taken back, and neither an
// assignment nor a hand-out stays.
func TestMCP_AssignWhenTheMessageFails(t *testing.T) {
	g := newGateToolRig(t)
	g.looks("s-codex", taskread.Pass{}, nil)
	g.assigns()
	g.looks("s-codex", taskread.Pass{}, nil)
	g.queues("s-codex", func(context.Context, string) error { return errors.New("no answer") })
	g.messages.EXPECT().Recall(mock.Anything, g.itsMessage()).Return(true, nil).Once()
	g.cancels()
	g.start()
	g.refused("assign_task", g.assignArgs())
}

// Of two callers only the one that got the record sends.
func TestMCP_AssignLost(t *testing.T) {
	g := newGateToolRig(t)
	g.looks("s-codex", taskread.Pass{}, nil)
	g.handoffs.EXPECT().Assign(mock.Anything, g.work.ID.Hex(), mock.Anything).Return(nil, task.ErrAlreadyAssigned).Once()
	g.start()
	assert.Contains(t, g.refused("assign_task", g.assignArgs()), task.ErrAlreadyAssigned.Error())
}
