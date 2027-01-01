package automerge

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

func conflictOnly(w *sweepWorld) Input {
	return Input{TenantID: "u1", TaskID: w.tasks.task.ID.Hex(), Repo: "alice/portal", PR: 7, SHA: sha1, Swept: true, ConflictOnly: true}
}

func TestConflictLook_ApprovalWins(t *testing.T) {
	for name, approve := range map[string]func(w *sweepWorld, ok func()){
		"before the look": func(_ *sweepWorld, ok func()) { ok() },
		"during the look": func(w *sweepWorld, ok func()) { w.gh.repo.reading = ok },
	} {
		w, ended := unapprovedWorld(t)
		approve(w, func() { w.said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent) })
		_, err := w.act.Run(t.Context(), conflictOnly(w))
		require.NoError(t, err, name)
		res, err := w.act.Run(t.Context(), conflictOnly(w))
		require.NoError(t, err, name)
		assert.NotEqual(t, ActionWait, res.Action, "%s: a look that was overtaken does not go on", name)
		assert.Empty(t, w.tasks.moves, name)
		assert.Empty(t, w.tasks.comments, name)
		assert.Empty(t, ended.heads, name)
		assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1), name)
	}
}

func TestConflictLook_ARepairKeepsTheTask(t *testing.T) {
	for name, at := range map[string]func(w *sweepWorld, grant func()){
		"before the look": func(_ *sweepWorld, grant func()) { grant() },
		"before the move": func(w *sweepWorld, grant func()) { w.tasks.moving = grant },
	} {
		w, ended := unapprovedWorld(t)
		run := bson.NewObjectID()
		at(w, func() { w.tasks.task.Repair = &taskmodel.Repair{Grant: &run} })
		_, err := w.act.Run(t.Context(), conflictOnly(w))
		require.NoError(t, err, name)
		assert.Empty(t, w.tasks.moves, name)
		assert.Empty(t, ended.heads, name)
		assert.True(t, w.tasks.task.Repair.Holds(run), name)
	}
}

// bareRepo can read the pull request and nothing that lists files or reads a policy.
type bareRepo struct{ *fakeRepo }

func (bareRepo) PullRequest(context.Context, int) (PRState, error) {
	return PRState{}, errors.New("files: 502")
}

func (r bareRepo) PullState(ctx context.Context, number int) (PRState, error) {
	return r.fakeRepo.PullRequest(ctx, number)
}

func (bareRepo) Rules(context.Context) (prpolicy.Policy, error) {
	return prpolicy.Policy{}, errors.New("policy: 502")
}

func TestConflictLook_ReadsThePullRequestOnly(t *testing.T) {
	w, _ := unapprovedWorld(t)
	w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": bareRepo{w.gh.repo}}}
	w.gh.repo.pr.MergeableState = "unknown"
	res, err := w.act.Run(t.Context(), conflictOnly(w))
	require.NoError(t, err)
	assert.Equal(t, ActionWait, res.Action)
	w.gh.repo.pr.MergeableState = "dirty"
	res, err = w.act.Run(t.Context(), conflictOnly(w))
	require.NoError(t, err)
	assert.Equal(t, ActionFail, res.Action)
	assert.Equal(t, sentBackOnce, w.tasks.moves)
}
