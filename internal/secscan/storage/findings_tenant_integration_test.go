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
	"iamhero.dev/pkg/utc"
)

func TestMongo_WaitingLeavesOutRowsWithoutATenant(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	// Both are older than every valid one: no tenant field, and an empty one.
	for line, extra := range []bson.D{nil, {{Key: fieldTenant, Value: ""}}} {
		row := append(bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: fieldProject, Value: project}, {Key: fieldRepo, Value: repo}, {Key: fieldRule, Value: "secret"},
			{Key: fieldPathID, Value: "p0"}, {Key: fieldSHA, Value: "a1b2c3d4"}, {Key: "line", Value: line}, {Key: fieldFound, Value: at.Add(-time.Hour)}, {Key: fieldWaits, Value: true}}, extra...)
		_, err := s.findings.InsertOne(ctx, row)
		require.NoError(t, err)
	}
	for line := 1; line <= 20; line++ {
		require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, line, at.Add(time.Duration(line)*time.Second))}))
	}

	got, err := s.Waiting(context.Background(), 20)
	require.NoError(t, err)
	require.Len(t, got, 20)
	for i := range got {
		assert.Equal(t, i+1, got[i].Line)
		require.NoError(t, s.Linked(tenant.Set(context.Background(), got[i].TenantID), got[i].ID, "DEMO-1"))
	}
	left, err := s.Waiting(context.Background(), 20)
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestMongo_LinkedAndTriedKeepToTheTenant(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 1, at)}))
	before, err := s.Waiting(ctx, 1)
	require.NoError(t, err)
	require.Len(t, before, 1)
	id := before[0].ID

	none, other := context.Background(), tenant.Set(context.Background(), "mallory")
	assert.ErrorIs(t, s.Linked(none, id, "DEMO-7"), errNoTenant)
	assert.ErrorIs(t, s.Tried(none, id, at), errNoTenant)
	assert.NoError(t, s.Linked(other, id, "DEMO-7"))
	assert.NoError(t, s.Tried(other, id, at))

	after, err := s.Waiting(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}
