package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
)

// A commit that holds the release is given to the check of what stands still, and a run
// is told of each such commit once.
func TestWake_ACommitHoldsMain(t *testing.T) {
	s := newWakes(t)
	c := &releasemodel.Commit{SHA: "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0", At: s.now().Add(-time.Hour)}
	blocked := &release.Block{Reason: release.ReasonNoReview, Commit: c, Tasks: []string{"DEMO-2"}}
	releases := svcmocks.NewReleases(t)
	releases.EXPECT().Candidate(mock.Anything, s.project).RunAndReturn(func(context.Context, bson.ObjectID) (*release.State, error) {
		return &release.State{Answer: release.Answer{Blocked: blocked}}, nil
	})
	s.cfg.Releases = releases
	s.build()

	s.beat()
	require.Len(t, s.texts, 1, "the check found somebody on it")
	assert.Len(t, s.wrote.checked, 1)
	holds := model.Event{Kind: model.EventHoldsMain, At: c.At, SHA: c.SHA, Detail: string(release.ReasonNoReview), TaskKey: "DEMO-2"}
	require.NotNil(t, s.stuckFor.Holds)
	assert.Equal(t, holds, *s.stuckFor.Holds)
	assert.Equal(t, []string{"DEMO-2"}, s.stuckFor.HoldsTasks)

	s.stuck = []model.Event{holds}
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-2 holds main at commit a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0 (not_reviewed) and nobody works on it")
	s.finishTold(model.Reason{Kind: model.EventHoldsMain, TaskKey: "DEMO-2", Who: c.SHA})
	s.beat()
	require.Len(t, s.texts, 2, "a run knows of it")

	next := *c
	next.SHA = "b" + c.SHA[1:]
	blocked = &release.Block{Reason: release.ReasonNoTask, Commit: &next}
	s.stuck = []model.Event{{Kind: model.EventHoldsMain, At: next.At, SHA: next.SHA, Detail: string(release.ReasonNoTask)}}
	s.beat()
	require.Len(t, s.texts, 3, "another commit")
	assert.Equal(t, s.stuck[0], *s.stuckFor.Holds)
	assert.Empty(t, s.stuckFor.HoldsTasks)
	assert.Contains(t, s.woke(), "\"the heartbeat")
	assert.Contains(t, s.woke(), "holds main at commit "+next.SHA+" (no_task)")
	woke := []model.Reason{{Kind: model.EventHeartbeat}, {Kind: model.EventHoldsMain, Who: next.SHA}}
	assert.Equal(t, s.started[2].ID, s.newest().RunID)
	assert.Equal(t, woke, s.newest().Log.Woke)
	kept := &model.Log{Woke: woke}
	s.cfg.Store.(*mocks.Store).EXPECT().RunLog(mock.Anything, s.started[2].ID).Return(kept, nil).Once()
	run, err := s.svc.Woke(s.ctx, s.started[2].ID)
	require.NoError(t, err)
	assert.Same(t, kept, run)
}
