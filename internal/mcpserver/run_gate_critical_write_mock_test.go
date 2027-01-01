package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// The priority or the open steps change in the last read before the write of each tool.
func TestMCP_CriticalRuleIsAskedAtTheWrite(t *testing.T) {
	const high, critical = taskmodel.PriorityHigh, taskmodel.PriorityCritical
	orders := map[string]struct {
		before, after string // the priority of the task, before and after the change
		open          *orchestrator.CriticalStep
		refused       bool
	}{
		"a critical step opens":           {high, high, unread, true},
		"the target is lowered":           {critical, high, unread, true},
		"the target is raised":            {high, critical, unread, false},
		"the last step is taken in time":  {high, high, nil, false},
		"the target is lowered, no steps": {critical, high, nil, false},
	}
	calls := map[string]map[string]any{
		"assign_task":  {"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"},
		"start_run":    {"task_key": "WORK-1"},
		"start_review": {"task_key": "WORK-1", "sha": handSHA, "reviewer": "Codex"},
	}
	for tool, args := range calls {
		for name, order := range orders {
			t.Run(tool+", "+name, func(t *testing.T) {
				h := newHandRig(t)
				h.as = asToken(h.orchestratorToken())
				change := func() { h.work.Priority = order.after }
				who := mocks.NewOrchestrators(t)
				who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
				who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return([]string{"s-codex"}, nil).Maybe()
				who.EXPECT().Back(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
				who.EXPECT().MayStartNew(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *taskmodel.Task) error {
					change()
					return nil
				}).Maybe()
				attempts := map[bool]int{true: 2, false: 1}[order.refused]
				asked := 1 // at the write
				if tool != "assign_task" && order.before != critical {
					asked++ // and early, for a text to settle
				}
				if order.after != critical || order.before != critical {
					who.EXPECT().CriticalStep(mock.Anything, h.project.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*orchestrator.CriticalStep, error) {
						return order.open, nil
					}).Maybe()
					if order.after != critical {
						t.Cleanup(func() { who.AssertNumberOfCalls(t, "CriticalStep", attempts*asked) })
					}
				}
				hosted := mocks.NewHostedReviews(t)
				hosted.EXPECT().Ready(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *taskmodel.Task, string) error {
					change() // the last read of a hosted review
					return nil
				}).Maybe()
				hosted.EXPECT().ByCodex(mock.Anything, mock.Anything).Return(false, nil).Maybe()
				starter := mocks.NewExecutorStarter(t)
				starter.EXPECT().StartExecutor(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *taskmodel.Task, may func(context.Context) error) (*mcpserver.RunView, error) {
					if err := may(ctx); err != nil {
						return nil, err
					}
					return &mcpserver.RunView{}, nil
				}).Maybe()
				limits := mocks.NewLimitWaits(t)
				limits.EXPECT().LimitWaits(mock.Anything).Return(nil, nil).Maybe()
				h.cfg.Runs = runsWithLimits{mocks.NewRuns(t), starter, mocks.NewRunStarter(t), limits}
				h.work.Status = taskmodel.StatusReview
				h.serve(func(s *mcpserver.Server) {
					s.WithOrchestrators(who)
					s.WithHostedReviews(hosted)
				})

				h.work.Priority = order.before
				if order.refused {
					for range 2 { // a retry is held to the same
						h.work.Priority = order.before
						assert.Contains(t, h.refused(tool, args), "of the critical task WORK-9")
					}
					return
				}
				switch tool {
				case "assign_task":
					h.assigns(func(in task.AssignInput) bool { return in.SessionID == "s-codex" })
					h.sends("s-codex", nil, "yours")
				case "start_review":
					h.startsHold()
					hosted.EXPECT().Start(mock.Anything, mock.Anything).Return(nil).Once()
				}
				h.must(tool, args)
			})
		}
	}
}

// Without a listed session assign_task cannot settle a text: the refusal says who has to act.
func TestMCP_CriticalTextWithoutASession(t *testing.T) {
	const owner = "the owner has to list one"
	settle := &orchestrator.CriticalStep{TaskKey: "WORK-9", Step: orchestrator.CriticalSettle}
	for name, args := range map[string]map[string]any{
		"start_run":    {"task_key": "WORK-1"},
		"start_review": {"task_key": "WORK-1", "sha": handSHA, "reviewer": "Codex"},
	} {
		for listed, said := range map[string]bool{"": true, "s-codex": false} {
			t.Run(name+" "+listed, func(t *testing.T) {
				h, who := criticalRig(t, strings.Fields(listed)...)
				h.work.Priority = taskmodel.PriorityHigh
				who.EXPECT().CriticalStep(mock.Anything, h.project.ID).Return(settle, nil).Twice()
				for range 2 { // a retry says the same
					refusal := h.refused(name, args)
					assert.Contains(t, refusal, "of the critical task WORK-9")
					assert.Equal(t, said, strings.Contains(refusal, owner), refusal)
				}
			})
		}
	}
}
