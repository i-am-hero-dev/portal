package attachment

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

	"iamhero.dev/pkg/errx"
)

func TestProject_AddListCountAndTenantIsolation(t *testing.T) {
	s := newSvc(t)
	proj, task := bson.NewObjectID(), bson.NewObjectID()
	a, err := s.AddToProject(ctxFor("A"), proj, "meeting.md", []byte("# Meeting"))
	require.NoError(t, err)
	assert.Equal(t, proj, a.ProjectID)
	assert.True(t, a.TaskID.IsZero(), "a project file has no task")

	_, err = s.Add(ctxFor("A"), task, "task.md", []byte("# Task"))
	require.NoError(t, err)

	list, err := s.ListForProject(ctxFor("A"), proj)
	require.NoError(t, err)
	require.Len(t, list, 1, "task files are not project files")
	assert.Nil(t, list[0].Data)
	n, err := s.CountForProject(ctxFor("A"), proj)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	other, err := s.ListForProject(ctxFor("B"), proj)
	require.NoError(t, err)
	assert.Empty(t, other, "another tenant sees nothing")
	_, err = s.Get(ctxFor("B"), a.ID.Hex())
	require.ErrorIs(t, err, ErrNotFound)
}

func TestProject_LimitPerProject(t *testing.T) {
	s := newSvc(t)
	proj := bson.NewObjectID()
	for range MaxPerTask {
		_, err := s.AddToProject(ctxFor("A"), proj, "n.txt", []byte("x"))
		require.NoError(t, err)
	}
	_, err := s.AddToProject(ctxFor("A"), proj, "n.txt", []byte("x"))
	require.ErrorIs(t, err, ErrTooMany)
	_, err = s.AddToProject(ctxFor("A"), bson.NewObjectID(), "n.txt", []byte("x"))
	require.NoError(t, err, "the limit is per project")
}

func TestProjectUploadLink_AttachesToProject(t *testing.T) {
	s := newSvc(t)
	proj := bson.NewObjectID()
	token, _, err := s.NewProjectUploadLink(ctxFor("A"), proj)
	require.NoError(t, err)
	a, err := s.AddWithLink(context.Background(), token, "notes.md", []byte("# n"))
	require.NoError(t, err)
	assert.Equal(t, proj, a.ProjectID)
	assert.True(t, a.TaskID.IsZero())
	assert.Equal(t, "A", a.TenantID)
}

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
	NewHandler(svc, taskCheck, projCheck).RegisterRoutes(app)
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
	resp, err := app.Test(req)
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
	require.ErrorIs(t, err, ErrNotFound)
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
