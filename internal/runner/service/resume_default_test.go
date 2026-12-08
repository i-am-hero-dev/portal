package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// resumeStore serves one earlier run to Resume and keeps what Create is given.
type resumeStore struct {
	createOnlyStore
	prev *model.Run
}

func (g *resumeStore) Get(context.Context, string, bson.ObjectID) (*model.Run, error) { return g.prev, nil }

// HERO-183 review: a hands-on run that worked in the project's default repo
// resumes in that repo, not in a scratch folder where --resume finds no session.
func TestRuns_Resume_KeepsTheDefaultRepo(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, _, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{repo: "a/b"}, "a/b")
	rn := bson.NewObjectID()
	prev := &model.Run{ID: bson.NewObjectID(), TaskID: task.ID, Mode: model.ModeHandsOn, State: model.RunCleaned,
		SessionID: "3180ec6a-4009-4704-9926-3cfe6874fd22", RunnerID: &rn, Repos: []string{"a/b"}, RepoFromDefault: true}
	store := &resumeStore{prev: prev}
	s.cfg.Runs = store

	r, err := s.Resume(ctx, task.ID.Hex(), prev.ID.Hex())
	require.NoError(t, err)
	require.Equal(t, []string{"a/b"}, r.Repos, "the session's folder")
	require.True(t, r.RepoFromDefault, "re-checked at lease like any default")
	require.Equal(t, prev.SessionID, r.ResumeSession)
	require.False(t, r.TakeOver)
}
