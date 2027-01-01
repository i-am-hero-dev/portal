//go:build integration

package storage_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// Access to the task and the file's record are checked on every request; only
// the bytes come from the cache.
func TestPreviewAndDownload_ReadTheStoreOnceAndStillCheckAccess(t *testing.T) {
	blobs, objects := newBlobs(t)
	s := newSvc(t).WithBlobs(blobs)
	require.NoError(t, s.EnsureDownloadLinkIndexes(context.Background()))
	ctx := ctxFor("tenant-cache")
	a, err := s.Add(ctx, bson.NewObjectID(), "n.txt", []byte("hello"))
	require.NoError(t, err)

	allowed := true
	h := attachment.NewHandler(s, func(context.Context, string) (bson.ObjectID, error) {
		if !allowed {
			return bson.ObjectID{}, errx.NotFound("task not found")
		}
		return bson.ObjectID{}, nil
	}, nil)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	h.RegisterPublicRoutes(app)
	h.RegisterRoutes(app.Group("", func(c fiber.Ctx) error {
		c.SetContext(ctx)
		return c.Next()
	}))
	get := func(path string) (*http.Response, []byte) {
		t.Helper()
		res, reqErr := app.Test(httptest.NewRequest(http.MethodGet, path, http.NoBody), dockertool.RequestLimit)
		require.NoError(t, reqErr)
		body, reqErr := io.ReadAll(res.Body)
		require.NoError(t, reqErr)
		require.NoError(t, res.Body.Close())
		return res, body
	}
	open := func(path string, want int) {
		t.Helper()
		res, body := get(path)
		require.Equal(t, want, res.StatusCode)
		if want == http.StatusOK {
			require.Contains(t, string(body), "hello")
		}
	}

	preview := "/attachments/" + a.ID.Hex() + "/preview"
	for range 10 {
		open(preview, http.StatusOK)
		token, _, linkErr := s.NewDownloadLink(ctx, a)
		require.NoError(t, linkErr)
		open("/downloads/"+token, http.StatusOK)
	}
	require.Equal(t, 1, objects.reads)

	// Whatever the file is, the browser saves it and runs nothing on our origin.
	for name, contentType := range map[string]string{"deck.html": "application/octet-stream", "brief.md": "text/markdown; charset=utf-8"} {
		content := []byte("<html><script>alert(1)</script></html>")
		file, addErr := s.Add(ctx, bson.NewObjectID(), name, content)
		require.NoError(t, addErr)
		token, _, linkErr := s.NewDownloadLink(ctx, file)
		require.NoError(t, linkErr)
		res, body := get("/downloads/" + token)
		require.Equal(t, http.StatusOK, res.StatusCode)
		require.Equal(t, content, body)
		require.Equal(t, contentType, res.Header.Get("Content-Type"))
		require.Equal(t, `attachment; filename="`+name+`"`, res.Header.Get("Content-Disposition"))
		require.Equal(t, "nosniff", res.Header.Get("X-Content-Type-Options"))
		require.Contains(t, res.Header.Get("Content-Security-Policy"), "sandbox")
		require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
		open("/downloads/"+token, http.StatusGone)
	}
	open("/downloads/not-a-token", http.StatusNotFound)
	reads := objects.reads

	list := "/tasks/" + a.TaskID.Hex() + "/attachments"
	res, body := get(list)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Contains(t, string(body), "n.txt")
	allowed = false
	open(list, http.StatusNotFound)
	open(preview, http.StatusNotFound)
	allowed = true
	_, err = s.Delete(ctx, a.ID.Hex())
	require.NoError(t, err)
	open(preview, http.StatusNotFound)
	require.Equal(t, reads, objects.reads)
}
