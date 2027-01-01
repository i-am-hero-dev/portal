package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

type recordsOf []model.Delivery

func (recordsOf) DeployedRepos(context.Context, bson.ObjectID, []string) ([]string, error) {
	return nil, nil
}

func (r recordsOf) ByTasks(context.Context, []bson.ObjectID) ([]model.Delivery, error) { return r, nil }
func (r recordsOf) OpenPRsOf(context.Context, []bson.ObjectID) ([]model.Delivery, error) {
	return r, nil
}

// A commit of a pull request need not name the task, so its heads count as well.
func TestCommitRepos(t *testing.T) {
	got, err := Commits{Storage: recordsOf{{
		Commits: []model.Commit{{Repo: "acme/app", SHA: "a1"}},
		PRs:     []model.PR{{Repo: "acme/site", HeadSHA: "b2", OldHeads: []string{"b1"}}},
	}}}.CommitRepos(t.Context(), bson.NewObjectID())
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"a1": "acme/app", "b2": "acme/site", "b1": "acme/site"}, got)

	got, err = Commits{Storage: recordsOf{}}.CommitRepos(t.Context(), bson.NewObjectID())
	require.NoError(t, err)
	assert.Empty(t, got)
}
