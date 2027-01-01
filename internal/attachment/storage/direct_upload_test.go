//go:build integration

package storage_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/dockertool"
)

func TestDirectUpload_RequestsDoNotPutAndWorkerPublishes(t *testing.T) {
	store, blobs := newDirectStore(t)
	mockJobs, jobs := newDirectJobs(t)
	s := newSvc(t).WithBlobs(store).WithDirectUploads(mockJobs)
	owner := ctxFor("direct-tenant")
	token, _, err := s.NewUploadLink(owner, bson.NewObjectID())
	require.NoError(t, err)
	data := []byte("direct file")
	prep, err := s.PrepareDirect(context.Background(), token, "note.txt", len(data))
	require.NoError(t, err)
	require.Contains(t, prep.URL, "staged/attachments/")
	require.Zero(t, blobs.puts)
	_, err = s.AddWithLink(context.Background(), token, "note.txt", data)
	require.ErrorIs(t, err, attachment.ErrLinkInvalid)

	// The uploader PUTs directly to object storage. Only the worker may
	// promote the bytes to a permanent, checked attachment.
	blobs.data[blobs.key] = data
	pending, err := s.DirectStatus(context.Background(), token, true)
	require.NoError(t, err)
	require.Equal(t, "pending", pending.State)
	require.True(t, jobs.signal)
	require.Zero(t, blobs.puts)
	require.NoError(t, verifyDirect(t, s, jobs.in))
	require.NoError(t, verifyDirect(t, s, jobs.in))
	require.Equal(t, 1, blobs.puts)

	done, err := s.DirectStatus(context.Background(), token, false)
	require.NoError(t, err)
	require.Equal(t, "ready", done.State)
	require.NotNil(t, done.File)
	require.Equal(t, "note.txt", done.File.Name)
	file, err := s.Get(owner, done.File.ID)
	require.NoError(t, err)
	require.NotEqual(t, blobs.key, file.Key)
}

// directCall sends one request of the documented steps and decodes its answer. No request
// writes to the store: only the worker does, so nobody waits for a slow store.
func directCall(t *testing.T, app *fiber.App, blobs *storedObjects, method, path, body string, want int) map[string]any {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	puts := blobs.puts
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.Equal(t, puts, blobs.puts, "a request wrote to the store")
	out := map[string]any{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.NoError(t, resp.Body.Close())
	require.Equal(t, want, resp.StatusCode)
	return out
}

func TestDirectUpload_OverHTTP(t *testing.T) {
	big := strings.Repeat("x", attachment.MaxSize+1)
	cases := map[string]struct {
		name, sent string
		announced  int
		reason     string
	}{
		"good file":          {name: "note.txt", sent: "direct file", announced: 11},
		"wrong type":         {name: "drawing.svg", sent: "<svg/>", announced: 6, reason: "attach images"},
		"other type inside":  {name: "shot.png", sent: "not a png", announced: 9, reason: "attach images"},
		"larger than agreed": {name: "note.txt", sent: big, announced: 11, reason: "5 MB or smaller"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			store, blobs := newDirectStore(t)
			mockJobs, jobs := newDirectJobs(t)
			s := newSvc(t).WithBlobs(store).WithDirectUploads(mockJobs)
			app := fiber.New()
			attachment.NewHandler(s, nil, nil).RegisterPublicRoutes(app)
			token, _, err := s.NewUploadLink(ctxFor("direct-http"), bson.NewObjectID())
			require.NoError(t, err)
			base := "/uploads/" + token

			prep := directCall(t, app, blobs, http.MethodPost, base+"/prepare", fmt.Sprintf(`{"name":%q,"size":%d}`, tc.name, tc.announced), http.StatusOK)
			require.Contains(t, prep["put_url"], "staged/attachments/")
			blobs.data[blobs.key] = []byte(tc.sent) // the PUT to the store
			directCall(t, app, blobs, http.MethodPost, base+"/complete", "", http.StatusAccepted)
			require.Zero(t, blobs.puts)

			require.NoError(t, verifyDirect(t, s, jobs.in))
			got := directCall(t, app, blobs, http.MethodGet, base+"/status", "", http.StatusOK)
			if tc.reason == "" {
				require.Equal(t, "ready", got["state"])
				return
			}
			require.Equal(t, "failed", got["state"])
			require.Contains(t, got["error"], tc.reason)
			require.Zero(t, blobs.puts, "a refused file is never stored for good")
		})
	}
}
