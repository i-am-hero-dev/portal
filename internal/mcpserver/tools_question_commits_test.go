package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/errx"
)

// releasesAt is a release service whose candidate is this state.
func releasesAt(t *testing.T, st *release.State) *mocks.Releases {
	m := mocks.NewReleases(t)
	m.EXPECT().Candidate(mock.Anything, mock.Anything).Return(st, nil).Maybe()
	return m
}

// ask_owner keeps the full shas of commits after production and refuses others.
func TestCommitsToApprove(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	bare := func() *mcpserver.Server { return mcpserver.Bare(&mcpserver.Config{}) }
	s := bare().SetReleases(releasesAt(t, &release.State{Line: &releasemodel.Line{Commits: []releasemodel.Commit{{SHA: a}, {SHA: b}}}}))
	got, err := mcpserver.CommitsToApprove(s, context.Background(), bson.NewObjectID(), []string{"bbbbbbb", " " + a, "aaaaaaaa"})
	require.NoError(t, err)
	assert.Equal(t, []string{b, a}, got)
	for _, sha := range []string{"ccccccc", "aaa", ""} {
		_, err = mcpserver.CommitsToApprove(s, context.Background(), bson.NewObjectID(), []string{a, sha})
		assert.Equal(t, 422, errx.HTTPStatus(err), sha)
	}
	s = bare().SetReleases(releasesAt(t, &release.State{}))
	_, err = mcpserver.CommitsToApprove(s, context.Background(), bson.NewObjectID(), []string{a})
	assert.Equal(t, 422, errx.HTTPStatus(err), "no release line")
	s = bare()
	_, err = mcpserver.CommitsToApprove(s, context.Background(), bson.NewObjectID(), []string{a})
	assert.Equal(t, 422, errx.HTTPStatus(err))
	got, err = mcpserver.CommitsToApprove(s, context.Background(), bson.NewObjectID(), nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// The owner is asked only about a commit that no review can clear.
func TestCommitsToApprove_OnlyWhatTheOwnerDecides(t *testing.T) {
	c := releasemodel.Commit{SHA: strings.Repeat("a", 40)}
	l := &releasemodel.Line{Commits: []releasemodel.Commit{c}}
	for want, st := range map[string]release.Standing{
		"get a review of it by another model": {Block: &release.Block{Reason: release.ReasonNoReview}},
		"is on hold":                          {Block: &release.Block{Reason: release.ReasonHold}, Hold: &releasemodel.Mark{}},
		"message a Codex session":             {Block: &release.Block{Reason: release.ReasonNoTask}},
		"it needs no approval":                {},
	} {
		st.Commit = &c
		s := mcpserver.Bare(&mcpserver.Config{}).SetReleases(releasesAt(t, &release.State{Line: l, Standings: []release.Standing{st}}))
		_, err := mcpserver.CommitsToApprove(s, context.Background(), bson.NewObjectID(), []string{c.SHA})
		require.ErrorContains(t, err, want)
		assert.Equal(t, 422, errx.HTTPStatus(err))
	}
	back := release.Standing{Commit: &c, Block: &release.Block{Reason: release.ReasonBack}}
	s := mcpserver.Bare(&mcpserver.Config{}).SetReleases(releasesAt(t, &release.State{Line: l, Standings: []release.Standing{back}}))
	got, err := mcpserver.CommitsToApprove(s, context.Background(), bson.NewObjectID(), []string{c.SHA})
	require.NoError(t, err)
	assert.Equal(t, []string{c.SHA}, got)
}
