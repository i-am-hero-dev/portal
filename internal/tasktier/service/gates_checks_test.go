package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/service"
	"iamhero.dev/pkg/actor"
)

// What the tier in force asks for before a merge reaches the auto-merge and get_task.
func TestJudgeMerge_ChecksOfTheTier(t *testing.T) {
	sets := newMemSets(t)
	sets.user = &tasktier.UserRow{Tiers: tasktier.Set{
		{Name: "fix", Automerge: true},
		{Name: "runtime", Automerge: true, Paths: []string{"cmd/**"}, Checks: []string{tasktier.CheckScenarios}},
	}}
	svc, err := service.New(service.Config{Sets: sets, Reads: noReads(t), Repos: repoName(t, "o/r"), Tasks: newMemTasks(t), Logger: zap.NewNop()})
	require.NoError(t, err)
	ctx := ctxAs(actor.TypeSystem)
	for file, want := range map[string][]string{"a.go": nil, "cmd/hub/main.go": {tasktier.CheckScenarios}} {
		task := &model.Task{ID: bson.NewObjectID(), TenantID: "u1", ProjectID: bson.NewObjectID(), Tier: nilValues("fix")}
		require.NoError(t, svc.SetGates(ctx, task.ProjectID, true))
		v, err := svc.JudgeMerge(ctx, task, tasksDiff(file))
		require.NoError(t, err)
		assert.Empty(t, v.Hold, file)
		assert.Equal(t, want, v.Checks, file)
	}
}
