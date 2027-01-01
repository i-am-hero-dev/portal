package apps

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	appmocks "iamhero.dev/internal/apps/mocks"
	"iamhero.dev/internal/delivery"
	githubmocks "iamhero.dev/internal/github/mocks"
)

// sinkThatAnswers is the sink under a wrapper: every delivery ends with err.
func sinkThatAnswers(t *testing.T, err error) *githubmocks.Sink {
	t.Helper()
	m := githubmocks.NewSink(t)
	m.EXPECT().Push(mock.Anything, mock.Anything).Return(err).Maybe()
	m.EXPECT().PullRequest(mock.Anything, mock.Anything).Return(err).Maybe()
	m.EXPECT().CheckRun(mock.Anything, mock.Anything).Return(err).Maybe()
	return m
}

func TestReleaseSink(t *testing.T) {
	var calls []string
	releases := appmocks.NewReleaseEvents(t)
	releases.EXPECT().Pushed(mock.Anything, mock.Anything, mock.Anything).Run(func(_ context.Context, repo, head string) {
		calls = append(calls, "push "+repo+" "+head)
	})
	releases.EXPECT().Merged(mock.Anything, mock.Anything, mock.Anything).Run(func(_ context.Context, repo, sha string) {
		calls = append(calls, "merge "+repo+" "+sha)
	})
	releases.EXPECT().Checked(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(_ context.Context, repo, sha, check string) {
		calls = append(calls, "check "+repo+" "+sha+" "+check)
	})
	s := releaseSink{Sink: sinkThatAnswers(t, nil), releases: releases}
	for _, p := range []delivery.Push{
		{Repo: "acme/app", Ref: "refs/heads/x", DefaultBranch: "main", After: "a1"},
		{Repo: "acme/app", Ref: "refs/tags/main", DefaultBranch: "main", After: "a2"},
		{Repo: "acme/app", Ref: "refs/heads/main", DefaultBranch: "main", Deleted: true},
		{Repo: "acme/app", Ref: "refs/heads/main", DefaultBranch: "main", After: "a3"},
	} {
		require.NoError(t, s.Push(context.Background(), &p))
	}
	for _, pr := range []delivery.PullRequest{
		{Repo: "acme/app", BaseBranch: "main", DefaultBranch: "main", MergeSHA: "trial"},
		{Repo: "acme/app", BaseBranch: "x", DefaultBranch: "main", Merged: true, MergeSHA: "a5"},
		{Repo: "acme/app", BaseBranch: "main", DefaultBranch: "main", Merged: true, MergeSHA: "a3"},
	} {
		require.NoError(t, s.PullRequest(context.Background(), &pr))
	}
	require.NoError(t, s.CheckRun(context.Background(), delivery.CheckRun{Repo: "acme/app", SHA: "a3", Name: "tests"}))
	assert.Equal(t, []string{"push acme/app a3", "merge acme/app a3", "check acme/app a3 tests"}, calls)

	calls = nil
	s.Sink = sinkThatAnswers(t, errors.New("no"))
	require.Error(t, s.Push(context.Background(), &delivery.Push{Ref: "refs/heads/main", DefaultBranch: "main"}))
	require.Error(t, s.CheckRun(context.Background(), delivery.CheckRun{}))
	require.Error(t, s.PullRequest(context.Background(), &delivery.PullRequest{Merged: true, MergeSHA: "a4"}))
	assert.Len(t, calls, 3, "a head that is missed here is missed for good")
}
