package repofile_test

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// A download link needs no session, and stops with the file.
func TestDownloadLink(t *testing.T) {
	stored, tasks := mocks.NewStored(t), mocks.NewTasks(t)
	keys, err := crypto.NewKeyring("k1", []byte(strings.Repeat("k", 32)), nil)
	require.NoError(t, err)
	id := bson.NewObjectID()
	tk := &model.Task{ID: id, Links: []model.Link{{Kind: model.LinkFile, URL: "https://github.com/acme/app/blob/0123456/docs/a.svg"}}}
	f := &repofile.File{ID: bson.NewObjectID(), TenantID: "alice", TaskID: id, Link: model.FileKeys(tk.Links)[0],
		Blob: "b1", Path: "docs/a.svg", Kind: repofile.KindImage, ContentType: "image/svg+xml", Size: 4}
	asAlice := mock.MatchedBy(func(ctx context.Context) bool { return tenant.MustGet(ctx) == "alice" })
	tasks.EXPECT().FindByID(asAlice, id).Return(tk, nil)
	stored.EXPECT().Find(asAlice, id, f.ID).Return(f, nil)
	stored.EXPECT().Bytes(asAlice, "b1").Return([]byte("<svg"), nil).Once()
	svc := repofile.NewService(stored, tasks, keys, "")
	link, err := svc.DownloadURL(f)
	require.NoError(t, err)

	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
	repofile.NewHandler(svc, nil).RegisterPublicRoutes(app)
	get := func(url string) (int, string, string) {
		resp, err := app.Test(httptest.NewRequestWithContext(context.Background(), "GET", url, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(body), resp.Header.Get("Content-Disposition")
	}
	code, body, disp := get(link)
	assert.Equal(t, 200, code)
	assert.Equal(t, "<svg", body)
	assert.Equal(t, `attachment; filename="a.svg"`, disp)
	code, _, _ = get(link[:len(link)-6] + "AAAAAA")
	assert.Equal(t, 403, code)
	tk.Links = nil // the copy is still stored
	code, _, _ = get(link)
	assert.Equal(t, 404, code, "the link was removed from the task")
}
