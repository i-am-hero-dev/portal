//go:build integration

package storage_test

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// The tenant's storage sum comes from the (tenantID, size) index: the plan
// examines no document, so the file bytes of the attachments are never read.
func TestStorageUsed_ReadsTheIndexNotTheFiles(t *testing.T) {
	s := newSvc(t)
	tenantID := bson.NewObjectID().Hex() // new each time: earlier runs leave files
	ctx := ctxFor(tenantID)
	require.NoError(t, s.EnsureIndexes(ctx))
	task := bson.NewObjectID()
	img := pngBytes(t)
	for range 3 {
		_, err := s.Add(ctx, task, "shot.png", img)
		require.NoError(t, err)
	}
	otherID := bson.NewObjectID().Hex()
	other := ctxFor(otherID)
	_, err := s.Add(other, task, "shot.png", img)
	require.NoError(t, err)

	used, err := s.StorageUsed(ctx, []string{tenantID})
	require.NoError(t, err)
	assert.EqualValues(t, 3*len(img), used)
	used, err = s.StorageUsed(ctx, []string{tenantID, otherID})
	require.NoError(t, err)
	assert.EqualValues(t, 4*len(img), used, "the tenants of one owner count together")

	// explain the same pipeline the sum runs.
	var res bson.M
	files := testSession(t).Collection("attachments")
	err = files.Database().RunCommand(ctx, bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "aggregate", Value: files.Name()},
			{Key: "cursor", Value: bson.D{}},
			{Key: "pipeline", Value: bson.A{
				bson.D{{Key: "$match", Value: bson.D{{Key: "tenantID", Value: bson.D{{Key: "$in", Value: []string{tenantID, otherID}}}}}}},
				bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: nil}, {Key: "bytes", Value: bson.D{{Key: "$sum", Value: "$size"}}}}}},
			}},
		}},
		{Key: "verbosity", Value: "executionStats"},
	}).Decode(&res)
	require.NoError(t, err)
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	// The aggregation's explain nests executionStats by engine; every
	// totalDocsExamined in it must be 0.
	found := regexp.MustCompile(`"totalDocsExamined":(\d+)`).FindAllStringSubmatch(string(raw), -1)
	require.NotEmpty(t, found, string(raw))
	for _, m := range found {
		assert.Equal(t, "0", m[1], "no attachment document is loaded")
	}
}
