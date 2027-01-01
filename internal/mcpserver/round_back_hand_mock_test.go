package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// A task that a review sent back does not wait behind the other work of a session, so a
// run that names a busy one hands nothing out and is told who will.
func TestAssignTask_ABackWaitsForAFreeSession(t *testing.T) {
	r := newRoundRig(t)
	r.openSessions()
	o := mcpmocks.NewOrchestrators(t)
	o.EXPECT().Silent(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	o.EXPECT().CriticalStep(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	o.EXPECT().SilentOf(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	o.EXPECT().TaskSessions(mock.Anything, r.project.ID).Return([]string{"s-busy"}, nil).Maybe()
	o.EXPECT().Back(mock.Anything, mock.Anything).Return(&orchmodel.Back{}, nil).Once()
	o.EXPECT().CanTake(mock.Anything, mock.Anything, "s-busy").Return(false, nil).Once()
	tok := &tokenmodel.Token{
		RunID: r.work.ID.Hex(), RunRole: tokenmodel.RoleOrchestrator, ProjectID: r.project.ID.Hex(), ProjectKey: "WORK",
		Scopes: []string{tokenmodel.ScopeTasksRead, tokenmodel.ScopeTasksWrite, tokenmodel.ScopeTasksDispatch},
	}
	r.as = func(ctx context.Context) context.Context { return tokenhandlers.WithToken(ctx, tok) }
	r.serve(r.orchestrating(o))
	out := r.refused("assign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-busy", "text": "WORK-1 is yours"})
	assert.Contains(t, out, "iamhero gives it to the first one that is free")
}

// The record comes before the message: a task that waits for another session gets neither.
func TestAssignTask_AnAssignedTaskSendsNothing(t *testing.T) {
	r := newRoundRig(t)
	r.openSessions()
	r.work.Status = taskmodel.StatusTodo
	r.handoffs.EXPECT().Assign(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(nil, task.ErrAlreadyAssigned).Once()
	r.tasks.Service.EXPECT().List(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	out := r.serve().refused("assign_task", map[string]any{"task_key": "WORK-1", "session_id": "s-free", "text": "WORK-1 is yours"})
	assert.Contains(t, out, "already assigned")
}
