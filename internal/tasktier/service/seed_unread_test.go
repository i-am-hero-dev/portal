//go:build integration

package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// While the repo's file was never read the set in force is unknown, not without security.
func TestCanPredict_TheFileIsNotReadYet(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	_, err := e.svc.CanPredict(e.ctx, &model.Task{ProjectID: e.pid}, "only")
	assert.ErrorIs(t, err, tasktier.ErrFileNotRead)
	e.refresh()
	can, err := e.svc.CanPredict(e.ctx, &model.Task{ProjectID: e.pid}, "only")
	assert.NoError(t, err)
	assert.True(t, can)
}
