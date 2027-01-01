package page

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/page/mocks"
	"iamhero.dev/pkg/bytecache"
)

func TestHost_TenReadsShareOneBlobLoad(t *testing.T) {
	app := fiber.New()
	blobs := mocks.NewBlobs(t)
	// one load for each version, however often it is read
	for _, key := range []string{"public/version1", "public/version2"} {
		blobs.EXPECT().Get(mock.Anything, key).Return([]byte(payloadHTML), nil).Once()
	}
	p := &Page{Slug: testSlug, Kind: KindPublic, SHA256: "abc123", StorageKey: "public/version1"}
	src := pagesBySlug(t, p)
	src.EXPECT().Bytes(mock.Anything, p).RunAndReturn((&Service{blobs: blobs, cache: bytecache.New(pageCacheBytes)}).Bytes)
	Mount(app, HostConfig{Host: "iamhero.page", OnlyKind: KindPublic, PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin}, src, zap.NewNop())
	for range 10 {
		res, body := get(t, app, "iamhero.page", "/p/"+testSlug+"?frame=1&sha=abc123", nil)
		require.Equal(t, http.StatusOK, res.StatusCode)
		require.Equal(t, "private, max-age=3600, immutable", res.Header.Get("Cache-Control"))
		require.Equal(t, payloadHTML, body)
	}
	blobs.AssertNumberOfCalls(t, "Get", 1)
	p.SHA256 = "def456"
	p.StorageKey = "public/version2"
	res, _ := get(t, app, "iamhero.page", "/p/"+testSlug+"?frame=1&sha=abc123", nil)
	require.Equal(t, "private, no-cache", res.Header.Get("Cache-Control"))
	blobs.AssertNumberOfCalls(t, "Get", 2)
}
