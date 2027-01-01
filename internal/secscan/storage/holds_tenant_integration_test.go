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
	"iamhero.dev/pkg/utc"
)

// A row without a tenant can never be written to, so it takes no place in a queue.
func TestMongo_HoldQueuesLeaveOutRowsWithoutATenant(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	states := []string{model.HoldPending, model.HoldHolding}
	for _, state := range states {
		for _, extra := range []bson.D{nil, {{Key: fieldTenant, Value: ""}}} {
			row := append(bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: fieldProject, Value: project}, {Key: fieldRepo, Value: repo},
				{Key: fieldRule, Value: "secret"}, {Key: fieldPathID, Value: state}, {Key: fieldSHA, Value: "a1b2c3d4"},
				{Key: "line", Value: len(extra)}, {Key: fieldHold, Value: state}, {Key: fieldHoldLookAt, Value: at.Add(-time.Hour)}}, extra...)
			_, err := s.findings.InsertOne(ctx, row)
			require.NoError(t, err)
		}
	}
	require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 7, at), finding(project, 8, at)}))
	_, err := s.findings.UpdateMany(ctx, bson.D{{Key: "line", Value: bson.D{{Key: "$gte", Value: 7}}}},
		bson.D{{Key: "$unset", Value: bson.D{{Key: fieldWaits, Value: ""}}}})
	require.NoError(t, err)
	_, err = s.findings.UpdateMany(ctx, bson.D{{Key: "line", Value: 8}}, bson.D{{Key: opSet, Value: bson.D{{Key: fieldHold, Value: model.HoldHolding}}}})
	require.NoError(t, err)

	for i, state := range states {
		got, err := s.HoldQueue(context.Background(), state, 2)
		require.NoError(t, err)
		require.Len(t, got, 1, state)
		assert.Equal(t, 7+i, got[0].Line, state)
	}
}

// Without a tenant a write is refused: no panic, and nothing of any tenant changes.
func TestMongo_AHoldWriteWithoutATenant(t *testing.T) {
	ctx, s, project := open(t)
	require.NoError(t, s.AddFindings(ctx, []model.Finding{finding(project, 1, utc.Now())}))
	before, _, err := s.Findings(ctx, project, 1)
	require.NoError(t, err)
	_, err = s.DecideHold(context.Background(), before[0].ID, model.HoldPending, model.HoldLive, nil)
	require.ErrorIs(t, err, errNoTenant)
	require.ErrorIs(t, s.LookedAtHold(context.Background(), before[0].ID, model.HoldPending, utc.Now().Add(time.Hour)), errNoTenant)
	after, _, err := s.Findings(ctx, project, 1)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}
