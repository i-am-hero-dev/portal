package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/utc"
)

// sentBack makes the gate answer that the text was sent back, at both looks.
func (g *gateToolRig) sentBack() taskread.Pass {
	g.work.Reading = &taskmodel.Reading{ID: bson.NewObjectID(), Hash: g.work.TextHash(), Outcome: taskmodel.ReadingBack}
	id := g.work.Reading.ID
	return taskread.Pass{Settle: &id}
}

// A text that was sent back hands out the step to settle it: the message says so, is shown
// only while the step runs, and it is no hand-out of the work.
func TestMCP_AssignTheSettleStep(t *testing.T) {
	g := newGateToolRig(t)
	p := g.sentBack()
	g.looks("s-codex", p, nil)
	g.assigns()
	g.looks("s-codex", p, nil)
	g.queues("s-codex", func(ctx context.Context, text string) error {
		assert.Contains(t, text, "is its text, not the work")
		assert.Contains(t, text, p.Settle.Hex())
		assert.True(t, agentmsg.SettlesFrom(ctx))
		return nil
	})
	g.start()
	text := g.must("assign_task", g.assignArgs())
	assert.Contains(t, text, `"step":"settle_text"`)
	require.NotNil(t, g.work.Assignment.Settle)
	assert.Equal(t, "settle_text", mcpserver.InFlightViewOf(g.work).Assignment.Step, "work_in_flight says which step it is")
}

// Only the session that still has the step is told of it: an assignment withdrawn, given to
// another or run out while the message was on its way refuses the call, and a stored message
// is taken back. One that a session has already counts as sent.
func TestMCP_AssignmentEndedBeforeItsMessage(t *testing.T) {
	withdrawn := func(g *gateToolRig) { g.work.Assignment = nil }
	other := func(g *gateToolRig) {
		g.work.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "codex-0199-ab", ExpiresAt: utc.Now().Add(3600e9)}
	}
	ranOut := func(g *gateToolRig) { g.work.Assignment.ExpiresAt = utc.Now() }
	for name, c := range map[string]struct {
		ends func(g *gateToolRig)
		// stored: it ends while the message is stored, else before.
		stored  bool
		recall  []any // what Recall answers, nil: it is not asked
		refused bool
	}{
		"withdrawn before":           {withdrawn, false, nil, true},
		"given to another before":    {other, false, nil, true},
		"withdrawn while stored":     {withdrawn, true, []any{true, nil}, true},
		"given to another meanwhile": {other, true, []any{true, nil}, true},
		"it ran out while stored":    {ranOut, true, []any{true, nil}, true},
		"the session has it already": {withdrawn, true, []any{false, nil}, false},
		"taking it back fails":       {withdrawn, true, []any{false, errors.New("away")}, false},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGateToolRig(t)
			p := g.sentBack()
			g.looks("s-codex", p, nil)
			g.assigns()
			last := g.looks("s-codex", p, nil)
			if c.stored {
				g.queues("s-codex", func(context.Context, string) error { c.ends(g); return nil })
			} else {
				last.Run(func(mock.Arguments) { c.ends(g) })
			}
			if c.recall != nil {
				g.messages.EXPECT().Recall(mock.Anything, g.itsMessage()).Return(c.recall[0].(bool), asError(c.recall[1])).Once()
			}
			if c.refused {
				g.cancels()
			}
			g.start()
			if c.refused {
				assert.Contains(t, g.refused("assign_task", g.assignArgs()), task.ErrHandoffChanged.Error())
				return
			}
			g.must("assign_task", g.assignArgs())
		})
	}
}

func asError(v any) error {
	err, _ := v.(error)
	return err
}

// Who settles a text does not claim the task: the refusal of the task service says so.
func TestMCP_ClaimWhileTheTextIsSettled(t *testing.T) {
	g := newGateToolRig(t)
	g.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, g.work.ID.Hex(), mock.Anything, mock.Anything).Return(nil, task.ErrTextBeingSettled).Once()
	g.start()
	assert.Contains(t, g.refused("claim_task", map[string]any{"task_key": "WORK-1"}), "do not claim it")
}
