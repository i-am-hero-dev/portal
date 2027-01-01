package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// The two by hand of a head are one limit, whoever asks, and the history can name each.
func TestService_AskBuild_OneLimitForBoth(t *testing.T) {
	w := newBuildWorld(t, "failure")
	owner := w.ctx
	manager := actor.Set(w.ctx, actor.Actor{ID: "key-1", Type: actor.TypeAgent, Name: "pm"})
	started := func() {
		t.Helper()
		d, err := w.store.Find(w.ctx, w.own)
		require.NoError(t, err)
		last := d.Builds[len(d.Builds)-1].ID
		require.NoError(t, d.TakeBuild(last, 1, 2, "failure", utc.Now()))
		require.NoError(t, d.EndBuild(last, 3, "failure", utc.Now()))
		require.NoError(t, w.store.Save(w.ctx, d))
	}

	w.ctx = actor.Set(owner, actor.Actor{ID: "u1", Type: actor.TypeUser})
	require.NoError(t, w.ask("a1"))
	started()
	w.ctx = manager
	require.NoError(t, w.ask("a1"))
	started()
	err := w.ask("a1")

	require.ErrorContains(t, err, model.ErrBuildsUsed.Error())
	builds := w.builds(t)
	require.Len(t, builds, 2)
	assert.Equal(t, "the owner", builds[0].AskedBy())
	assert.Equal(t, "the project manager (pm)", builds[1].AskedBy())
}
