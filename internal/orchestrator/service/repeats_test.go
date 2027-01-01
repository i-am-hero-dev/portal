package service_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// Which runs ended with nothing is what the facts read, tested in storage.
func TestStartExecutor_NothingCameOutTwice(t *testing.T) {
	w := newWorld(t)
	r := w.runners()
	w.on()
	task := w.tasks["DEMO-2"]
	w.noResult = 1
	_, err := w.svc.StartExecutor(w.ctx, task, nil)
	require.NoError(t, err)
	w.noResult = 2
	_, err = w.svc.StartExecutor(w.ctx, task, nil)
	require.ErrorIs(t, err, orchestrator.ErrNoResult)
	require.ErrorContains(t, err, "ask the owner with ask_owner")
	require.Len(t, r.tried, 1)
	w.noResult = 0
	_, err = w.svc.StartExecutor(w.ctx, w.tasks["DEMO-3"], nil)
	require.NoError(t, err, "another task")
	w.noResult = 2
	require.NoError(t, w.may(model.RoleExecutor), "a start of a person is not asked about the runs before")
}
