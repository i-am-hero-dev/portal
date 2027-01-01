//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/wire"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A contract edit makes the hub skip the mark; undone before the filing, the epic still moves
// before the defect is filed.
func TestHubResults_ASkippedMarkStaysOwed(t *testing.T) {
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
	describe := func(text string) {
		_, err := r.svc.Update(r.ctx, r.epic.ID.Hex(), &task.UpdateInput{Description: &text})
		require.NoError(t, err)
	}
	edited := func(ctx context.Context, epicID, round bson.ObjectID, judge tasksvc.QAJudge) (*taskmodel.Task, error) {
		describe("Something else.")
		return r.svc.MarkQARound(ctx, epicID, round, judge)
	}
	results := wire.HubResults(r.ses, edited, holdFiling(make(chan bson.ObjectID, 1)), zap.NewNop())
	defect := found(model.KindDefect, "empty-list")
	defect.Item, defect.Caught = "description", "no"

	require.NoError(t, results.Finish(r.ctx, rd.RunID, &model.Result{Commit: rd.SHA, Findings: []model.Finding{defect},
		Walked: []model.Walked{{Role: "owner", Steps: []string{"signed in"}}}}))

	require.True(t, r.stored(rd.ID).MarkOwed)
	require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)
	describe(r.epic.Description)

	_, err = r.file(rd.ID)

	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, r.epicNow().Status)
	assert.Len(t, r.defects(), 1)
	assert.False(t, r.stored(rd.ID).MarkOwed)
}

// The only blocker is a gap that waits for the owner; the answer is stored between the check
// and the write.
func TestMarks_AnAnswerBeforeTheWrite(t *testing.T) {
	r := newFilerRig(t)
	first := r.round(model.StateFound, found(model.KindGap, "who-edits"))
	_, err := r.file(first.ID)
	require.NoError(t, err)
	_, err = r.ses.Collection("tasks").UpdateOne(r.ctx, bson.D{{Key: "_id", Value: r.epic.ID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "status", Value: taskmodel.StatusDone}}}})
	require.NoError(t, err)
	question := r.epicNow().Questions[0].ID
	rd := r.round(model.StateFound)
	judged := 0
	answering := func(ctx context.Context, epicID, round bson.ObjectID, judge tasksvc.QAJudge) (*taskmodel.Task, error) {
		return r.svc.MarkQARound(ctx, epicID, round, func(ctx context.Context, epic *taskmodel.Task) (bool, error) {
			yes, err := judge(ctx, epic)
			if judged++; judged == 1 {
				require.True(t, yes)
				_, _, aerr := r.svc.AnswerQuestion(ctx, epicID.Hex(), question, "Only the owner.", false)
				require.NoError(t, aerr)
			}
			return yes, err
		})
	}

	owed, err := wire.QAMarks(r.ses, answering, zap.NewNop()).Mark(r.ctx, rd)

	require.NoError(t, err)
	assert.False(t, owed)
	assert.Equal(t, 2, judged)
	assert.Equal(t, taskmodel.StatusDone, r.epicNow().Status)
	assert.False(t, r.stored(rd.ID).MarkOwed)
}
