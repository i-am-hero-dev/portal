package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const atLimit = "the project has 4 open pull requests, the limit is 4"

// limitRig is a run rig whose limit of open pull requests the case answers.
func limitRig(t *testing.T) (*handRig, *mocks.Orchestrators) {
	t.Helper()
	h := newHandRig(t)
	h.as = asToken(h.orchestratorToken())
	who := mocks.NewOrchestrators(t)
	who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return([]string{"s-codex"}, nil).Maybe()
	who.EXPECT().Back(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	h.withOrchestrators(who)
	return h, who
}

// A new, a moved and a queued assignment are all new starts: each is refused, and the
// assignment the task had stays.
func TestMCP_AssignTask_TheLimitStopsANewStart(t *testing.T) {
	for name, prepare := range map[string]func(h *handRig){
		"new": func(*handRig) {},
		"moved after a withdrawal": func(h *handRig) {
			h.work.LastAssignmentEnd = &taskmodel.AssignmentEnd{ID: bson.NewObjectID(), SessionID: "s-other", AssignedAt: utc.Now().Add(-time.Hour), EndedAt: utc.Now(), How: taskmodel.EndWithdrawn, Recalled: true}
		},
		"queued behind other work": func(h *handRig) {
			other := bson.NewObjectID()
			h.open[0].TaskID, h.open[0].TaskKey = &other, "WORK-2"
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, who := limitRig(t)
			prepare(h)
			before, ended := h.work.Assignment, h.work.LastAssignmentEnd
			who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(errx.Conflict(atLimit)).Once()

			// No assignment and no message: the mocks expect neither.
			assert.Contains(t, h.refused("assign_task", toSession("s-codex")), atLimit)
			assert.Same(t, before, h.work.Assignment)
			assert.Same(t, ended, h.work.LastAssignmentEnd)
		})
	}
}

func TestMCP_AssignTask_TheLimitIsReachedBeforeTheMessage(t *testing.T) {
	h, who := limitRig(t)
	who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Once()
	who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(errx.Conflict(atLimit)).Once()
	a := h.assigns(func(task.AssignInput) bool { return true })
	h.givesUp(a, true)
	h.hands.EXPECT().CancelAssignment(mock.Anything, h.work.ID.Hex(), a).Return(nil).Once()

	assert.Contains(t, h.refused("assign_task", toSession("s-codex")), atLimit)
}

// The count is read once before the message: a message that is stored stays.
func TestMCP_AssignTask_TheCountIsReadTwice(t *testing.T) {
	h, who := limitRig(t)
	who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Twice()
	h.assigns(func(task.AssignInput) bool { return true })
	h.sends("s-codex", nil, "yours")

	h.must("assign_task", toSession("s-codex"))
}

func TestMCP_AssignTask_WhatTheLimitDoesNotStop(t *testing.T) {
	h, _ := limitRig(t) // MayStartNew is not expected: a person is not held to the limit
	h.as = ownerKey(h.orchestratorToken().Scopes)
	h.assigns(func(task.AssignInput) bool { return true })
	h.sends("s-codex", nil, "yours")

	h.must("assign_task", toSession("s-codex"))
}

func TestMCP_StartRun_ThePullLimit(t *testing.T) {
	for name, last := range map[string]bool{"at the first look": false, "at the last look": true} {
		t.Run(name, func(t *testing.T) {
			h, who := limitRig(t)
			starter := mocks.NewExecutorStarter(t)
			h.cfg.Runs = startingRuns{mocks.NewRuns(t), mocks.NewRunStarter(t), starter}
			h.withOrchestrators(who)
			if last {
				who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(nil).Once()
				starter.EXPECT().StartExecutor(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *taskmodel.Task, may func(context.Context) error) (*mcpserver.RunView, error) {
					return nil, may(ctx)
				}).Once()
			}
			who.EXPECT().MayStartNew(mock.Anything, mock.Anything).Return(errx.Conflict(atLimit)).Once()

			assert.Contains(t, h.refused("start_run", map[string]any{"task_key": "WORK-1"}), atLimit)
		})
	}
}

// A back is no new start, whatever the count says: the mock expects no question.
func TestMCP_TheLimitDoesNotAskAboutABack(t *testing.T) {
	for _, tool := range []string{"assign_task", "start_run"} {
		t.Run(tool, func(t *testing.T) {
			h := newHandRig(t)
			h.as = asToken(h.orchestratorToken())
			who := mocks.NewOrchestrators(t)
			who.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			who.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			who.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return([]string{"s-codex"}, nil).Maybe()
			who.EXPECT().Back(mock.Anything, mock.Anything).Return(&orchmodel.Back{State: orchmodel.AuthorGone}, nil)
			who.EXPECT().CanTake(mock.Anything, mock.Anything, "s-codex").Return(true, nil).Maybe()
			who.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			starter := mocks.NewExecutorStarter(t)
			h.cfg.Runs = startingRuns{mocks.NewRuns(t), mocks.NewRunStarter(t), starter}
			h.withOrchestrators(who)
			if tool == "start_run" {
				starter.EXPECT().StartExecutor(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *taskmodel.Task, may func(context.Context) error) (*mcpserver.RunView, error) {
					return &mcpserver.RunView{}, may(ctx)
				}).Once()
				h.must("start_run", map[string]any{"task_key": "WORK-1"})
				return
			}
			h.assigns(func(task.AssignInput) bool { return true })
			h.sends("s-codex", nil, "yours")
			h.must("assign_task", toSession("s-codex"))
		})
	}
}

// A text to settle is no new start either.
func TestMCP_TheLimitDoesNotAskAboutAText(t *testing.T) {
	g := newGateToolRig(t)
	g.orchestrators = mocks.NewOrchestrators(t)
	g.orchestrators.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	g.orchestrators.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	g.orchestrators.EXPECT().TaskSessions(mock.Anything, mock.Anything).Return([]string{"s-codex"}, nil).Maybe()
	g.orchestrators.EXPECT().Back(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	g.orchestrators.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	g.as = asToken(&apitokenmodel.Token{
		RunID: "r1", RunRole: apitokenmodel.RoleOrchestrator, ProjectKey: g.project.Key, ProjectID: g.project.ID.Hex(),
		Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite},
	})
	p := g.sentBack()
	g.looks("s-codex", p, nil)
	g.assigns()
	g.looks("s-codex", p, nil)
	g.queues("s-codex", nil)
	g.start()

	g.must("assign_task", g.assignArgs())
}
