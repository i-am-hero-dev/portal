package attachment

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// testSession(t) is the package's database on the shared Mongo container; a
// test that calls it is skipped without Docker.
func testSession(t testing.TB) *mg.Session {
	t.Helper()
	return dockermongo.SharedSession(t, "test_attachment")
}

// TestMain removes the shared Mongo container if a test started one
// (HERO-291: Mongo starts on first use, so unit tests run without Docker).
func TestMain(m *testing.M) {
	code := m.Run()
	dockermongo.StopShared()
	os.Exit(code)
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func ctxFor(tid string) context.Context {
	return actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "bot"})
}

func newSvc(t *testing.T) *Service {
	t.Helper()
	s := New(testSession(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	require.NoError(t, s.EnsureLinkIndexes(context.Background()))
	return s
}

func TestAdd_SniffsTypeAndIsolatesTenants(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	a, err := s.Add(ctxFor("A"), task, "../../etc/shot.png", pngBytes(t))
	require.NoError(t, err)
	assert.Equal(t, "image/png", a.ContentType)
	assert.Equal(t, "shot.png", a.Name, "path parts stripped")
	assert.Equal(t, "bot", a.Author)

	_, err = s.Add(ctxFor("A"), task, "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	require.ErrorIs(t, err, ErrType, "svg refused")
	_, err = s.Add(ctxFor("A"), task, "x.png", []byte("<html><script>alert(1)</script>"))
	require.ErrorIs(t, err, ErrType, "the name does not decide the type")
	_, err = s.Add(ctxFor("A"), task, "big.png", make([]byte, MaxSize+1))
	require.ErrorIs(t, err, ErrTooBig)

	_, err = s.Get(ctxFor("B"), a.ID.Hex())
	require.ErrorIs(t, err, ErrNotFound, "another tenant cannot read it")
	list, err := s.List(ctxFor("A"), task)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Nil(t, list[0].Data, "listing does not load bytes")
}

func TestUploadLink_SingleUseAndBoundToTask(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	token, _, err := s.NewUploadLink(ctxFor("A"), task)
	require.NoError(t, err)

	a, err := s.AddWithLink(context.Background(), token, "shot.png", pngBytes(t))
	require.NoError(t, err)
	assert.Equal(t, task, a.TaskID)
	assert.Equal(t, "A", a.TenantID, "tenant comes from the link, not the request")

	_, err = s.AddWithLink(context.Background(), token, "again.png", pngBytes(t))
	require.ErrorIs(t, err, ErrLinkInvalid, "a link works once")
	_, err = s.AddWithLink(context.Background(), "bogus", "x.png", pngBytes(t))
	require.ErrorIs(t, err, ErrLinkInvalid)
}

// memBlobs is an in-memory Blobs.
type memBlobs struct{ objs map[string][]byte }

func (m *memBlobs) Put(_ context.Context, key, _ string, data []byte) error {
	m.objs[key] = data
	return nil
}

func (m *memBlobs) Delete(_ context.Context, key string) error {
	delete(m.objs, key)
	return nil
}

func (m *memBlobs) URL(_ context.Context, key, _ string, _ bool) (string, error) {
	return "https://r2.example/" + key, nil
}

func (m *memBlobs) Get(_ context.Context, key string) ([]byte, error) {
	return m.objs[key], nil
}

func TestAdd_WithBlobs_StoresOutsideMongo(t *testing.T) {
	blobs := &memBlobs{objs: map[string][]byte{}}
	s := newSvc(t).WithBlobs(blobs)
	task := bson.NewObjectID()
	a, err := s.Add(ctxFor("A"), task, "shot.png", pngBytes(t))
	require.NoError(t, err)
	require.NotEmpty(t, a.Key)
	assert.Contains(t, a.Key, "A/"+task.Hex()+"/", "key scoped by tenant and task")
	assert.Len(t, blobs.objs, 1)

	got, err := s.Get(ctxFor("A"), a.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, got.Data, "bytes are not in MongoDB")
	u, err := s.URL(ctxFor("A"), got)
	require.NoError(t, err)
	assert.Equal(t, "https://r2.example/"+a.Key, u)

	_, err = s.Delete(ctxFor("A"), a.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, blobs.objs, "object removed with the record")
}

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
	require.ErrorIs(t, err, ErrDownloadUsed)
	_, err = s.UseDownloadLink(context.Background(), "nope")
	require.ErrorIs(t, err, ErrDownloadUnknown)

	expired, _, err := s.NewDownloadLink(ctx, a)
	require.NoError(t, err)
	_, err = s.downloadLinks().UpdateOne(ctx, bson.D{{Key: "hash", Value: hashToken(expired)}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "expiresAt", Value: a.CreatedAt.Add(-time.Minute)}}}})
	require.NoError(t, err)
	_, err = s.UseDownloadLink(context.Background(), expired)
	require.ErrorIs(t, err, ErrDownloadExpired)

	text, err := s.InlineText(ctx, a)
	require.NoError(t, err)
	assert.Equal(t, "hello", text)
}
