package repofile_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

func served(t *testing.T, copies repofile.Copies, seen *model.Task, target string) (*http.Response, string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	repofile.NewHandler(copies, func(context.Context, string) (*model.Task, error) {
		if seen == nil { // another tenant's task, or none
			return nil, task.ErrTaskNotFound
		}
		return seen, nil
	}).RegisterRoutes(app)
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, target, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp, string(body)
}

// A picture from a repo opens on our own origin, so it is served with a policy
// that lets no script of it run; a document is shown rendered.
func TestHandler_ServesTheStoredCopy(t *testing.T) {
	x := &model.Task{ID: bson.NewObjectID()}
	copies := mocks.NewCopies(t)
	svg := &repofile.File{Path: "docs/x/gantt.svg", Kind: repofile.KindImage, ContentType: "image/svg+xml"}
	copies.EXPECT().Get(mock.Anything, x, "f1").Return(svg, nil)
	copies.EXPECT().Bytes(mock.Anything, svg).Return([]byte("<svg/>"), nil)
	copies.EXPECT().Get(mock.Anything, x, "f2").Return(&repofile.File{Path: "docs/plan.md", Kind: repofile.KindMarkdown, HTML: "<h3>The plan</h3>"}, nil)

	resp, body := served(t, copies, x, "/tasks/"+x.ID.Hex()+"/repo-files/f1")
	assert.Equal(t, "<svg/>", body)
	assert.Equal(t, "image/svg+xml", resp.Header.Get("Content-Type"))
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	csp := resp.Header.Get("Content-Security-Policy")
	assert.Contains(t, csp, "default-src 'none'")
	assert.Contains(t, csp, "sandbox")
	assert.NotContains(t, csp, "script")

	_, body = served(t, copies, x, "/tasks/"+x.ID.Hex()+"/repo-files/f2/preview")
	assert.Contains(t, body, "<h3>The plan</h3>")

	resp, _ = served(t, copies, nil, "/tasks/"+x.ID.Hex()+"/repo-files/f1")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "another tenant")
}

// A link that was removed shows nothing, though its copy is still stored.
func TestService_Get_OnlyLinkedFiles(t *testing.T) {
	const url = "https://github.com/acme/app/blob/0123456789abcdef0123456789abcdef01234567/a.svg"
	linked := &model.Task{ID: bson.NewObjectID(), Links: []model.Link{{Kind: model.LinkFile, URL: url}}}
	keys := model.FileKeys(linked.Links)
	require.Len(t, keys, 1)
	stored := &repofile.File{ID: bson.NewObjectID(), Link: keys[0]}
	listing := mocks.NewStored(t)
	listing.EXPECT().Find(mock.Anything, linked.ID, stored.ID).Return(stored, nil)
	svc := repofile.NewService(listing, nil, nil, "")

	got, err := svc.Get(context.Background(), linked, stored.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, stored, got)
	_, err = svc.Get(context.Background(), &model.Task{ID: linked.ID}, stored.ID.Hex())
	require.ErrorIs(t, err, repofile.ErrNotFound)
}
