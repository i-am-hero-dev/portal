package page

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

func testSession(t testing.TB) *mg.Session {
	t.Helper()
	return dockermongo.SharedSession(t, "test_page")
}

// TestMain removes the shared Mongo container if a test started one.
func TestMain(m *testing.M) {
	code := m.Run()
	dockermongo.StopShared()
	os.Exit(code)
}

func ctxFor(tid string) context.Context {
	return actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "bot"})
}

func newSvc(t *testing.T) *Service {
	t.Helper()
	ses := testSession(t)
	s := New(ses, NewMongoBlobs(ses.Collection("pageBlobs")))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

func TestUploadLink_PublishesOncePerLink(t *testing.T) {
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
	require.ErrorIs(t, err, ErrLink, "a link works once")

	got, err := s.BySlug(context.Background(), p.Slug)
	require.NoError(t, err)
	data, err := s.Bytes(context.Background(), got)
	require.NoError(t, err)
	assert.Equal(t, html, data)
	assert.Equal(t, "A", got.TenantID)
}

func TestUploadLink_BadFileSpendsTheLinkAndStoresNothing(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	tok, _, err := s.NewUploadLink(ctxFor("A"), task, "HERO-1", "")
	require.NoError(t, err)
	_, err = s.CreateWithLink(context.Background(), tok, "x.svg", []byte("<svg/>"))
	require.ErrorIs(t, err, ErrType)
	list, err := s.List(ctxFor("A"), task)
	require.NoError(t, err)
	assert.Empty(t, list)
	_, err = s.CreateWithLink(context.Background(), tok, "x.html", []byte("<p>"))
	require.ErrorIs(t, err, ErrLink)
}

func TestUploadLink_UnknownAndExpired(t *testing.T) {
	s := newSvc(t)
	_, err := s.CreateWithLink(context.Background(), "nope", "x.html", []byte("<p>"))
	require.ErrorIs(t, err, ErrLink)

	tok, _, err := s.NewUploadLink(ctxFor("A"), bson.NewObjectID(), "HERO-1", "")
	require.NoError(t, err)
	_, err = s.links().UpdateOne(context.Background(), bson.D{{Key: "hash", Value: hashToken(tok)}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "expiresAt", Value: time.Now().Add(-time.Minute)}}}})
	require.NoError(t, err)
	_, err = s.CreateWithLink(context.Background(), tok, "x.html", []byte("<p>"))
	require.ErrorIs(t, err, ErrLink)
}

func TestCreate_CapPerTask(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	for i := 0; i < MaxPerTask; i++ {
		_, err := s.create(ctxFor("A"), task, "HERO-1", "p", []byte("<p>"))
		require.NoError(t, err)
	}
	_, err := s.create(ctxFor("A"), task, "HERO-1", "p", []byte("<p>"))
	require.ErrorIs(t, err, ErrTooMany)
}

func TestDelete_UnpublishesAndIsTenantScoped(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	p, err := s.create(ctxFor("A"), task, "HERO-1", "p", []byte("<p>"))
	require.NoError(t, err)

	_, err = s.Delete(ctxFor("B"), p.ID.Hex())
	require.ErrorIs(t, err, ErrNotFound, "another tenant cannot unpublish it")
	_, err = s.Get(ctxFor("B"), p.ID.Hex())
	require.ErrorIs(t, err, ErrNotFound)

	_, err = s.Delete(ctxFor("A"), p.ID.Hex())
	require.NoError(t, err)
	_, err = s.BySlug(context.Background(), p.Slug)
	require.ErrorIs(t, err, ErrNotFound, "the slug answers 404 after unpublish")
	_, err = s.blobs.Get(context.Background(), p.StorageKey)
	require.ErrorIs(t, err, ErrNotFound, "the bytes are gone too")
}

func TestBySlug_RejectsMalformedWithoutLookup(t *testing.T) {
	s := newSvc(t)
	_, err := s.BySlug(context.Background(), "../etc/passwd")
	require.ErrorIs(t, err, ErrNotFound)
}

// quotaStub is a plan with a fixed storage cap that measures usage with the
// service itself, like the hub wiring does.
type quotaStub struct {
	capBytes int64
	svc      *Service
}

func (q quotaStub) Require(context.Context, entitlements.Feature) error     { return nil }
func (q quotaStub) CheckCount(context.Context, entitlements.Resource) error { return nil }
func (q quotaStub) Spend(context.Context, entitlements.Quota) error         { return nil }
func (q quotaStub) CheckStorage(ctx context.Context, add int64) error {
	used, err := q.svc.StorageUsed(ctx)
	if err != nil {
		return err
	}
	if used+add > q.capBytes {
		return errx.Forbidden("your plan allows too little")
	}
	return nil
}

func TestCreate_StorageQuotaPerTenant(t *testing.T) {
	s := newSvc(t)
	html := []byte("<html>" + strings.Repeat("a", 1000) + "</html>")
	size := int64(len(html))
	s.WithEntitlements(quotaStub{capBytes: 2*size + 10, svc: s})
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
	used, err := s.StorageUsed(a)
	require.NoError(t, err)
	assert.Equal(t, 2*size, used)
	_, err = s.Delete(a, first.ID.Hex())
	require.NoError(t, err)
	_, err = s.create(a, bson.NewObjectID(), "A-3", "three", html)
	require.NoError(t, err)

	// Public pages count too.
	_, err = s.create(a, bson.ObjectID{}, "", "public", html)
	require.Error(t, err)
}
