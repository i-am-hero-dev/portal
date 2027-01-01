package mcpserver_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/mcpserver"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// summarises gives the task service the one read of a list, and the read of what
// the listed tasks wait for.
func (r *rig) summarises() (*mcpmocks.SummaryReader, *taskmocks.Holds) {
	reader, holds := mcpmocks.NewSummaryReader(r.t), taskmocks.NewHolds(r.t)
	r.cfg.Tasks = struct {
		*taskMocks
		*mcpmocks.SummaryReader
	}{r.tasks, reader}
	r.cfg.Holds = holds
	return reader, holds
}

func (r *rig) listed(args map[string]any) mcpserver.ListTasksOut {
	var out mcpserver.ListTasksOut
	require.NoError(r.t, json.Unmarshal([]byte(r.must("list_tasks", args)), &out))
	return out
}

func keysListed(out mcpserver.ListTasksOut) []string {
	keys := make([]string, 0, len(out.Tasks))
	for i := range out.Tasks {
		keys = append(keys, out.Tasks[i].Key)
	}
	return keys
}

// A filtered list is one read and one question about waits, however many tasks:
// subtasks are listed with their parent's key, in the order they were read.
func TestListTasks_FindsSubtasksByStatus(t *testing.T) {
	r := newRig(t)
	reader, holds := r.summarises()
	sub, other := r.newTask("WORK-3", "a subtask"), r.newTask("WORK-2", "other")
	sub.Status, other.Status, sub.ParentTaskID = taskmodel.StatusInProgress, taskmodel.StatusInProgress, &r.work.ID
	reader.EXPECT().ListSummaries(mock.Anything, mock.MatchedBy(func(f *task.SummaryFilter) bool {
		return len(f.ProjectIDs) == 1 && f.ProjectIDs[0] == r.project.ID && f.Status == taskmodel.StatusInProgress && len(f.Refs) == 0
	})).Return(tasksOf(sub, other, r.work), map[bson.ObjectID]string{r.work.ID: "WORK-1"}, nil).Once()
	holds.EXPECT().Holds(mock.Anything, tasksOf(sub, other)).Return(nil, nil).Once()
	r.serve()

	out := r.listed(map[string]any{"project_key": "WORK", "status": taskmodel.StatusInProgress})
	assert.Equal(t, []string{"WORK-3", "WORK-2"}, keysListed(out), "the todo parent is filtered out")
	assert.Equal(t, "WORK-1", out.Tasks[0].ParentKey)
}

// Named tasks are asked for by their stored forms, whatever the status on the
// way, and answered with the keys of what they name and what was not found.
func TestListTasks_NamedTasksAreReadAlone(t *testing.T) {
	r := newRig(t)
	reader, holds := r.summarises()
	parent, dep, hidden := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	a, b, c := r.newTask("WORK-400", "item"), r.newTask("WORK-300", "item"), r.newTask("WORK-100", "item")
	c.ParentTaskID, c.DependsOn = &parent, []bson.ObjectID{dep, hidden}
	refs := []string{"WORK-100", "WORK-300", strings.ToUpper(a.ID.Hex()), "WORK-200", "DEMO-100"}
	reader.EXPECT().ListSummaries(mock.Anything, mock.MatchedBy(func(f *task.SummaryFilter) bool {
		return f.Status == "" && assert.ObjectsAreEqual(refs, f.Refs)
	})).Return(tasksOf(a, b, c), map[bson.ObjectID]string{parent: "WORK-50", dep: "WORK-60"}, nil).Once()
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	r.serve()

	names := []string{"work-100", "https://hub.test/t/WORK-300", a.ID.Hex(), "WORK-200", "DEMO-100"}
	out := r.listed(map[string]any{"project_key": "WORK", "task_keys": names})
	assert.Equal(t, []string{"WORK-400", "WORK-300", "WORK-100"}, keysListed(out), "the order of the project")
	assert.Equal(t, "WORK-50", out.Tasks[2].ParentKey)
	assert.Equal(t, []string{"WORK-60"}, out.Tasks[2].DependsOn, "a task out of reach has no key")
	assert.Equal(t, []string{"WORK-200", "DEMO-100"}, out.NotFound)
	assert.NotEmpty(t, out.Tasks[0].CreatedAt)
}

// A view is answered from the views service alone, which reads no long texts;
// only "available" says when a task was made, as the oldest of one priority goes
// first.
func TestListTasks_AvailableSaysWhenCreated(t *testing.T) {
	r := newRig(t)
	views := mcpmocks.NewViews(t)
	r.cfg.GTD = views
	r.work.CreatedAt = timeAt("2026-12-01T10:00:00Z")
	for _, view := range []string{gtd.ViewAvailable, gtd.ViewAll} {
		views.EXPECT().ListView(mock.Anything, gtd.Filter{View: view, Tag: "client:acme", Unclaimed: true, ProjectID: r.project.ID.Hex()}).
			Return(&gtd.Snapshot{Index: gtd.NewIndex(tasksOf(r.work), []*projectmodel.Project{r.project}, r.work.CreatedAt)}, tasksOf(r.work), nil).Once()
	}
	r.serve()

	for view, says := range map[string]bool{gtd.ViewAvailable: true, gtd.ViewAll: false} {
		text := r.must("list_tasks", map[string]any{"view": view, "tag": "client:acme", "unclaimed": true, "project_key": "WORK"})
		assert.Contains(t, text, `"key":"WORK-1"`, view)
		assert.Equal(t, says, strings.Contains(text, `"created_at":"2026-12-01T10:00:00Z"`), view)
	}
}
