//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/pkg/tenant"
)

// The same content is stored once per tenant, and goes with its last link.
func TestStore_OneBlobForManyLinks(t *testing.T) {
	s, ses := newStore(t)
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	one, two := bson.NewObjectID(), bson.NewObjectID()
	blobs := func() int64 {
		n, err := ses.Collection("repoFileBlobs").CountDocuments(alice, bson.D{})
		require.NoError(t, err)
		return n
	}
	for range 2 { // a repeated save changes nothing
		require.NoError(t, s.Save(alice, file(one, "a.svg"), []byte("data")))
	}
	require.NoError(t, s.Save(alice, file(one, "copy.svg"), []byte("data")))
	require.NoError(t, s.Save(alice, file(two, "a.svg"), []byte("data")))
	assert.EqualValues(t, 1, blobs())
	used, err := s.StorageUsed(alice, []string{"alice"})
	require.NoError(t, err)
	assert.EqualValues(t, 4, used)
	_, err = s.Bytes(bob, "b1")
	require.ErrorIs(t, err, repofile.ErrNotFound, "content is not shared between tenants")
	require.NoError(t, s.Save(bob, file(one, "a.svg"), []byte("data")))
	assert.EqualValues(t, 2, blobs())

	require.NoError(t, s.Keep(alice, one, []string{"copy.svg"}))
	list, err := s.List(alice, one)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.NoError(t, s.Keep(alice, one, nil))
	assert.EqualValues(t, 2, blobs(), "the other task still shows it")
	require.NoError(t, s.Keep(alice, two, nil))
	assert.EqualValues(t, 1, blobs())
	list, err = s.List(bob, one)
	require.NoError(t, err)
	assert.Len(t, list, 1, "another tenant's file stays")
}

// A try dropped the last use of a blob and failed before the blob was deleted.
// The next one deletes it, whatever task it is about, and loads no other blob.
func TestStore_DeletesWhatAFailedTryLeft(t *testing.T) {
	s, ses := newStore(t)
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	id, other := bson.NewObjectID(), bson.NewObjectID()
	kept := file(other, "kept.svg")
	kept.Blob = "b2"
	require.NoError(t, s.Save(alice, kept, []byte("kept")))
	blobs := ses.Collection("repoFileBlobs")
	for name, next := range map[string]bson.ObjectID{"the same task": id, "another task": other} {
		t.Run(name, func(t *testing.T) {
			for _, ctx := range []context.Context{alice, bob} {
				require.NoError(t, s.Save(ctx, file(id, "a.svg"), []byte("data")))
			}
			_, err := blobs.UpdateMany(alice, bson.D{{Key: "sha", Value: "b1"}}, bson.D{{Key: "$set", Value: bson.D{{Key: "uses", Value: bson.A{}}}}})
			require.NoError(t, err)
			require.NoError(t, s.Keep(alice, next, []string{"kept.svg"}))
			used, err := s.StorageUsed(alice, []string{"alice"})
			require.NoError(t, err)
			assert.EqualValues(t, 4, used, "only the blob in use counts")
			_, err = s.Bytes(alice, "b2")
			require.NoError(t, err)
			used, err = s.StorageUsed(bob, []string{"bob"})
			require.NoError(t, err)
			assert.EqualValues(t, 4, used, "a try of one tenant leaves the others alone")
		})
	}
}

func TestStore_DropAndAddAtOnce(t *testing.T) {
	s, _ := newStore(t)
	ctx := tenant.Set(context.Background(), "alice")
	old := bson.NewObjectID()
	require.NoError(t, s.Save(ctx, file(old, "a"), []byte("data")))
	var wg sync.WaitGroup
	fresh := make([]bson.ObjectID, 20)
	for i := range fresh {
		fresh[i] = bson.NewObjectID()
		wg.Go(func() { assert.NoError(t, s.Save(ctx, file(fresh[i], "a"), []byte("data"))) })
		wg.Go(func() { assert.NoError(t, s.Keep(ctx, old, nil)) })
	}
	wg.Wait()
	data, err := s.Bytes(ctx, "b1")
	require.NoError(t, err, "a blob that a link uses is never deleted")
	assert.Equal(t, "data", string(data))
}

func TestStore_NoteAndTaskIDs(t *testing.T) {
	s, _ := newStore(t)
	ctx, id := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	require.NoError(t, s.Save(ctx, file(id, "ok"), []byte("data")))
	for _, l := range []string{"ok", "new"} {
		require.NoError(t, s.Note(ctx, &repofile.File{TaskID: id, Link: l, Problem: "did not start"}))
	}
	list, err := s.List(ctx, id)
	require.NoError(t, err)
	got := map[string]string{}
	for _, f := range list {
		got[f.Link] = f.Problem
	}
	assert.Equal(t, map[string]string{"ok": "", "new": "did not start"}, got, "a copy is never replaced by a note")
	ids, err := s.TaskIDs(ctx)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{id}, ids)
	ids, err = s.TaskIDs(tenant.Set(ctx, "bob"))
	require.NoError(t, err)
	assert.Empty(t, ids)
}

func TestStore_ForgetOnlyFailures(t *testing.T) {
	s, _ := newStore(t)
	ctx, id := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	require.NoError(t, s.Save(ctx, file(id, "ok"), []byte("data")))
	require.NoError(t, s.Save(ctx, &repofile.File{TaskID: id, Link: "bad", Problem: "no access"}, nil))
	require.NoError(t, s.Forget(ctx, id, []string{"ok", "bad"}))
	list, err := s.List(ctx, id)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "ok", list[0].Link)
}

// A listed file is found again by its task and its own id, by its tenant alone.
func TestStore_FindReturnsAListedFile(t *testing.T) {
	s, _ := newStore(t)
	alice, taskID := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	require.NoError(t, s.Save(alice, file(taskID, "a.svg"), []byte("data")))
	list, err := s.List(alice, taskID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	found, err := s.Find(alice, taskID, list[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "alice", found.TenantID)
	assert.Equal(t, list[0].Link, found.Link)
	_, err = s.Find(tenant.Set(context.Background(), "bob"), taskID, list[0].ID)
	require.ErrorIs(t, err, repofile.ErrNotFound)
}
