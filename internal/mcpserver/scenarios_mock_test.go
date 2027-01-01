package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// create_task hands the scenario texts to the service and shows what is stored; when they
// are refused it says that the task exists already, or the agent creates it again.
func TestMCP_CreateTaskWithScenarios(t *testing.T) {
	r := newRig(t)
	made := r.newTask("WORK-2", "with scenarios")
	made.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "ui", Text: "@ui\nThen it shows"}, {ID: "S2", Tag: "manual", Text: "Then the owner is happy"}}
	r.has(made)
	r.tasks.Service.EXPECT().Create(mock.Anything, mock.Anything).Return(made, nil).Twice()
	texts := []string{"@ui\nThen it shows", "Then the owner is happy"}
	r.tasks.ScenarioEditor.EXPECT().SetScenarios(mock.Anything, made.ID.Hex(), []task.ScenarioInput{{Text: texts[0]}, {Text: texts[1]}}).Return(made, nil).Once()
	r.serve()
	args := map[string]any{"project_key": "WORK", "title": "with scenarios", "scenarios": texts}

	got := r.must("create_task", args)
	assert.Contains(t, got, `"id":"S1","tag":"ui"`)
	assert.Contains(t, got, `"id":"S2","tag":"manual"`)

	r.tasks.ScenarioEditor.EXPECT().SetScenarios(mock.Anything, made.ID.Hex(), mock.Anything).Return(nil, errx.Validation("S1: no Then")).Once()
	got = r.refused("create_task", args)
	assert.Contains(t, got, "WORK-2 was created, but its scenarios were refused: ")
	assert.Contains(t, got, "no Then")
}

// update_task checks the new list before its first write, so a refused one leaves the
// task as it was; an empty list is sent as such.
func TestMCP_UpdateTaskScenarios(t *testing.T) {
	r := newRig(t)
	r.serve()
	args := map[string]any{"task_key": "WORK-1", "title": "new", "scenarios": []map[string]any{}}
	r.tasks.ScenarioEditor.EXPECT().CheckScenarios(mock.Anything, r.work.ID.Hex(), []task.ScenarioInput{}).
		Return(errx.Forbidden("you held this task's claim: S1 would be removed")).Once()
	assert.Contains(t, r.refused("update_task", args), "S1 would be removed")

	r.tasks.ScenarioEditor.EXPECT().CheckScenarios(mock.Anything, r.work.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: "Then ok"}}).Return(nil).Once()
	r.updates(r.work, func(in *task.UpdateInput) bool { return *in.Title == "new" }, nil)
	r.tasks.ScenarioEditor.EXPECT().SetScenarios(mock.Anything, r.work.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: "Then ok"}}).Return(r.work, nil).Once()
	args["scenarios"] = []map[string]any{{"id": "S1", "text": "Then ok"}}
	r.must("update_task", args)
}

// get_task shows where the review against the PRD stands, with the agent's quote as its
// own claim, and a refused claim says why.
func TestMCP_TaskThatAwaitsItsReview(t *testing.T) {
	r := newRig(t)
	r.work.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, At: utc.Now(), OwnerAsked: "cut the render step today"}
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Once()
	got := r.serve().must("get_task", map[string]any{"task_key": "WORK-1"})
	for _, want := range []string{`"prd_review":{"state":"pending","awaiting":true`, `"owner_asked":"cut the render step today"`} {
		assert.Contains(t, got, want)
	}
}

// What the agent says the owner asked for reaches the service with the new task.
func TestMCP_CreateTaskPassesOwnerAsked(t *testing.T) {
	r := newRig(t)
	r.tasks.Service.EXPECT().Create(mock.Anything, mock.MatchedBy(func(in *task.CreateInput) bool {
		return in.OwnerAsked == "cut the render step" && in.ProjectID == r.project.ID.Hex()
	})).Return(r.work, nil).Once()
	r.serve().must("create_task", map[string]any{"project_key": "WORK", "title": "Cut", "owner_asked": "cut the render step"})
}
