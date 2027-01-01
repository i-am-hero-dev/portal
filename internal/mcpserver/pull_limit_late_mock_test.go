package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// lateBackRig is a run rig whose reads of the back answer in turn.
func lateBackRig(t *testing.T, first, last *orchmodel.Back) (*handRig, *mocks.Orchestrators) {
	t.Helper()
	h := newHandRig(t)
	h.as = asToken(h.orchestratorToken())
	who := mocks.NewOrchestrators(t)
	who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return([]string{"s-codex"}, nil).Maybe()
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().CanTake(mock.Anything, mock.Anything, "s-codex").Return(true, nil).Maybe()
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(first, nil).Once()
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(last, nil).Once()
	h.withOrchestrators(who)
	return h, who
}

// starts makes start_run of h ask the last look, as the runner does.
func (h *handRig) startsAfterLastLook(who *mocks.Orchestrators) {
	h.t.Helper()
	starter := mocks.NewExecutorStarter(h.t)
	h.cfg.Runs = startingRuns{mocks.NewRuns(h.t), mocks.NewRunStarter(h.t), starter}
	h.withOrchestrators(who)
	starter.EXPECT().StartExecutor(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *taskmodel.Task, may func(context.Context) error) (*mcpserver.RunView, error) {
		if err := may(ctx); err != nil {
			return nil, err
		}
		return &mcpserver.RunView{}, nil
	}).Once()
}

func TestMCP_TheBackIsReadAgainAtTheLastLook(t *testing.T) {
	back := &orchmodel.Back{State: orchmodel.AuthorGone}
	t.Run("assign_task, a back appears", func(t *testing.T) {
		h, who := lateBackRig(t, nil, back)
		who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Once() // the limit is reached after it
		h.assigns(func(task.AssignInput) bool { return true })
		h.sends("s-codex", nil, "yours")

		h.must("assign_task", toSession("s-codex"))
	})
	t.Run("assign_task, the back lapses", func(t *testing.T) {
		h, who := lateBackRig(t, back, nil)
		who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(errx.Conflict(atLimit)).Once()
		a := h.assigns(func(task.AssignInput) bool { return true })
		h.givesUp(a, true)
		h.hands.EXPECT().CancelAssignment(mock.Anything, h.work.ID.Hex(), a).Return(nil).Once()

		assert.Contains(t, h.refused("assign_task", toSession("s-codex")), atLimit)
	})
	t.Run("start_run, a back appears", func(t *testing.T) {
		h, who := lateBackRig(t, nil, back)
		who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Once()
		h.startsAfterLastLook(who)

		h.must("start_run", map[string]any{"task_key": "WORK-1"})
	})
	t.Run("start_run, the back lapses", func(t *testing.T) {
		h, who := lateBackRig(t, back, nil)
		who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(errx.Conflict(atLimit)).Once()
		h.startsAfterLastLook(who)

		assert.Contains(t, h.refused("start_run", map[string]any{"task_key": "WORK-1"}), atLimit)
	})
}

func TestMCP_AssignTask_EndedWhileTheCountIsRead(t *testing.T) {
	for name, end := range map[string]func(a taskmodel.Assignment) *taskmodel.Assignment{
		"withdrawn": func(taskmodel.Assignment) *taskmodel.Assignment { return nil },
		"replaced":  func(a taskmodel.Assignment) *taskmodel.Assignment { a.ID = bson.NewObjectID(); return &a },
		"expired": func(a taskmodel.Assignment) *taskmodel.Assignment {
			a.ExpiresAt = utc.Now().Add(-time.Second)
			return &a
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, who := limitRig(t)
			a := h.assigns(func(task.AssignInput) bool { return true })
			who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Once()
			who.EXPECT().MayStartNew(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *taskmodel.Task) error {
				h.work.Assignment = end(*a)
				return nil
			}).Once()
			h.givesUp(a, true)
			h.hands.EXPECT().CancelAssignment(mock.Anything, h.work.ID.Hex(), a).Return(nil).Once() // by its id

			h.refused("assign_task", toSession("s-codex")) // no SendAs is expected
		})
	}
}

// A back that comes up during the dispatch follows the rules of a back.
func TestMCP_ABackOfTheLastLookFollowsItsRules(t *testing.T) {
	free := &orchmodel.Back{State: orchmodel.AuthorFree, SessionID: "s-author"}
	for name, c := range map[string]struct {
		back *orchmodel.Back
		want string
	}{
		"its author is free": {back: free, want: "s-author, which wrote the commit, is free"},
		"the session is not": {back: &orchmodel.Back{State: orchmodel.AuthorGone}, want: "session s-codex is not free"},
	} {
		t.Run("assign_task, "+name, func(t *testing.T) {
			h, who := lateBackRig(t, nil, c.back)
			who.EXPECT().CanTake(mock.Anything, mock.Anything, "s-codex").Unset()
			who.EXPECT().CanTake(mock.Anything, mock.Anything, "s-codex").Return(false, nil).Maybe()
			who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Once()
			a := h.assigns(func(task.AssignInput) bool { return true })
			h.givesUp(a, true)
			h.hands.EXPECT().CancelAssignment(mock.Anything, h.work.ID.Hex(), a).Return(nil).Once()

			assert.Contains(t, h.refused("assign_task", toSession("s-codex")), c.want) // nothing is sent
		})
	}
	t.Run("start_run, its author is free", func(t *testing.T) {
		h, who := lateBackRig(t, nil, free)
		who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Once()
		h.startsAfterLastLook(who)

		assert.Contains(t, h.refused("start_run", map[string]any{"task_key": "WORK-1"}), "is free. Assign it there")
	})
}
