//go:build integration

package mcpserver_test

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
)

// errxStatusHandler maps domain errors to their HTTP status like the hub's
// error handler does, so the tests see 404 rather than 500.
func errxStatusHandler(c fiber.Ctx, err error) error {
	var domainErr *errx.Error
	if errors.As(err, &domainErr) {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}
	return c.Status(http.StatusInternalServerError).SendString("internal error")
}

// registerAttachmentRoutes mounts the attachment routes exactly as
// internal/apps/hub_routes.go wires them: task and project existence are
// checked through the (area-scoped) task and project services.
func registerAttachmentRoutes(app *fiber.App, svc *attachment.Service, tasks task.Service, projects project.Service) {
	taskExists := func(ctx context.Context, taskID string) (bson.ObjectID, error) {
		t, err := tasks.GetByID(ctx, taskID)
		if err != nil {
			return bson.ObjectID{}, err
		}
		return t.ProjectID, nil
	}
	projectExists := func(ctx context.Context, projectID string) error {
		_, err := projects.GetByID(ctx, projectID)
		return err
	}
	h := attachment.NewHandler(svc, taskExists, projectExists)
	h.RegisterRoutes(app)
	h.RegisterPublicRoutes(app)
}

func (f *fixture) http(t *testing.T, method, path string, body []byte, contentType string) int {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := f.app.Test(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode
}

func multipartFile(t *testing.T, name, content string) (body []byte, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = part.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes(), w.FormDataContentType()
}

// A Work-only token must not reach files of a Home project through any
// attachment route, nor ask for an upload link into one: the project
// service is area-scoped and project files rely on that alone.
func TestAttachments_ProjectFilesFollowTheTokenArea(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	homeID, err := bson.ObjectIDFromHex(f.homeProjectID)
	require.NoError(t, err)
	workID, err := bson.ObjectIDFromHex(f.workProjectID)
	require.NoError(t, err)
	homeFile, err := f.attach.AddToProject(f.owner, homeID, "private.md", []byte("# home secrets"))
	require.NoError(t, err)
	workFile, err := f.attach.AddToProject(f.owner, workID, "plan.md", []byte("# work plan"))
	require.NoError(t, err)
	body, ctype := multipartFile(t, "new.md", "# new")

	// Control: the same routes work for the project inside the area.
	assert.Equal(t, 200, f.http(t, "GET", "/projects/"+f.workProjectID+"/attachments", nil, ""))
	assert.Equal(t, 200, f.http(t, "GET", "/attachments/"+workFile.ID.Hex(), nil, ""))
	assert.Equal(t, 200, f.http(t, "GET", "/attachments/"+workFile.ID.Hex()+"/preview", nil, ""))
	assert.Equal(t, 200, f.http(t, "POST", "/projects/"+f.workProjectID+"/attachments", body, ctype))

	// The Home project: every route answers 404, as if it did not exist.
	home := f.homeProjectID
	id := homeFile.ID.Hex()
	routes := []struct{ method, path string }{
		{"GET", "/projects/" + home + "/attachments"},
		{"GET", "/attachments/" + id},
		{"GET", "/attachments/" + id + "/preview"},
		{"DELETE", "/attachments/" + id},
	}
	for _, r := range routes {
		assert.Equal(t, 404, f.http(t, r.method, r.path, nil, ""), "%s %s", r.method, r.path)
	}
	assert.Equal(t, 404, f.http(t, "POST", "/projects/"+home+"/attachments", body, ctype), "upload into a Home project")

	// Nothing leaked or changed: the file is still there, and no upload landed.
	_, err = f.attach.Get(f.owner, id)
	require.NoError(t, err, "the DELETE was refused")
	list, err := f.attach.ListForProject(f.owner, homeID)
	require.NoError(t, err)
	assert.Len(t, list, 1, "the refused upload stored nothing")

	// Task files: a Home task's file is just as private as a project file.
	homeTask, err := f.tasks.GetByKey(f.owner, f.homeKey)
	require.NoError(t, err)
	taskFile, err := f.attach.Add(f.owner, homeTask.ID, "task.md", []byte("# home task"))
	require.NoError(t, err)
	tid := taskFile.ID.Hex()
	assert.Equal(t, 404, f.http(t, "GET", "/tasks/"+homeTask.ID.Hex()+"/attachments", nil, ""))
	assert.Equal(t, 404, f.http(t, "GET", "/attachments/"+tid, nil, ""))
	assert.Equal(t, 404, f.http(t, "GET", "/attachments/"+tid+"/preview", nil, ""))
	assert.Equal(t, 404, f.http(t, "DELETE", "/attachments/"+tid, nil, ""))
	_, err = f.attach.Get(f.owner, tid)
	require.NoError(t, err, "the DELETE of a Home task file was refused")

	// MCP: an upload link for the Home project is refused, for Work it is issued.
	text, isErr := f.call(t, "attachment_upload_url", map[string]any{"project_key": f.homeProjKey})
	assert.True(t, isErr, text)
	assert.Contains(t, text, "project not found")
	text, isErr = f.call(t, "attachment_upload_url", map[string]any{"project_key": f.workProjectKey})
	assert.False(t, isErr, text)
	assert.Contains(t, text, "http://hub.test/uploads/")
}
