// Package mgtest holds helpers for integration tests that look at how
// MongoDB ran a query.
package mgtest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Op is what the profiler recorded for one read of a collection.
type Op struct {
	Plan         string // planSummary: "IXSCAN { ... }" or "COLLSCAN"
	DocsExamined int64
	KeysExamined int64
	Returned     int64
	HasSort      bool // a SORT stage ran in memory
}

// Profile runs fn with the database profiler on and returns the reads of
// the named collection that fn caused. It tests the query the storage
// really sends, not a copy of its filter. Use a database of its own: the
// profiler is per database.
func Profile(t testing.TB, db *mongo.Database, coll string, fn func()) []Op {
	t.Helper()
	ctx := context.Background()
	profile := func(level int) error {
		return db.RunCommand(ctx, bson.D{{Key: "profile", Value: level}}).Err()
	}
	require.NoError(t, profile(0))
	require.NoError(t, db.Collection("system.profile").Drop(ctx))
	require.NoError(t, profile(2))
	t.Cleanup(func() { // the next test of the package may get this database
		assert.NoError(t, profile(0))
		assert.NoError(t, db.Collection("system.profile").Drop(ctx))
	})

	fn()

	cur, err := db.Collection("system.profile").Find(ctx, bson.D{
		{Key: "ns", Value: db.Name() + "." + coll},
		{Key: "planSummary", Value: bson.D{{Key: "$exists", Value: true}}},
	})
	require.NoError(t, err)
	var rows []struct {
		Plan         string `bson:"planSummary"`
		DocsExamined int64  `bson:"docsExamined"`
		KeysExamined int64  `bson:"keysExamined"`
		Returned     int64  `bson:"nreturned"`
		HasSort      bool   `bson:"hasSortStage"`
	}
	require.NoError(t, cur.All(ctx, &rows))
	out := make([]Op, 0, len(rows))
	for _, r := range rows {
		out = append(out, Op{Plan: r.Plan, DocsExamined: r.DocsExamined, KeysExamined: r.KeysExamined, Returned: r.Returned, HasSort: r.HasSort})
	}
	return out
}

// RequireIndex fails unless every read in ops scanned the index with the
// given key pattern, written as the profiler prints it ("tenantID: 1,
// receivedAt: -1"), and none sorted in memory. Naming the index matters:
// an older index can serve a query too, by scanning far more documents.
func RequireIndex(t testing.TB, ops []Op, keys string) {
	t.Helper()
	require.NotEmpty(t, ops, "the profiler saw no read: the query did not run")
	want := "IXSCAN { " + keys + " }"
	for _, o := range ops {
		require.Truef(t, strings.HasPrefix(o.Plan, want), "plan %q does not scan the index { %s }", o.Plan, keys)
		require.Falsef(t, o.HasSort, "plan %q sorts in memory", o.Plan)
	}
}
