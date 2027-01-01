package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// A hands-on run that worked in the project's default repo
// resumes in that repo, not in a scratch folder where --resume finds no session.
func TestRuns_Resume_KeepsTheDefaultRepo(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, store, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{repo: "a/b"}, "a/b")
	rn := bson.NewObjectID()
	prev := &model.Run{ID: bson.NewObjectID(), TenantID: "alice", TaskID: task.ID, Mode: model.ModeHandsOn, State: model.RunCleaned,
		SessionID: "0a1b2c3d-1111-4222-8333-444455556666", RunnerID: &rn, Repos: []string{"a/b"}, RepoFromDefault: true}
	store.store.EXPECT().Get(mock.Anything, "alice", prev.ID).Return(prev, nil)

	r, err := s.Resume(ctx, task.ID.Hex(), prev.ID.Hex(), true)
	require.NoError(t, err)
	require.Equal(t, []string{"a/b"}, r.Repos, "the session's folder")
	require.True(t, r.RepoFromDefault, "re-checked at lease like any default")
	require.Equal(t, prev.SessionID, r.ResumeSession)
	require.False(t, r.TakeOver)
}
