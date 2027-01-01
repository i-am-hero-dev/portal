package web

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// reviewTasksFake answers the counts of the rows and counts how often it is asked.
type reviewTasksFake struct {
	listTasks
	counted int
}

func (f *reviewTasksFake) SubtaskCounts(context.Context, []string) (map[string]taskmodel.SubtaskCount, error) {
	f.counted++
	return nil, nil
}

type countedProjects struct {
	fakeProjects
	lists int
}

func (f *countedProjects) List(ctx context.Context) ([]*projectmodel.Project, error) {
	f.lists++
	return f.fakeProjects.List(ctx)
}

// The page reads the projects once and fills the rows of both task blocks with
// one read of each kind, so a second block costs no more queries.
func TestReview_ReadsOnceForAllBlocks(t *testing.T) {
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Demo", CreatedAt: utc.Now().AddDate(0, -1, 0)}
	mk := func(key, status string) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: p.ID, Key: key, Title: key, Status: status, UpdatedAt: utc.Now()}
	}
	tasks := &reviewTasksFake{listTasks: listTasks{fakeTasks: fakeTasks{tasks: []*taskmodel.Task{
		mk("DEMO-1", taskmodel.StatusReview), mk("DEMO-2", taskmodel.StatusSomeday), mk("DEMO-3", taskmodel.StatusTodo), mk("DEMO-4", taskmodel.StatusSomeday),
	}}}}
	projects := &countedProjects{fakeProjects: fakeProjects{projects: []*projectmodel.Project{p}}}
	g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	live := &fakeLive{}
	h := &Handler{gtd: g, tasks: tasks, live: live, log: zap.NewNop()}
	ctx := tenant.Set(context.Background(), "t1")

	snap, due, err := g.Review(ctx)
	require.NoError(t, err)
	check, someday := h.reviewBlocks(ctx, snap)

	assert.Len(t, due, 1)
	assert.Equal(t, 1, projects.lists)
	assert.Equal(t, [2]int{0, 1}, [2]int{tasks.full, tasks.light}, "the rows do not need the long texts")
	assert.Equal(t, 1, tasks.counted)
	assert.Equal(t, 1, live.calls)
	assert.Equal(t, 1, check.Count)
	assert.Equal(t, 2, someday.Count)
	require.Len(t, check.Groups, 1)
	require.Len(t, check.Groups[0].Rows, 1)
	assert.Equal(t, "check", check.Groups[0].Rows[0].Act)
	require.Len(t, someday.Groups, 1)
	require.Len(t, someday.Groups[0].Rows, 2)
	assert.Equal(t, "someday", someday.Groups[0].Rows[0].Act)
}
