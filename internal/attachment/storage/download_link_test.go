//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
)

func TestDownloadLink_OneUseAndExpiry(t *testing.T) {
	s := newSvc(t)
	require.NoError(t, s.EnsureDownloadLinkIndexes(context.Background()))
	ctx := ctxFor("tenant-dl")
	a, err := s.Add(ctx, bson.NewObjectID(), "n.txt", []byte("hello"))
	require.NoError(t, err)

	token, _, err := s.NewDownloadLink(ctx, a)
	require.NoError(t, err)
	got, err := s.UseDownloadLink(context.Background(), token)
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got.Data))
	_, err = s.UseDownloadLink(context.Background(), token)
	require.ErrorIs(t, err, attachment.ErrDownloadUsed)
	_, err = s.UseDownloadLink(context.Background(), "nope")
	require.ErrorIs(t, err, attachment.ErrDownloadUnknown)

	expired, _, err := s.NewDownloadLink(ctx, a)
	require.NoError(t, err)
	// The first link is used by now, so the unused one is the one to expire.
	_, err = testSession(t).Collection("attachmentDownloadLinks").UpdateOne(ctx, bson.D{{Key: "usedAt", Value: nil}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "expiresAt", Value: a.CreatedAt.Add(-time.Minute)}}}})
	require.NoError(t, err)
	_, err = s.UseDownloadLink(context.Background(), expired)
	require.ErrorIs(t, err, attachment.ErrDownloadExpired)

	text, err := s.InlineText(ctx, a)
	require.NoError(t, err)
	assert.Equal(t, "hello", text)
}
