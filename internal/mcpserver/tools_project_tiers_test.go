package mcpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// tiersOf answers with this set and, by task key, these views; the zero view otherwise.
func tiersOf(t *testing.T, active tasktier.Active, views map[string]tasktier.TaskView, err error) *mocks.TierSets {
	m := mocks.NewTierSets(t)
	m.EXPECT().Active(mock.Anything, mock.Anything).Return(active, err).Maybe()
	m.EXPECT().TaskViews(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, tasks []*taskmodel.Task) ([]tasktier.TaskView, error) {
		out := make([]tasktier.TaskView, len(tasks))
		for i, tk := range tasks {
			out[i] = views[tk.Key]
		}
		return out, err
	}).Maybe()
	return m
}

func tierServer(tiers mcpserver.TierSets) *mcpserver.Server {
	srv := mcpserver.Bare(&mcpserver.Config{Logger: zap.NewNop()})
	if tiers != nil {
		srv.WithTierSets(tiers)
	}
	return srv
}

// get_project reports the set in force, its source and version and the
// stored switch; a repo file's sha is only shown for a repo source.
func TestTaskTiers_ReportsSetSourceVersionAndSwitch(t *testing.T) {
	set := tasktier.Set{{Name: "1", Describe: "fix", Automerge: true}, {Name: "4", PersonCheck: true, Paths: []string{"**/migrations/**"}, Reactions: []tasktier.Reaction{{Review: tasktier.ReviewCodex, Holds: tasktier.HoldsMerge}}}}
	srv := tierServer(tiersOf(t, tasktier.Active{Source: tasktier.SourceProject, Set: set, Version: set.Version(), Gates: true, Repo: "x/y", SHA: "abc"}, nil, nil))
	out := mcpserver.TaskTiersOf(srv, context.Background(), bson.NewObjectID())
	require.NotNil(t, out)
	assert.Equal(t, "project", out.Source)
	assert.Equal(t, set.Version(), out.Version)
	assert.True(t, out.Gates)
	assert.Empty(t, out.Repo, "a project set has no repo")
	require.Len(t, out.Tiers, 2)
	assert.True(t, out.Tiers[0].Automerge)
	assert.True(t, out.Tiers[1].PersonCheck)
	assert.Empty(t, out.Tiers[0].Reactions)
	assert.Equal(t, set[1].Reactions, out.Tiers[1].Reactions)
}

func TestTaskTiers_RepoStaleAndUnavailable(t *testing.T) {
	srv := tierServer(tiersOf(t, tasktier.Active{Source: tasktier.SourceRepo, Repo: "acme/app", SHA: "abc", Stale: true, Issues: []tasktier.Issue{{Line: 3, Key: "name", Message: "dup"}}}, nil, nil))
	out := mcpserver.TaskTiersOf(srv, context.Background(), bson.NewObjectID())
	assert.Equal(t, "acme/app", out.Repo)
	assert.True(t, out.Stale)
	assert.Equal(t, []string{"line 3: name: dup"}, out.Issues)
	assert.NotNil(t, out.Tiers, "an empty list, never null")

	srv = tierServer(tiersOf(t, tasktier.Active{}, nil, errors.New("db down")))
	out = mcpserver.TaskTiersOf(srv, context.Background(), bson.NewObjectID())
	assert.Equal(t, "unavailable", out.Source, "a failure does not fail get_project")
}

func TestTaskTiers_NotWiredMeansAbsent(t *testing.T) {
	assert.Nil(t, mcpserver.TaskTiersOf(tierServer(nil), context.Background(), bson.NewObjectID()))
}

func TestTaskTiers_Tests(t *testing.T) {
	cmd, none := "npm test -- --changed", ""
	set := tasktier.Set{{Name: "fix", Tests: &cmd}, {Name: "docs", Tests: &none}, {Name: "old"}}
	out, err := json.Marshal(mcpserver.TiersOut(set))
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"name":"fix","split":false,"automerge":false,"person_check":false,"no_architect":false,"tests":"npm test -- --changed"},
		{"name":"docs","split":false,"automerge":false,"person_check":false,"no_architect":false,"tests":""},
		{"name":"old","split":false,"automerge":false,"person_check":false,"no_architect":false}]`, string(out))
}
