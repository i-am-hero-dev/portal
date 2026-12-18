package mcpserver

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

type stubTiers struct {
	a     tasktier.Active
	err   error
	views map[string]tasktier.TaskView // by task key; the zero view otherwise
}

func (s *stubTiers) TaskViews(_ context.Context, tasks []*taskmodel.Task) ([]tasktier.TaskView, error) {
	out := make([]tasktier.TaskView, len(tasks))
	for i, t := range tasks {
		out[i] = s.views[t.Key]
	}
	return out, s.err
}

func (s *stubTiers) Active(context.Context, bson.ObjectID) (tasktier.Active, error) {
	return s.a, s.err
}

func tierServer(t *testing.T, tiers TierSets) *Server {
	t.Helper()
	srv, err := New(&Config{Tasks: stubTasks{}, LinkQueries: stubLinks{}, Comments: stubComments{}, Projects: stubProjects{}, Merger: stubMerger{}, Logger: zap.NewNop()})
	require.NoError(t, err)
	if tiers != nil {
		srv.WithTierSets(tiers)
	}
	return srv
}

// get_project reports the set in force, its source and version and the
// stored switch; a repo file's sha is only shown for a repo source.
func TestTaskTiers_ReportsSetSourceVersionAndSwitch(t *testing.T) {
	set := tasktier.Set{{Name: "1", Describe: "fix", Automerge: true}, {Name: "4", PersonCheck: true, Paths: []string{"**/migrations/**"}}}
	srv := tierServer(t, &stubTiers{a: tasktier.Active{Source: tasktier.SourceProject, Set: set, Version: set.Version(), Gates: true, Repo: "x/y", SHA: "abc"}})
	out := srv.taskTiers(context.Background(), bson.NewObjectID())
	require.NotNil(t, out)
	assert.Equal(t, "project", out.Source)
	assert.Equal(t, set.Version(), out.Version)
	assert.True(t, out.Gates)
	assert.Empty(t, out.Repo, "a project set has no repo")
	require.Len(t, out.Tiers, 2)
	assert.True(t, out.Tiers[0].Automerge)
	assert.True(t, out.Tiers[1].PersonCheck)
}

func TestTaskTiers_RepoStaleAndUnavailable(t *testing.T) {
	srv := tierServer(t, &stubTiers{a: tasktier.Active{Source: tasktier.SourceRepo, Repo: "acme/app", SHA: "abc", Stale: true, Issues: []tasktier.Issue{{Line: 3, Key: "name", Message: "dup"}}}})
	out := srv.taskTiers(context.Background(), bson.NewObjectID())
	assert.Equal(t, "acme/app", out.Repo)
	assert.True(t, out.Stale)
	assert.Equal(t, []string{"line 3: name: dup"}, out.Issues)
	assert.NotNil(t, out.Tiers, "an empty list, never null")

	srv = tierServer(t, &stubTiers{err: errors.New("db down")})
	out = srv.taskTiers(context.Background(), bson.NewObjectID())
	assert.Equal(t, "unavailable", out.Source, "a failure does not fail get_project")
}

func TestTaskTiers_NotWiredMeansAbsent(t *testing.T) {
	assert.Nil(t, tierServer(t, nil).taskTiers(context.Background(), bson.NewObjectID()))
}
