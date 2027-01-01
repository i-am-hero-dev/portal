//go:build integration

package storage

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/tenant"
)

var readAt = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

func call(at time.Time, usd float64) model.Call {
	return model.Call{At: at, Model: "claude-sonnet-5-6", USD: usd}
}

// Every answer adds to the record of its commit, a useless one too, and none replaces another.
func TestMongo_TheAnswersAboutACommit(t *testing.T) {
	ctx, s, id := open(t)
	got, err := s.ReadOf(ctx, id, repo, "a")
	require.NoError(t, err)
	assert.Equal(t, &model.Read{ProjectID: id, Repo: repo, SHA: "a"}, got, "no model was asked")

	bad := model.BadKey("p1", "claude-sonnet-5-6")
	first, second := finding(id, 1, readAt), finding(id, 2, readAt)
	for _, a := range []model.Answer{
		{Call: call(readAt, 1), Bad: bad},
		{Call: call(readAt, 2), Bad: bad},
		{Call: call(readAt, 3), Part: "p1", Findings: []model.Finding{first}},
		{Call: call(readAt, 4), Part: "p1"},
		{Call: call(readAt, 5), Part: "p2", Findings: []model.Finding{second}},
	} {
		require.NoError(t, s.Answered(ctx, id, repo, "a", &a))
	}
	got, err = s.ReadOf(ctx, id, repo, "a")
	require.NoError(t, err)
	assert.Equal(t, "alice", got.TenantID)
	assert.Len(t, got.Calls, 5)
	assert.Equal(t, call(readAt, 1), got.Calls[0])
	assert.Equal(t, 2, got.Tries("p1", "claude-sonnet-5-6"), "the same twice counts twice")
	assert.Equal(t, []string{"p1", "p2"}, got.Parts, "a part once")
	assert.Equal(t, []model.Finding{first, second}, got.Findings)
	assert.Nil(t, got.DoneAt)

	require.NoError(t, s.CommitRead(ctx, id, repo, "a", readAt))
	got, err = s.ReadOf(ctx, id, repo, "a")
	require.NoError(t, err)
	require.NotNil(t, got.DoneAt)
	assert.True(t, readAt.Equal(*got.DoneAt))
	assert.Len(t, got.Calls, 5, "the rest stays")

	for name, of := range map[string]struct {
		ctx       context.Context
		project   bson.ObjectID
		repo, sha string
	}{
		"another commit":  {ctx, id, repo, "b"},
		"another repo":    {ctx, id, "acme/site", "a"},
		"another project": {ctx, bson.NewObjectID(), repo, "a"},
		"another tenant":  {tenant.Set(ctx, "bob"), id, repo, "a"},
	} {
		got, err = s.ReadOf(of.ctx, of.project, of.repo, of.sha)
		require.NoError(t, err, name)
		assert.Equal(t, &model.Read{ProjectID: of.project, Repo: of.repo, SHA: of.sha}, got, name)
	}
}

func TestMongo_WhatWasReadInFull(t *testing.T) {
	ctx, s, id := open(t)
	require.NoError(t, s.CommitRead(ctx, id, repo, "a", readAt))
	require.NoError(t, s.Answered(ctx, id, repo, "b", &model.Answer{Call: call(readAt, 1), Part: "p1"}))
	require.NoError(t, s.CommitRead(ctx, id, "acme/site", "c", readAt))
	require.NoError(t, s.CommitRead(ctx, bson.NewObjectID(), repo, "c", readAt))
	require.NoError(t, s.CommitRead(tenant.Set(ctx, "bob"), id, repo, "c", readAt))
	require.NoError(t, s.CommitRead(ctx, id, repo, "d", readAt))
	got, err := s.ReadInFull(ctx, id, repo, []string{"a", "b", "c"})
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"a": true}, got, "not one with an answer only, nor one of another repo, project or tenant")
	got, err = s.ReadInFull(ctx, id, repo, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// A commit may have answers of two days: only those since the moment count.
func TestMongo_WhatTheAnswersCostSince(t *testing.T) {
	ctx, s, id := open(t)
	answered := func(sha string, c model.Call) {
		require.NoError(t, s.Answered(ctx, id, repo, sha, &model.Answer{Call: c}))
	}
	unpriced := call(readAt.Add(-time.Hour), 0)
	unpriced.Unpriced = 9
	answered("a", unpriced)
	answered("a", call(readAt.Add(-time.Millisecond), 1))
	answered("a", call(readAt, 2))
	answered("b", call(readAt.Add(time.Hour), 4))
	require.NoError(t, s.Answered(ctx, bson.NewObjectID(), repo, "a", &model.Answer{Call: call(readAt, 8)}))
	require.NoError(t, s.Answered(tenant.Set(ctx, "bob"), id, repo, "a", &model.Answer{Call: call(readAt, 16)}))

	usd, some, err := s.Spent(ctx, id, readAt)
	require.NoError(t, err)
	assert.InDelta(t, 6, usd, 1e-9)
	assert.False(t, some)
	usd, some, err = s.Spent(ctx, id, readAt.Add(-time.Hour))
	require.NoError(t, err)
	assert.InDelta(t, 7, usd, 1e-9)
	assert.True(t, some, "one has no known price")
}

// All of them make the record of the commit, and it is made once.
func TestMongo_AnswersAtTheSameMoment(t *testing.T) {
	ctx, s, id := open(t)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = s.Answered(ctx, id, repo, "a", &model.Answer{Call: call(readAt, 1)}) })
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	n, err := s.reads.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	got, err := s.ReadOf(ctx, id, repo, "a")
	require.NoError(t, err)
	assert.Len(t, got.Calls, 2)
}
