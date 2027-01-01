//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// newTestApp mounts the handler with a project check that only knows
// okProject, like a token limited to some areas.
func newTestApp(t *testing.T, okProject bson.ObjectID) *fiber.App {
	t.Helper()
	svc := newSvc(t)
	taskCheck := func(context.Context, string) (bson.ObjectID, error) { return okProject, nil }
	projCheck := func(_ context.Context, id string) error {
		if id != okProject.Hex() {
			return errx.NotFound("project not found")
		}
		return nil
	}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(ctxFor("A"))
		return c.Next()
	})
	attachment.NewHandler(svc, taskCheck, projCheck).RegisterRoutes(app)
	return app
}

func multipartFile(t *testing.T, name, content string) (out *bytes.Buffer, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = fw.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return &buf, w.FormDataContentType()
}

func do(t *testing.T, app *fiber.App, method, url string, body *bytes.Buffer, ct string) (status int, text string) {
	t.Helper()
	var req *http.Request
	if body != nil {
		req = httptest.NewRequest(method, url, body)
		req.Header.Set("Content-Type", ct)
	} else {
		req = httptest.NewRequest(method, url, nil)
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var out bytes.Buffer
	_, err = out.ReadFrom(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, out.String()
}

func TestProjectRoutes_UploadServePreviewDeleteAndDenial(t *testing.T) {
	proj, hidden := bson.NewObjectID(), bson.NewObjectID()
	app := newTestApp(t, proj)

	body, ct := multipartFile(t, "<img src=x onerror=alert(1)>.md", "# Hello")
	code, html := do(t, app, "POST", "/projects/"+proj.Hex()+"/attachments", body, ct)
	require.Equal(t, 200, code)
	assert.Contains(t, html, "Project files")
	assert.NotContains(t, html, "<img src=x", "agent-written file names are escaped")
	assert.Contains(t, html, `data-attach-url="/projects/`+proj.Hex()+`/attachments"`)

	list, err := newSvc(t).ListForProject(ctxFor("A"), proj)
	require.NoError(t, err)
	require.Len(t, list, 1)
	id := list[0].ID.Hex()

	code, _ = do(t, app, "GET", "/attachments/"+id+"/preview", nil, "")
	assert.Equal(t, 200, code)
	code, _ = do(t, app, "GET", "/attachments/"+id, nil, "")
	assert.Equal(t, 200, code)

	// A project the caller cannot see: panel, upload, and a file already stored there.
	code, _ = do(t, app, "GET", "/projects/"+hidden.Hex()+"/attachments", nil, "")
	assert.Equal(t, 404, code)
	body, ct = multipartFile(t, "x.md", "x")
	code, _ = do(t, app, "POST", "/projects/"+hidden.Hex()+"/attachments", body, ct)
	assert.Equal(t, 404, code)
	hiddenFile, err := newSvc(t).AddToProject(ctxFor("A"), hidden, "secret.md", []byte("secret"))
	require.NoError(t, err)
	for _, u := range []string{"/attachments/" + hiddenFile.ID.Hex(), "/attachments/" + hiddenFile.ID.Hex() + "/preview"} {
		code, _ = do(t, app, "GET", u, nil, "")
		assert.Equal(t, 404, code, u)
	}
	code, _ = do(t, app, "DELETE", "/attachments/"+hiddenFile.ID.Hex(), nil, "")
	assert.Equal(t, 404, code)
	_, err = newSvc(t).Get(ctxFor("A"), hiddenFile.ID.Hex())
	require.NoError(t, err, "denied delete leaves the file")

	code, html = do(t, app, "DELETE", "/attachments/"+id, nil, "")
	assert.Equal(t, 200, code)
	assert.Contains(t, html, "Project files")
	_, err = newSvc(t).Get(ctxFor("A"), id)
	require.ErrorIs(t, err, attachment.ErrNotFound)
}

func TestTaskPanel_ShowsProjectFilesLine(t *testing.T) {
	proj := bson.NewObjectID()
	app := newTestApp(t, proj)
	_, err := newSvc(t).AddToProject(ctxFor("A"), proj, "m.md", []byte("m"))
	require.NoError(t, err)
	code, html := do(t, app, "GET", "/tasks/"+bson.NewObjectID().Hex()+"/attachments", nil, "")
	require.Equal(t, 200, code)
	assert.Contains(t, html, "project files: 1")
	assert.Contains(t, html, `href="/projects/`+proj.Hex()+`"`)
}
