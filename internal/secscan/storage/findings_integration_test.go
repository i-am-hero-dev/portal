//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
)

// Two files look the same when their names are hidden, so the id of the path tells them apart.
func TestMongo_FindingsNewestFirst(t *testing.T) {
	ctx, s, id := open(t)
	old, one := finding(id, 1, readAt), finding(id, 1, readAt.Add(time.Hour))
	old.SHA, one.Path = "older", "***"
	two := one
	two.PathID = "p2"
	require.NoError(t, s.AddFindings(ctx, []model.Finding{one, two}))
	require.NoError(t, s.AddFindings(ctx, []model.Finding{old}))
	require.NoError(t, s.AddFindings(ctx, []model.Finding{two, one, old}), "read again")
	all, total, err := s.Findings(ctx, id, 10)
	require.NoError(t, err)
	assert.Equal(t, 3, total)
	require.Len(t, all, 3)
	assert.Equal(t, []string{"p2", "p1", "p1"}, []string{all[0].PathID, all[1].PathID, all[2].PathID}, "of one moment the last stored is first")
	assert.Equal(t, "older", all[2].SHA)
}

// Each part of the place of a finding makes it another one.
func TestMongo_AFindingOfAnotherPlaceIsStoredToo(t *testing.T) {
	ctx, s, id := open(t)
	other := bson.NewObjectID()
	all := []model.Finding{finding(id, 1, readAt)}
	for _, change := range []func(*model.Finding){
		func(f *model.Finding) { f.Repo = "acme/site" },
		func(f *model.Finding) { f.Rule = "exec" },
		func(f *model.Finding) { f.PathID = "p2" },
		func(f *model.Finding) { f.SHA = "b" },
		func(f *model.Finding) { f.Line = 2 },
		func(f *model.Finding) { f.ProjectID = other },
	} {
		f := finding(id, 1, readAt)
		change(&f)
		all = append(all, f)
	}
	require.NoError(t, s.AddFindings(ctx, all))
	require.NoError(t, s.AddFindings(ctx, all), "read again")
	for project, want := range map[bson.ObjectID]int{id: 6, other: 1} {
		found, total, err := s.Findings(ctx, project, 10)
		require.NoError(t, err)
		assert.Equal(t, want, total)
		assert.Len(t, found, want)
	}
}
