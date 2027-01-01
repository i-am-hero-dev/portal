//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	releasemodel "iamhero.dev/internal/release/model"
	releasestore "iamhero.dev/internal/release/storage"
	holdmocks "iamhero.dev/internal/secscan/holds/mocks"
	scanmocks "iamhero.dev/internal/secscan/mocks"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/utc"
)

// The other worker decides between this one's read of the line and its write: no mark.
func TestHolds_ADecisionThatCameFirstLeavesNoHold(t *testing.T) {
	for _, first := range []string{model.HoldLive, model.HoldUnknown} {
		t.Run(first, func(t *testing.T) {
			r := newHoldRig(t)
			r.secret(t, 1, "DEMO-7")
			id := r.findings(t)[0].ID
			s := r.sweeper(t, nil)
			real := s.Lines
			lines := holdmocks.NewLines(t)
			lines.EXPECT().Get(mock.Anything, r.project).RunAndReturn(func(ctx context.Context, project bson.ObjectID) (*releasemodel.Line, error) {
				won, err := r.store.DecideHold(ctx, id, model.HoldPending, first, nil)
				require.NoError(t, err)
				require.True(t, won)
				return real.Get(ctx, project)
			}).Once()
			s.Lines = lines
			assert.Zero(t, run(t, r, s))
			assert.Empty(t, r.open(t))
			assert.Equal(t, first, r.findings(t)[0].Hold)
		})
	}
}

// Given up while the line was read again: the commit that then shows up is never held.
func TestHolds_GivenUpStaysWhenTheLineCatchesUp(t *testing.T) {
	r := newHoldRig(t)
	lines := releasestore.NewLines(r.ses)
	read := func(base string) {
		require.NoError(t, lines.SaveRead(r.ctx, &releasemodel.Line{ProjectID: r.project, Repo: "acme/shop", Base: base, Head: headSHA,
			Commits: []releasemodel.Commit{{SHA: headSHA}}}))
	}
	read("older")
	r.secret(t, 1, "DEMO-7")
	s := r.sweeper(t, nil)
	github, repo := scanmocks.NewGitHub(t), scanmocks.NewRepo(t)
	github.EXPECT().OpenScan(mock.Anything, "alice", r.project, "acme/shop").Return(repo, nil).Once()
	repo.EXPECT().Between(mock.Anything, prodSHA, headSHA, 1).Return(nil, 1, true, nil).Once()
	s.GitHub, s.Now = github, func() time.Time { return utc.Now().Add(8 * 24 * time.Hour) }
	assert.Zero(t, run(t, r, s))
	assert.Equal(t, model.HoldUnknown, r.findings(t)[0].Hold)

	read(prodSHA)
	assert.Zero(t, run(t, r, s))
	assert.Empty(t, r.open(t))
	assert.Equal(t, model.HoldUnknown, r.findings(t)[0].Hold)
}
