//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
)

// A holder that sleeps past its lease cannot insert: its page is taken back
// out and its object deleted, while the next holder takes the lock over and
// inserts.
func TestCreate_HolderPastItsLeaseCannotInsert(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	spy, count := newSpy(t, s.blobs)
	s.use(spy)
	ctx := ctxFor("lease-1")

	// The slow holder has inserted and its lease runs out; the second holder
	// takes the lock over and stores its page.
	var p2 *page.Page
	db := faulty(t, s)
	db.After("pages", 1, func() {
		expireLock(t, s, "lease-1")
		var err error
		p2, err = s.create(ctx, bson.ObjectID{}, "", "fast", html)
		require.NoError(t, err)
	})
	_, err := s.on(db.Session()).create(ctx, bson.ObjectID{}, "", "slow", html)
	require.ErrorIs(t, err, page.ErrLeaseLost)
	list, err := s.ListPublic(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1, "only the second holder's page is stored")
	assert.Equal(t, p2.ID, list[0].ID)
	assert.Equal(t, 1, count(), "the slow holder's object is gone")
}

// If the record cannot be taken back out after a lost lock, its object stays:
// a record with its bytes is safe, a record without them is broken. When the
// record is removed, the object goes too.
func TestCreate_LostFenceKeepsTheObjectWhenTheRecordStays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		failDelete bool
		wantObject int
		wantRecord int
	}{
		{"record delete fails: both stay", true, 1, 1},
		{"record delete works: both go", false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSvc(t)
			spy, count := newSpy(t, s.blobs)
			s.use(spy)
			ctx := ctxFor("fence-" + tc.name)
			db := faulty(t, s)
			// Another holder takes the lock over after the insert.
			db.After("pages", 1, func() {
				_, err := s.locks().UpdateOne(context.Background(), bson.D{{Key: "tenantID", Value: "fence-" + tc.name}},
					bson.D{{Key: "$set", Value: bson.D{{Key: "token", Value: bson.NewObjectID()}}}})
				require.NoError(t, err)
			})
			if tc.failDelete {
				db.Fail("pages", 2) // the insert, then the removal
			}
			_, err := s.on(db.Session()).create(ctx, bson.ObjectID{}, "", "p", html)
			require.Error(t, err)
			assert.Equal(t, tc.wantObject, count())
			list, lerr := s.ListPublic(ctx)
			require.NoError(t, lerr)
			assert.Len(t, list, tc.wantRecord)
		})
	}
}

// Whatever an insert error means, the object stays: the write may have landed
// (a timeout after it) and a lookup could race an insert still in flight. A
// kept orphan only costs storage. Refusals before the insert still remove the
// object (TestCreate_RefusedUploadLeavesNoObject).
func TestCreate_EveryInsertErrorKeepsTheObject(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		write bool // the record lands although the insert errors
	}{
		{"error after the write landed", true},
		{"error, nothing written", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSvc(t)
			spy, count := newSpy(t, s.blobs)
			s.use(spy)
			db := faulty(t, s)
			if tc.write {
				db.LoseAnswer("pages", 1)
			} else {
				db.Fail("pages", 1)
			}
			_, err := s.on(db.Session()).create(ctxFor("ins-"+tc.name), bson.ObjectID{}, "", "p", html)
			require.Error(t, err)
			assert.Equal(t, 1, count(), "the object is kept")
		})
	}
}
