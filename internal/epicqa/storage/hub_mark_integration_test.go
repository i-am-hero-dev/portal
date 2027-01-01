//go:build integration

package storage_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/wire"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The hub's own results open a done epic when they accept a defect, before anything is filed.
func TestHubResults_ADefectOpensTheDoneEpicOnAcceptance(t *testing.T) {
	r := newFilerRig(t)
	r.done(r.child)
	require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)
	subs, err := r.tasks.FindByParentID(r.ctx, r.epic.ID)
	require.NoError(t, err)
	roles, err := model.ParseProfile([]byte("roles:\n  - {name: owner, login: /demo}\n"))
	require.NoError(t, err)
	rd := &model.Round{ID: bson.NewObjectID(), TenantID: tenant.Get(r.ctx), ProjectID: r.epic.ProjectID, EpicID: r.epic.ID, EpicKey: r.epic.Key,
		Number: 1, State: model.StateWalking, Contract: model.Freeze(r.epicNow(), nil, subs), Repo: "acme/shop", SHA: strings.Repeat("a1", 20),
		Roles: roles, RunID: bson.NewObjectID(), CreatedAt: utc.Now()}
	require.NoError(t, r.rounds.Add(r.ctx, rd))
	started := make(chan bson.ObjectID, 1) // the filing is asked for and not run
	results := wire.HubResults(r.ses, r.svc.MarkQARound, holdFiling(started), zap.NewNop())
	defect := found(model.KindDefect, "empty-list")
	defect.Item, defect.Caught = "description", "no"

	require.NoError(t, results.Finish(r.ctx, rd.RunID, &model.Result{Commit: rd.SHA, Findings: []model.Finding{defect},
		Walked: []model.Walked{{Role: "owner", Steps: []string{"signed in"}}}}))

	assert.Equal(t, rd.ID, <-started)
	epic := r.epicNow()
	assert.Equal(t, taskmodel.StatusInProgress, epic.Status)
	assert.True(t, slices.ContainsFunc(epic.StatusHistory, func(c taskmodel.StatusChange) bool { return c.Reason == tasksvc.ReasonQAFindings }))
	assert.True(t, slices.ContainsFunc(epic.QAMarks, func(m taskmodel.QAMark) bool { return m.Round == rd.ID }))
	assert.False(t, r.stored(rd.ID).MarkOwed)
	assert.Empty(t, r.defects())

	_, err = r.file(rd.ID)

	require.NoError(t, err)
	require.Len(t, r.defects(), 1)
	assert.Equal(t, r.epic.ID, *r.defects()[0].ParentTaskID)
}

func holdFiling(started chan<- bson.ObjectID) func(context.Context, string, bson.ObjectID) error {
	return func(_ context.Context, _ string, id bson.ObjectID) error {
		started <- id
		return nil
	}
}
