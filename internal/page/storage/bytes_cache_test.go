//go:build integration

package storage_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/page"
	"iamhero.dev/internal/page/mocks"
)

// The bytes stay cached while the address is looked up on every request, so a
// page that is switched off or unpublished is refused at once.
func TestHost_CachedPageIsReadOnceAndRefusedOnceUnpublished(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	real, reads := s.blobs, 0
	blobs := mocks.NewBlobs(t)
	blobs.EXPECT().Put(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(real.Put)
	blobs.EXPECT().Delete(mock.Anything, mock.Anything).RunAndReturn(real.Delete)
	blobs.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, key string) ([]byte, error) {
		reads++
		return real.Get(ctx, key)
	})
	s.use(blobs)
	app := fiber.New()
	page.Mount(app, page.HostConfig{Host: "iamhero.page", OnlyKind: page.KindPublic, PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin}, s.Service, zap.NewNop())
	tid := uniqueTenant()
	p := publishPublic(t, s, tid, "Demo", payloadHTML)
	// A visitor's tab gets the wrapper, its frame the page itself.
	tab := map[string]string{"Sec-Fetch-Dest": "document"}
	frame := map[string]string{"Sec-Fetch-Dest": "iframe"}
	open := func(want int) {
		t.Helper()
		res, _ := get(t, app, "iamhero.page", "/p/"+p.Slug, tab)
		require.Equal(t, want, res.StatusCode)
		res, body := get(t, app, "iamhero.page", strings.TrimPrefix(page.FrameURL(testPagesOrigin, p), testPagesOrigin), frame)
		require.Equal(t, want, res.StatusCode)
		if want == http.StatusOK {
			require.Equal(t, payloadHTML, body)
			return
		}
		require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
		res, _ = get(t, app, "iamhero.page", "/p/"+p.Slug, map[string]string{"If-None-Match": `"` + p.SHA256 + `"`})
		require.Equal(t, want, res.StatusCode, "a browser that has the page is refused too")
	}

	for range 10 {
		open(http.StatusOK)
	}
	require.Equal(t, 1, reads)

	_, err := s.DisablePage(context.Background(), p.Slug, "reported")
	require.NoError(t, err)
	open(http.StatusNotFound)
	require.NoError(t, s.EnablePage(context.Background(), p.Slug))
	open(http.StatusOK)
	require.Equal(t, 1, reads, "the bytes were cached all the time")

	_, err = s.Delete(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	open(http.StatusNotFound)
	require.Equal(t, 1, reads)
}
