package mcpserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// claims expects a claim of s for ttl; it is stored.
func (r *rig) claims(s *taskmodel.Task, ttl time.Duration) {
	r.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, s.ID.Hex(), ttl, "").RunAndReturn(func(context.Context, string, time.Duration, string) (*taskmodel.Task, error) {
		s.Claim = &taskmodel.Claim{ActorID: r.caller.ID, ActorName: r.caller.Name, ExpiresAt: utc.Now().Add(time.Hour)}
		return s, nil
	}).Once()
}

func (r *rig) releases(s *taskmodel.Task) {
	r.tasks.Service.EXPECT().Release(mock.Anything, s.ID.Hex()).RunAndReturn(func(context.Context, string) (*taskmodel.Task, error) {
		s.Claim = nil
		return s, nil
	}).Once()
}

// Who may take or give back a claim is the rule of the task service: the tool passes the
// lease on, shows the claim, and says why it was refused.
func TestMCP_ClaimAndRelease(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusInProgress
	r.claims(r.work, time.Hour)
	r.releases(r.work)
	r.serve()

	text := r.must("claim_task", map[string]any{"task_key": "WORK-1", "ttl_minutes": 60})
	assert.Contains(t, text, "claim_until")
	assert.Contains(t, text, `"claimed_by":"work agent"`)
	assert.NotContains(t, r.must("release_task", map[string]any{"task_key": "WORK-1"}), "claim_until")

	r.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, r.work.ID.Hex(), time.Duration(0), "").Return(nil, task.ErrTaskClaimed).Once()
	assert.Contains(t, r.refused("claim_task", map[string]any{"task_key": "WORK-1"}), "claimed by another")
	r.tasks.Service.EXPECT().Release(mock.Anything, r.work.ID.Hex()).Return(nil, task.ErrClaimNotHeld).Once()
	assert.Contains(t, r.refused("release_task", map[string]any{"task_key": "WORK-1"}), "do not hold the claim")
}

// Claiming a todo task moves it to in_progress; a task in another status keeps it, and a
// workflow that refuses the move does not undo the claim.
func TestMCP_ClaimStartsATodoTask(t *testing.T) {
	starts := func(in *task.UpdateInput) bool { return in.Status != nil && *in.Status == taskmodel.StatusInProgress }
	t.Run("todo", func(t *testing.T) {
		r := newRig(t)
		r.claims(r.work, 0)
		r.updates(r.work, starts, func() { r.work.Status = taskmodel.StatusInProgress })
		assert.Contains(t, r.serve().must("claim_task", map[string]any{"task_key": "WORK-1"}), `"status":"in_progress"`)
	})
	t.Run("on hold", func(t *testing.T) {
		for from, moves := range map[string]bool{taskmodel.StatusTodo: true, taskmodel.StatusInProgress: false} {
			t.Run("from "+from, func(t *testing.T) {
				r := newRig(t)
				r.work.Status, r.work.HeldFrom = taskmodel.StatusHold, from
				r.claims(r.work, 0)
				if moves {
					r.updates(r.work, starts, nil)
				}
				assert.Contains(t, r.serve().must("claim_task", map[string]any{"task_key": "WORK-1"}), `"status":"hold"`)
			})
		}
	})
	t.Run("review", func(t *testing.T) {
		r := newRig(t)
		r.work.Status = taskmodel.StatusReview
		r.claims(r.work, 0)
		assert.Contains(t, r.serve().must("claim_task", map[string]any{"task_key": "WORK-1"}), `"status":"review"`)
	})
	t.Run("the workflow refuses", func(t *testing.T) {
		r := newRig(t)
		r.claims(r.work, 0)
		r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(starts)).Return(nil, errors.New("no such step")).Once()
		text := r.serve().must("claim_task", map[string]any{"task_key": "WORK-1"})
		assert.Contains(t, text, `"status":"todo"`)
		assert.Contains(t, text, "claim_until")
	})
}

// claim_task with session_id links that session to the task even when the hook is silent,
// so the task's last session is known after release_task, which ends the link.
func TestMCP_ClaimWithSessionIDLinksSession(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusInProgress
	links := mocks.NewSessionBinder(t)
	ends := mocks.NewSessionReleaser(t)
	r.cfg.SessionBinder, r.cfg.SessionReleaser = links, ends
	r.claims(r.work, 0)
	r.releases(r.work)
	links.EXPECT().BindInterval(mock.Anything, "sess-1", mock.MatchedBy(func(b eventmodel.Binding) bool {
		return b.TaskID == r.work.ID && b.TaskKey == "WORK-1" && !b.ID.IsZero()
	}), mock.Anything).Return(nil).Once()
	ends.EXPECT().EndTask(mock.Anything, "sess-1", eventmodel.Binding{TaskID: r.work.ID, TaskKey: "WORK-1"}, mock.Anything).Return(nil).Once()
	r.serve()

	r.must("claim_task", map[string]any{"task_key": "WORK-1", "session_id": "sess-1"})
	r.must("release_task", map[string]any{"task_key": "WORK-1", "session_id": "sess-1"})
	r.refused("claim_task", map[string]any{"task_key": "WORK-1", "session_id": strings.Repeat("x", 201)})
}
