package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestRemoving_PollsUntilTheRunnerAnswered(t *testing.T) {
	now := time.Now()
	asked := now.Add(-5 * time.Second)
	r := &model.Runner{RemoveAt: &asked}
	require.True(t, removing([]*model.Runner{r}, now), "taken by the runner, no answer yet")
	r.Status.Removals = []model.RemoveResult{{Path: "/p", At: asked.Add(-time.Hour)}}
	require.True(t, removing([]*model.Runner{r}, now), "an older answer does not count")
	r.Status.Removals = append(r.Status.Removals, model.RemoveResult{Path: "/p", Removed: true, At: now})
	require.False(t, removing([]*model.Runner{r}, now), "answered")
	long := now.Add(-2 * time.Minute)
	require.False(t, removing([]*model.Runner{{RemoveAt: &long}}, now), "gives up after a minute")
	require.True(t, removing([]*model.Runner{{Remove: []model.RemoveRequest{{Path: "/p"}}}}, now), "still queued")
}
