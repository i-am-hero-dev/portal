package web

import (
	"context"
	"testing"
	"time"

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

// listTasks counts which of the two reads a view used.
type listTasks struct {
	fakeTasks
	full, light int
	need        taskmodel.ListNeeds
}

func (l *listTasks) WorkingSet(context.Context, time.Time) ([]*taskmodel.Task, error) {
	l.full++
	return l.tasks, nil
}

func (l *listTasks) WorkingSetForLists(_ context.Context, _ time.Time, need taskmodel.ListNeeds) ([]*taskmodel.Task, error) {
	l.light++
	l.need = need
	out := make([]*taskmodel.Task, len(l.tasks))
	for i, t := range l.tasks {
		c := *t
		if !need.Description {
			c.Description = ""
		}
		out[i] = &c
	}
	return out, nil
}

// A list page reads the tasks without their long texts. A search on the page
// reads the description too, not the rest, and View (the API) stays complete.
func TestListView_DescriptionOnlyForASearch(t *testing.T) {
	pid := bson.NewObjectID()
	tasks := &listTasks{fakeTasks: fakeTasks{tasks: []*taskmodel.Task{
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Title: "one", Status: "todo", Description: "about lanterns"},
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-2", Title: "two", Status: "todo"},
	}}}
	projects := fakeProjects{projects: []*projectmodel.Project{{ID: pid, Key: "A", Name: "A", CreatedAt: utc.Now()}}}
	g, err := gtd.New(tasks, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "t1")

	_, got, err := g.ListView(ctx, gtd.Filter{View: gtd.ViewAll})
	require.NoError(t, err)
	assert.Len(t, got, 2)
	assert.Equal(t, [2]int{0, 1}, [2]int{tasks.full, tasks.light})

	_, got, err = g.ListView(ctx, gtd.Filter{View: gtd.ViewAll, Search: "lanterns"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "A-1", got[0].Key)
	assert.Equal(t, [2]int{0, 2}, [2]int{tasks.full, tasks.light})

	_, got, err = g.View(ctx, gtd.Filter{View: gtd.ViewAll})
	require.NoError(t, err)
	assert.Len(t, got, 2)
	assert.Equal(t, [2]int{1, 2}, [2]int{tasks.full, tasks.light})
}

// Only the Completed view shows closed tasks, so only it reads their rows.
func TestListView_ClosedRowsOnlyForCompleted(t *testing.T) {
	tasks := &listTasks{}
	g, err := gtd.New(tasks, fakeProjects{}, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "t1")
	for _, view := range []string{gtd.ViewAll, gtd.ViewToday, gtd.ViewAvailable, gtd.ViewToCheck, gtd.ViewSomeday, gtd.ViewCompleted} {
		_, _, err = g.ListView(ctx, gtd.Filter{View: view})
		require.NoError(t, err)
		assert.Equal(t, view == gtd.ViewCompleted, tasks.need.ClosedRows, view)
	}
}
