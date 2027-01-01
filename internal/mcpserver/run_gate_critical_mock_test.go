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
	"iamhero.dev/internal/taskread"
)

var unread = &orchestrator.CriticalStep{TaskKey: "WORK-9", Step: orchestrator.CriticalUnread}

var askedDecision = &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, Body: "Keep them. Recommended."}

func criticalRig(t *testing.T, listed ...string) (*handRig, *mocks.Orchestrators) {
	t.Helper()
	return criticalRigRefusing(t, competing{}, listed...)
}

// competing are the other refusals a start or a review can run into.
type competing struct{ executor, ready error }

func criticalRigRefusing(t *testing.T, other competing, listed ...string) (*handRig, *mocks.Orchestrators) {
	t.Helper()
	h, who := runRig(t)
	h.open = append(h.open, h.openSession("codex-1", "reader"))
	who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return(listed, nil).Maybe()
	who.EXPECT().ReviewSessions(mock.Anything, mock.Anything).Return([]string{"codex-1"}, nil).Maybe()
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	limits := mocks.NewLimitWaits(t)
	limits.EXPECT().LimitWaits(mock.Anything).Return(nil, nil).Maybe()
	starter := mocks.NewExecutorStarter(t)
	starter.EXPECT().StartExecutor(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *taskmodel.Task, may func(context.Context) error) (*mcpserver.RunView, error) {
		if other.executor != nil {
			return nil, other.executor
		}
		if err := may(ctx); err != nil {
			return nil, err
		}
		return &mcpserver.RunView{}, nil
	}).Maybe()
	h.cfg.Runs = runsWithLimits{mocks.NewRuns(t), starter, mocks.NewRunStarter(t), limits}
	h.work.Status = taskmodel.StatusReview
	h.comments.CommentService.ExpectedCalls = nil
	h.comments.CommentService.EXPECT().ListByTask(mock.Anything, h.work.ID.Hex()).Return([]*taskmodel.Comment{askedDecision}, nil).Maybe()
	hosted := mocks.NewHostedReviews(t) // Start is not expected: a refusal starts no session
	hosted.EXPECT().Ready(mock.Anything, mock.Anything, mock.Anything).Return(other.ready).Maybe()
	hosted.EXPECT().ByCodex(mock.Anything, mock.Anything).Return(false, nil).Maybe()
	reader := mocks.NewTaskReader(t)
	reader.EXPECT().Check(mock.Anything, mock.Anything, mock.Anything).Return(taskread.Pass{}, nil).Maybe()
	reader.EXPECT().ForSession(mock.Anything, mock.Anything, mock.Anything).Return(taskread.Pass{}, nil).Maybe()
	reader.EXPECT().HandedOut(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	h.serve(func(s *mcpserver.Server) {
		s.WithOrchestrators(who)
		s.WithHostedReviews(hosted)
		s.WithTaskReader(reader)
	})
	return h, who
}

// The rig's handoffs, sender and starter expect no call: a refusal records and starts nothing.
func TestMCP_CriticalStepStopsALowerTask(t *testing.T) {
	reading := func(extra map[string]any) map[string]any {
		extra["task_key"], extra["reviewer"] = "WORK-1", "Codex"
		return extra
	}
	for name, args := range map[string]map[string]any{
		"assign_task":                         {"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"},
		"start_run":                           {"task_key": "WORK-1"},
		"start_review":                        reading(map[string]any{"sha": handSHA}),
		"start_review of a text":              reading(map[string]any{"kind": "task"}),
		"start_review of decision":            reading(map[string]any{"kind": "decision", "comment_id": askedDecision.ID.Hex()}),
		"start_review of a text by a session": reading(map[string]any{"kind": "task", "session_id": "codex-1"}),
	} {
		tool, _, _ := strings.Cut(name, " ")
		t.Run(name, func(t *testing.T) {
			h, who := criticalRig(t, "s-codex")
			h.work.Priority = taskmodel.PriorityHigh
			asked := 2 // early, for a text to settle, and at the write
			if name == "assign_task" || name == "start_review of decision" {
				asked = 1
			}
			who.EXPECT().CriticalStep(mock.Anything, h.project.ID).Return(unread, nil).Times(asked)
			assert.Contains(t, h.refused(tool, args), "of the critical task WORK-9 nobody reviews it")

			settle := &orchestrator.CriticalStep{TaskKey: "WORK-9", Step: orchestrator.CriticalSettle}
			who.EXPECT().CriticalStep(mock.Anything, h.project.ID).Return(settle, nil).Twice()
			for range 2 { // a retry says the same
				// a literal of its own: the answer has to name the one step that is left
				assert.Contains(t, h.refused(tool, args), "of the critical task WORK-9 the review of its text sent it back: "+
					"no work on it starts, only assign_task can give a session the step to settle the text")
			}
		})
	}
}

// Once nothing is open the refused call goes through; a critical task and a person are never asked.
func TestMCP_CriticalStepLetsTheCallThrough(t *testing.T) {
	for name, setup := range map[string]func(h *handRig, who *mocks.Orchestrators){
		"every step has somebody": func(h *handRig, who *mocks.Orchestrators) {
			who.EXPECT().CriticalStep(mock.Anything, h.project.ID).Return(nil, nil).Once()
		},
		"the task is critical": func(h *handRig, _ *mocks.Orchestrators) { h.work.Priority = taskmodel.PriorityCritical },
		"the caller is no orchestrator run": func(h *handRig, _ *mocks.Orchestrators) {
			h.as = ownerKey(h.orchestratorToken().Scopes)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, who := criticalRig(t, "s-codex")
			h.work.Priority = taskmodel.PriorityHigh
			setup(h, who)
			h.assigns(func(in task.AssignInput) bool { return in.SessionID == "s-codex" })
			h.sends("s-codex", nil, "yours")
			h.must("assign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-codex", "text": "yours"})
		})
	}
}
