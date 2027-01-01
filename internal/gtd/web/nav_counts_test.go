package web

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// slimTasks serves the slim working set and fails the test if the full one is read.
type slimTasks struct {
	fakeTasks
	t    *testing.T
	slim int
}

func (s *slimTasks) WorkingSet(context.Context, time.Time) ([]*taskmodel.Task, error) {
	s.t.Error("the counts read the full working set")
	return nil, nil
}

func (s *slimTasks) WorkingSetSlim(context.Context, time.Time) ([]*taskmodel.Task, error) {
	s.slim++
	return s.tasks, nil
}

// The counts come from the slim working set and equal what the full snapshot
// path gives for the same data.
func TestCountsJSON_SlimSetEqualsSnapshotCounts(t *testing.T) {
	pid := bson.NewObjectID()
	past := utc.Now().Add(-time.Hour)
	data := []*taskmodel.Task{
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-1", Status: "todo", Flagged: true},
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-2", Status: "todo", DueAt: &past},
		{ID: bson.NewObjectID(), ProjectID: pid, Key: "A-3", Status: "todo"},
	}
	projects := fakeProjects{projects: []*projectmodel.Project{{ID: pid, Key: "A", Name: "A", CreatedAt: utc.Now()}}}
	slim := &slimTasks{t: t, fakeTasks: fakeTasks{tasks: data}}
	g, err := gtd.New(slim, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	in, err := inbox.New(fakeThoughts{inbox: []*thoughtmodel.Thought{{}, {}}}, slim, zap.NewNop())
	require.NoError(t, err)
	h := New(g, slim, projects, in, nil, zap.NewNop())
	ctx := tenant.Set(context.Background(), "t1")

	out, err := h.CountsJSON(ctx)
	require.NoError(t, err)
	var got NavCounts
	require.NoError(t, json.Unmarshal([]byte(out.Data), &got))
	assert.Equal(t, 1, slim.slim)
	assert.True(t, out.Next.After(utc.Now()), "the next boundary lies ahead")
	assert.False(t, out.Passed.After(utc.Now()), "the last one does not")

	// The old path: the same data through the full working set.
	full := fakeTasks{tasks: data}
	g2, err := gtd.New(full, projects, fakePerspectives{}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	snap, err := g2.Snapshot(ctx)
	require.NoError(t, err)
	old := snap.Index.Counts()
	assert.Equal(t, old[gtd.ViewAvailable], got.Next)
	assert.Equal(t, old[gtd.ViewToday], got.Today)
	assert.Equal(t, old[gtd.ViewFlagged], got.Flagged)
	assert.Equal(t, old[gtd.ViewOverdue], got.Overdue)
	assert.Equal(t, 1, got.Overdue)
	assert.Equal(t, 2, got.Inbox)
}
