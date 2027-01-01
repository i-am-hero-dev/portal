//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// An upload is one document per session: a newer one replaces the older and
// gets a new version, and a delete by an old version leaves the newer one.
func TestMongoStorage_TranscriptUploads(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_agenttranscriptuploads")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	idx, err := ses.Collection("agent_transcript_uploads").Indexes().List(context.Background())
	require.NoError(t, err)
	var specs []bson.M
	require.NoError(t, idx.All(context.Background(), &specs))
	ttl := false
	for _, s := range specs {
		if s["name"] == "uploadedAt_1" {
			ttl = true
			assert.EqualValues(t, model.UploadRetention.Seconds(), s["expireAfterSeconds"])
		}
	}
	require.True(t, ttl, "TTL index on agent_transcript_uploads.uploadedAt")

	ctx := tenant.Set(context.Background(), "u1")
	first := &model.TranscriptUpload{SessionID: "s1", Machine: "mac", Body: []byte("one"), Gzip: true, UploadedAt: base}
	require.NoError(t, store.PutUpload(ctx, first))
	second := &model.TranscriptUpload{SessionID: "s1", Machine: "mac", Body: []byte("two"), UploadedAt: base}
	require.NoError(t, store.PutUpload(ctx, second))
	assert.NotEqual(t, first.Version, second.Version)

	got, err := store.FindUpload(ctx, "s1", second.Version)
	require.NoError(t, err)
	assert.Equal(t, []byte("two"), got.Body)
	assert.False(t, got.Gzip)
	got, err = store.FindUpload(ctx, "s1", first.Version)
	require.NoError(t, err, "a second upload of the session leaves the first")
	assert.Equal(t, []byte("one"), got.Body)

	require.NoError(t, store.DeleteUpload(ctx, "s1", first.Version))
	_, err = store.FindUpload(ctx, "s1", first.Version)
	assert.ErrorIs(t, err, agentevent.ErrUploadNotFound)
	_, err = store.FindUpload(ctx, "s1", second.Version)
	require.NoError(t, err, "a delete takes only its own version")

	_, err = store.FindUpload(tenant.Set(context.Background(), "u2"), "s1", second.Version)
	assert.ErrorIs(t, err, agentevent.ErrUploadNotFound, "another tenant sees nothing")

	require.NoError(t, store.DeleteUpload(ctx, "s1", second.Version))
	_, err = store.FindUpload(ctx, "s1", second.Version)
	assert.ErrorIs(t, err, agentevent.ErrUploadNotFound)
}
