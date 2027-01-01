//go:build integration

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/tenant"
)

// Another project, and the same project id of another tenant, stand at the same commits with the
// same problems. Every write leaves them as they are.
func TestMongo_AWriteChangesOneScan(t *testing.T) {
	ctx, s, id := open(t)
	type scan struct {
		ctx context.Context
		id  bson.ObjectID
	}
	others := []scan{{ctx, bson.NewObjectID()}, {tenant.Set(ctx, "bob"), id}}
	mine := scan{ctx, id}
	get := func(o scan) *model.Scan {
		got, err := s.Get(o.ctx, o.id)
		require.NoError(t, err)
		return got
	}
	problems := []model.Problem{{Repo: repo, Why: "too large", From: "a", Head: "c"}}
	for _, o := range append(others, mine) { // mine last: a filter that is too wide meets the others first
		require.NoError(t, s.SetInterval(o.ctx, o.id, 0, 7, true))
		require.NoError(t, s.SetIDKey(o.ctx, o.id, "", "sealed"))
		require.NoError(t, s.Move(o.ctx, o.id, 0, repo, "", "a"))
		require.NoError(t, s.MoveRead(o.ctx, o.id, 0, 0, repo, "", "a"))
		_, stored, err := s.Finish(o.ctx, o.id, &model.Result{StartedAt: readAt, EndedAt: readAt, Problems: problems, Read: &model.ReadResult{Problems: problems}})
		require.NoError(t, err)
		require.True(t, stored)
	}
	before := []*model.Scan{get(others[0]), get(others[1])}

	require.NoError(t, s.Pass(ctx, id, repo, "a", "c"))
	require.NoError(t, s.PassRead(ctx, id, repo, "a", "c"))
	require.NoError(t, s.Move(ctx, id, 0, repo, "c", "d"))
	require.NoError(t, s.MoveRead(ctx, id, 0, 0, repo, "c", "d"))
	require.NoError(t, s.SetIDKey(ctx, id, "sealed", "sealed again"))
	_, stored, err := s.Finish(ctx, id, &model.Result{StartedAt: readAt.Add(time.Hour), EndedAt: readAt.Add(time.Hour), Commits: 5})
	require.NoError(t, err)
	assert.True(t, stored)
	require.NoError(t, s.SetInterval(ctx, id, 1, 3, true))

	got := get(mine)
	assert.Equal(t, []any{"d", "d", "sealed again", 5, 3}, []any{got.Checkpoint(repo), got.ReadCheckpoint(repo), got.IDKey, got.Last.Commits, got.EveryDays})
	assert.Equal(t, before, []*model.Scan{get(others[0]), get(others[1])})
}
