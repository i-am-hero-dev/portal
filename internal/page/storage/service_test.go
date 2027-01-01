//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/utc"
)

func TestUploadLink_PublishesOncePerLink(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	task := bson.NewObjectID()
	tok, _, err := s.NewUploadLink(ctxFor("A"), task, "HERO-1", "Pick a frame")
	require.NoError(t, err)

	html := []byte(`<html><script>document.cookie</script></html>`)
	p, err := s.CreateWithLink(context.Background(), tok, "page.html", html)
	require.NoError(t, err)
	assert.Equal(t, "Pick a frame", p.Title)
	assert.True(t, validSlug(p.Slug))
	assert.Equal(t, "bot", p.CreatedBy.Name)
	assert.Equal(t, 1, p.Version)

	_, err = s.CreateWithLink(context.Background(), tok, "page.html", html)
	require.ErrorIs(t, err, page.ErrLink, "a link works once")

	got, err := s.BySlug(context.Background(), p.Slug)
	require.NoError(t, err)
	data, err := s.Bytes(context.Background(), got)
	require.NoError(t, err)
	assert.Equal(t, html, data)
	assert.Equal(t, "A", got.TenantID)
}

func TestUploadLink_BadFileSpendsTheLinkAndStoresNothing(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	task := bson.NewObjectID()
	tok, _, err := s.NewUploadLink(ctxFor("A"), task, "HERO-1", "")
	require.NoError(t, err)
	_, err = s.CreateWithLink(context.Background(), tok, "x.svg", []byte("<svg/>"))
	require.ErrorIs(t, err, page.ErrType)
	list, err := s.List(ctxFor("A"), task)
	require.NoError(t, err)
	assert.Empty(t, list)
	_, err = s.CreateWithLink(context.Background(), tok, "x.html", []byte("<p>"))
	require.ErrorIs(t, err, page.ErrLink)
}

func TestUploadLink_UnknownAndExpired(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	_, err := s.CreateWithLink(context.Background(), "nope", "x.html", []byte("<p>"))
	require.ErrorIs(t, err, page.ErrLink)

	tok, _, err := s.NewUploadLink(ctxFor("A"), bson.NewObjectID(), "HERO-1", "")
	require.NoError(t, err)
	_, err = s.links().UpdateOne(context.Background(), bson.D{{Key: "hash", Value: hashToken(tok)}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "expiresAt", Value: utc.Now().Add(-time.Minute)}}}})
	require.NoError(t, err)
	_, err = s.CreateWithLink(context.Background(), tok, "x.html", []byte("<p>"))
	require.ErrorIs(t, err, page.ErrLink)
}

func TestCreate_CapPerTask(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	task := bson.NewObjectID()
	for i := 0; i < page.MaxPerTask; i++ {
		_, err := s.create(ctxFor("A"), task, "HERO-1", "p", []byte("<p>"))
		require.NoError(t, err)
	}
	_, err := s.create(ctxFor("A"), task, "HERO-1", "p", []byte("<p>"))
	require.ErrorIs(t, err, page.ErrTooMany)
}

func TestDelete_UnpublishesAndIsTenantScoped(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	task := bson.NewObjectID()
	p, err := s.create(ctxFor("A"), task, "HERO-1", "p", []byte("<p>"))
	require.NoError(t, err)

	_, err = s.Delete(ctxFor("B"), p.ID.Hex())
	require.ErrorIs(t, err, page.ErrNotFound, "another tenant cannot unpublish it")
	_, err = s.Get(ctxFor("B"), p.ID.Hex())
	require.ErrorIs(t, err, page.ErrNotFound)

	_, err = s.Delete(ctxFor("A"), p.ID.Hex())
	require.NoError(t, err)
	_, err = s.BySlug(context.Background(), p.Slug)
	require.ErrorIs(t, err, page.ErrNotFound, "the slug answers 404 after unpublish")
	_, err = s.blobs.Get(context.Background(), p.StorageKey)
	require.ErrorIs(t, err, page.ErrNotFound, "the bytes are gone too")
}

func TestCreate_StorageQuotaPerTenant(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	html := []byte("<html>" + strings.Repeat("a", 1000) + "</html>")
	size := int64(len(html))
	s.WithEntitlements(newQuota(t, s, 2*size+10))
	a, b := ctxFor("quota-A"), ctxFor("quota-B")

	first, err := s.create(a, bson.NewObjectID(), "A-1", "one", html)
	require.NoError(t, err)
	_, err = s.create(a, bson.NewObjectID(), "A-2", "two", html)
	require.NoError(t, err)
	_, err = s.create(a, bson.NewObjectID(), "A-3", "three", html)
	require.Error(t, err, "the third page passes the tenant total")
	assert.Contains(t, err.Error(), "plan")

	// Another tenant has its own total.
	_, err = s.create(b, bson.NewObjectID(), "B-1", "one", html)
	require.NoError(t, err)

	// Unpublishing frees the space at once.
	used, err := s.StorageUsed(a, []string{"quota-A"})
	require.NoError(t, err)
	assert.Equal(t, 2*size, used)
	used, err = s.StorageUsed(a, []string{"quota-A", "quota-B"})
	require.NoError(t, err)
	assert.Equal(t, 3*size, used, "the tenants of one owner count together")
	_, err = s.Delete(a, first.ID.Hex())
	require.NoError(t, err)
	_, err = s.create(a, bson.NewObjectID(), "A-3", "three", html)
	require.NoError(t, err)

	// Public pages count too.
	_, err = s.create(a, bson.ObjectID{}, "", "public", html)
	require.ErrorContains(t, err, "plan")
}
