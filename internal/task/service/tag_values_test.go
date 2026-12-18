package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func TestTaskService_RemoveTag_OneValueOrWholeKey(t *testing.T) {
	svc, existing := cancelFixture(t, model.StatusTodo)
	store := svc.storage.(*mockStorage)
	_, err := svc.RemoveTag(testCtx(), existing.ID.Hex(), "@Person:anna")
	require.NoError(t, err)
	_, err = svc.RemoveTag(testCtx(), existing.ID.Hex(), "person")
	require.NoError(t, err)
	assert.Equal(t, []model.TagPair{{Key: "person", Value: "anna"}, {Key: "person"}}, store.removedTags)
}

// refuseRepo is a TagChecker that refuses every repo: tag and records what
// it was asked about.
type refuseRepo struct{ seen []model.TagPair }

func (r *refuseRepo) CheckTag(_ context.Context, _ *model.Task, tag model.TagPair) error {
	r.seen = append(r.seen, tag)
	if tag.Key == "repo" {
		return errx.Validation("repo:" + tag.Value + " is not a repo of this project")
	}
	return nil
}

func TestTaskService_SetTag_AsksTheTagChecker(t *testing.T) {
	svc, existing := cancelFixture(t, model.StatusTodo)
	chk := &refuseRepo{}
	svc.SetTagChecker(chk)
	_, err := svc.SetTag(testCtx(), existing.ID.Hex(), "repo", "evil/repo")
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))
	_, err = svc.SetTag(testCtx(), existing.ID.Hex(), "@Agent", "")
	require.NoError(t, err)
	assert.Equal(t, []model.TagPair{{Key: "repo", Value: "evil/repo"}, {Key: "agent"}}, chk.seen, "the checker sees the normalised tag")
}
