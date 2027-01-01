package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

func listedKeys(out mcpserver.ListTasksOut) []string { //nolint:gocritic // a small test helper
	keys := make([]string, 0, len(out.Tasks))
	for i := range out.Tasks {
		keys = append(keys, out.Tasks[i].Key)
	}
	return keys
}

// Who created what, and an epic's dependencies in one call: also those of another project,
// unless the key may not see it.
func TestMCP_ListTasks_CreatorAndDependencies(t *testing.T) {
	r := newRig(t)
	home := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HOME", Name: "Home", Area: "Home"}
	r.projects.ExpectedCalls = nil
	r.projects.EXPECT().List(mock.Anything).Return([]*projectmodel.Project{r.project, home}, nil)
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	r.work.CreatedAt, r.work.CreatedBy = at, &taskmodel.Creator{ID: "alice", Type: "user", Name: "alice"}
	other := r.newTask("HOME-1", "of home")
	other.ProjectID, other.CreatedAt, other.CreatedBy = home.ID, at, r.work.CreatedBy
	leaf := r.newTask("WORK-2", "leaf")
	leaf.Status = taskmodel.StatusInProgress
	leaf.CreatedAt, leaf.CreatedBy = at.Add(time.Hour), &taskmodel.Creator{ID: "tok-work#codex-0199-ab", Type: "agent", Name: "work agent · session codex-0199-ab"}
	epic := r.newTask("WORK-3", "epic")
	epic.CreatedAt, epic.CreatedBy = at.Add(2*time.Hour), &taskmodel.Creator{ID: "tok-work", Type: "agent", Name: "work agent"}
	epic.DependsOn = []bson.ObjectID{leaf.ID, other.ID}
	summaries := mocks.NewSummaryReader(t)
	r.cfg.Tasks = summarised{r.tasks, summaries}
	keys := map[bson.ObjectID]string{r.work.ID: "WORK-1", leaf.ID: "WORK-2", epic.ID: "WORK-3", other.ID: "HOME-1"}
	ofWork := []*taskmodel.Task{epic, leaf, r.work}
	// reads expects the next list to ask for this status and get these rows and keys.
	reads := func(status string, rows []*taskmodel.Task, named map[bson.ObjectID]string) {
		summaries.EXPECT().ListSummaries(mock.Anything, mock.MatchedBy(func(f *task.SummaryFilter) bool { return f.Status == status })).Return(rows, named, nil).Once()
	}
	sessions := eventmocks.NewSessionList(t)
	sessions.EXPECT().GetSession(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) (*eventmodel.SessionRow, error) {
		if id == "codex-0199-ab" {
			return &eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id}}, nil
		}
		return nil, agentevent.ErrSessionNotFound
	})
	r.cfg.Sessions = sessions
	r.serve()
	list := func(more map[string]any) mcpserver.ListTasksOut {
		return askOf[mcpserver.ListTasksOut](r, "list_tasks", more)
	}
	in := func(more map[string]any) mcpserver.ListTasksOut {
		more["project_key"] = "WORK"
		return list(more)
	}

	for _, c := range []struct {
		filter, value string
		want          []string
	}{
		{"created_by", "0199-ab", []string{"WORK-2"}}, // a bare Codex id
		{"created_by", "agent", []string{"WORK-3", "WORK-2"}},
		{"created_by", "user", []string{"WORK-1"}},
		{"created_after", "2100-01-01", []string{}},
		{"created_before", "2100-01-01", []string{"WORK-3", "WORK-2", "WORK-1"}},
	} {
		reads("", ofWork, keys)
		assert.Equal(t, c.want, listedKeys(in(map[string]any{c.filter: c.value})), c.value)
	}

	reads("", ofWork, keys)
	chain := in(map[string]any{"task_keys": []string{"WORK-3", "WORK-999"}, "with_dependencies": true})
	assert.Equal(t, []string{"WORK-3", "WORK-2"}, listedKeys(chain))
	assert.Equal(t, []string{"WORK-999"}, chain.NotFound)
	assert.Equal(t, []string{"HOME-1"}, chain.NotFollowed)
	assert.ElementsMatch(t, []string{"WORK-2", "HOME-1"}, chain.Tasks[0].DependsOn, "keys, also of another project")
	assert.Equal(t, "agent", chain.Tasks[0].CreatedByType)
	assert.NotEmpty(t, chain.Tasks[0].CreatedAt)
	reads("", append(ofWork, other), keys)
	all := list(map[string]any{"task_keys": []string{"WORK-3"}, "with_dependencies": true})
	assert.ElementsMatch(t, []string{"WORK-3", "WORK-2", "HOME-1"}, listedKeys(all))
	assert.Empty(t, all.NotFollowed)
	// A dependency may be found through a task in another status, so all are read.
	reads("", ofWork, keys)
	assert.Equal(t, []string{"WORK-2"}, listedKeys(in(map[string]any{"task_keys": []string{"WORK-3"}, "with_dependencies": true, "status": "in_progress"})))
	reads("todo", []*taskmodel.Task{epic, r.work}, keys)
	assert.ElementsMatch(t, []string{"WORK-2", "HOME-1"}, in(map[string]any{"status": "todo"}).Tasks[0].DependsOn, "keys of tasks the filter leaves out")

	// A dependency that the caller may not see has no key and is left out.
	reads("", []*taskmodel.Task{epic}, map[bson.ObjectID]string{epic.ID: "WORK-3", leaf.ID: "WORK-2"})
	assert.Equal(t, []string{"WORK-2"}, in(map[string]any{"task_keys": []string{"WORK-3"}}).Tasks[0].DependsOn)
	for _, bad := range []map[string]any{{"with_dependencies": true}, {"task_keys": []string{"WORK-3"}, "view": "today"}, {"created_after": "yesterday"}} {
		r.refused("list_tasks", bad)
	}
}

// summarised is the task service that can also read a list without the long texts.
type summarised struct {
	*taskMocks
	*mocks.SummaryReader
}

// A task says which session created it, when iamhero knows the one that was named.
func TestMCP_CreateTask_Creator(t *testing.T) {
	r := newRig(t)
	sessions := eventmocks.NewSessionList(t)
	sessions.EXPECT().GetSession(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) (*eventmodel.SessionRow, error) {
		if id == "codex-0199-ab" {
			return &eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id}}, nil
		}
		return nil, agentevent.ErrSessionNotFound
	})
	r.cfg.Sessions = sessions
	r.serve()
	made := r.newTask("WORK-2", "leaf")
	r.has(made)
	creates := func(name string) {
		r.tasks.Service.EXPECT().Create(mock.MatchedBy(func(ctx context.Context) bool { return actor.FromContext(ctx, "").Name == name }), mock.MatchedBy(func(in *task.CreateInput) bool {
			return in.Title == "leaf"
		})).Return(made, nil).Once()
	}
	create := func(session string) mcpserver.TaskOut {
		return askOf[mcpserver.TaskOut](r, "create_task", map[string]any{"project_key": "WORK", "title": "leaf", "session_id": session})
	}
	creates("work agent · session codex-0199-ab")
	assert.Empty(t, create("0199-ab").SessionNote)
	creates("work agent")
	assert.Contains(t, create("nobody").SessionNote, "nobody")
}
