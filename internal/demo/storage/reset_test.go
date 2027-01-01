//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/demo"
	demomocks "iamhero.dev/internal/demo/mocks"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/mg"
)

func count(t *testing.T, ses *mg.Session, coll string, filter bson.D) int64 {
	t.Helper()
	n, err := ses.Collection(coll).CountDocuments(context.Background(), filter)
	require.NoError(t, err)
	return n
}

func demoTenant() bson.D { return bson.D{{Key: "tenantID", Value: demomode.UserID}} }

func TestReset_SeedsAnEmptyDatabaseAndSetsThePlan(t *testing.T) {
	r, ses := newResetter(t, nil)
	ctx := context.Background()
	require.NoError(t, r.Reset(ctx))

	assert.EqualValues(t, 3, count(t, ses, "projects", demoTenant()))
	assert.GreaterOrEqual(t, count(t, ses, "tasks", demoTenant()), int64(15))
	assert.EqualValues(t, 5, count(t, ses, "thoughts", demoTenant()))
	assert.EqualValues(t, 3, count(t, ses, "task_counters", demoTenant()))
	assert.EqualValues(t, 1, count(t, ses, "users", bson.D{{Key: "email", Value: demomode.Email}}))

	var sub billingmodel.Subscription
	require.NoError(t, ses.Collection("subscriptions").FindOne(ctx, demoTenant()).Decode(&sub))
	assert.Equal(t, billingmodel.PlanDemo, sub.Plan, "the demo account is on the demo plan")
}

// TestReset_IsIdempotent: running it again (a retry, or the next hour)
// ends in the same state, with no duplicated rows and the same user.
func TestReset_IsIdempotent(t *testing.T) {
	r, ses := newResetter(t, nil)
	ctx := context.Background()
	require.NoError(t, r.Reset(ctx))
	first := map[string]int64{}
	for _, c := range []string{"projects", "tasks", "task_comments", "thoughts", "task_counters", "users", "subscriptions"} {
		first[c] = count(t, ses, c, bson.D{})
	}
	require.NoError(t, r.Reset(ctx))
	require.NoError(t, r.Reset(ctx))
	for c, n := range first {
		assert.Equal(t, n, count(t, ses, c, bson.D{}), c)
	}
}

// TestReset_ClearsWhatVisitorsDidAndLeavesOtherTenantsAlone: a task, an API
// token and a push subscription added "by a visitor" are gone after the
// reset; the rows of another tenant in the same collections are not touched;
// demo sessions survive.
func TestReset_ClearsWhatVisitorsDidAndLeavesOtherTenantsAlone(t *testing.T) {
	r, ses := newResetter(t, nil)
	ctx := context.Background()
	require.NoError(t, r.Reset(ctx))

	other := "someone-else"
	for _, c := range demo.Wiped() {
		field := "tenantID"
		if f, ok := demo.OwnerFields()[c]; ok {
			field = f
		}
		_, err := ses.Collection(c).InsertMany(ctx, []any{
			bson.D{{Key: field, Value: demomode.UserID}, {Key: "visitor", Value: true}},
			bson.D{{Key: field, Value: other}, {Key: "mine", Value: true}},
		})
		require.NoError(t, err, c)
	}
	_, err := ses.Collection("user_sessions").InsertOne(ctx, bson.D{{Key: "tenantID", Value: demomode.UserID}, {Key: "method", Value: demomode.Method}})
	require.NoError(t, err)

	require.NoError(t, r.Reset(ctx))

	for _, c := range demo.Wiped() {
		assert.Zero(t, count(t, ses, c, bson.D{{Key: "visitor", Value: true}}), "%s: the visitor's row is gone", c)
		assert.EqualValues(t, 1, count(t, ses, c, bson.D{{Key: "mine", Value: true}}), "%s: another tenant's row stays", c)
	}
	assert.EqualValues(t, 1, count(t, ses, "user_sessions", demoTenant()), "demo sessions survive a reset")
	assert.GreaterOrEqual(t, count(t, ses, "tasks", demoTenant()), int64(15), "and the seed is back")
}

func TestReset_DeletesTheBlobsOfDemoAttachmentsOnly(t *testing.T) {
	var deleted []string
	blobs := demomocks.NewBlobs(t) // a failing store must not stop the reset
	blobs.EXPECT().Delete(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, key string) error {
		deleted = append(deleted, key)
		return errors.New("r2 down")
	})
	r, ses := newResetter(t, blobs)
	ctx := context.Background()
	_, err := ses.Collection("attachments").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: demomode.UserID}, {Key: "key", Value: "demo/a.png"}},
		bson.D{{Key: "tenantID", Value: demomode.UserID}}, // bytes in MongoDB: no key
		bson.D{{Key: "tenantID", Value: "other"}, {Key: "key", Value: "other/b.png"}},
	})
	require.NoError(t, err)

	require.NoError(t, r.Reset(ctx))

	assert.Equal(t, []string{"demo/a.png"}, deleted)
	assert.EqualValues(t, 1, count(t, ses, "attachments", bson.D{}), "only the other tenant's row is left")
	assert.GreaterOrEqual(t, count(t, ses, "tasks", demoTenant()), int64(15))
}
