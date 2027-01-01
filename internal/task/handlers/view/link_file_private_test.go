package view_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/repofile"
	repofilemocks "iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/handlers/view"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// synced is the copies of the files that x links to, made by the real sync.
func synced(t *testing.T, x *model.Task, contents map[string]string) []*repofile.File {
	t.Helper()
	tasks, files, gh := repofilemocks.NewTasks(t), repofilemocks.NewFiles(t), repofilemocks.NewGitHub(t)
	tasks.EXPECT().FindByID(mock.Anything, x.ID).Return(x, nil)
	files.EXPECT().List(mock.Anything, x.ID).Return(nil, nil)
	files.EXPECT().Keep(mock.Anything, x.ID, model.FileKeys(x.Links)).Return(nil)
	for path, data := range contents {
		gh.EXPECT().ReadAt(mock.Anything, mock.Anything, "acme/app", mock.Anything, path).
			Return(&repofile.Read{SHA: "0123456", Blob: "blob-" + path, Data: []byte(data)}, nil).Once()
	}
	files.EXPECT().Save(mock.Anything, mock.Anything, mock.Anything).Return(nil).Times(len(contents))
	sync := &repofile.Activity{GitHub: gh, Tasks: tasks, Files: files, Log: zap.NewNop(),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil }}
	require.NoError(t, sync.Sync(context.Background(), repofile.Input{TenantID: alice, TaskID: x.ID.Hex()}))
	var out []*repofile.File
	for _, call := range files.Calls {
		if call.Method == "Save" {
			f := call.Arguments.Get(1).(*repofile.File)
			f.ID, f.TenantID = bson.NewObjectID(), alice
			out = append(out, f)
		}
	}
	return out
}

// The addresses that the panel shows give the file safely: a picture that may
// run nothing, a document without scripts, and nothing to another tenant or
// for a link that is gone while its copy is still stored and cached.
func TestLinkedRepoFile_PrivateAddresses(t *testing.T) {
	const at = "https://github.com/acme/app/blob/0123456789abcdef0123456789abcdef01234567/"
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	x := &model.Task{ID: bson.NewObjectID(), TenantID: alice, ProjectID: bson.NewObjectID(), Links: []model.Link{
		{Kind: model.LinkFile, URL: at + "docs/x/gantt.svg"}, {Kind: model.LinkFile, URL: at + "docs/plan.md"},
	}}
	copies := synced(t, x, map[string]string{
		"docs/x/gantt.svg": svg, "docs/plan.md": "# The plan\n\n<script>alert(2)</script> [x](javascript:alert(3))",
	})
	require.Len(t, copies, 2)
	image, doc := copies[0], copies[1]

	store, svc := repofilemocks.NewStored(t), mocks.NewService(t)
	store.EXPECT().List(mock.Anything, x.ID).Return(copies, nil).Once()
	store.EXPECT().Find(mock.Anything, x.ID, image.ID).Return(image, nil).Twice()
	store.EXPECT().Find(mock.Anything, x.ID, doc.ID).Return(doc, nil).Twice()
	store.EXPECT().Bytes(mock.Anything, image.Blob).Return([]byte(svg), nil).Once()
	of := func(user string) any {
		return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == user })
	}
	svc.EXPECT().GetByID(of(alice), x.ID.Hex()).Return(x, nil)
	svc.EXPECT().GetByID(of(bob), x.ID.Hex()).Return(nil, task.ErrTaskNotFound).Twice()
	files := repofile.NewService(store, nil, nil, "")
	app := newApp()
	view.NewLinkHandler(svc, zap.NewNop()).WithFiles(files).RegisterRoutes(app)
	repofile.NewHandler(files, svc.GetByID).RegisterRoutes(app)

	_, panel := ask(t, app, alice, "GET /tasks/"+x.ID.Hex()+"/links", "")
	src := regexp.MustCompile(`<img src="(/tasks/[^"]+)"`).FindStringSubmatch(panel)
	preview := regexp.MustCompile(`hx-get="(/tasks/[^"]+/preview)"`).FindStringSubmatch(panel)
	require.NotNil(t, src, panel)
	require.NotNil(t, preview, panel)

	req := httptest.NewRequest(http.MethodGet, src[1], nil)
	req.Header.Set("X-Test-User", alice)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "image/svg+xml", resp.Header.Get("Content-Type"))
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	csp := resp.Header.Get("Content-Security-Policy")
	assert.Contains(t, csp, "default-src 'none'")
	assert.Contains(t, csp, "sandbox")
	assert.NotContains(t, csp, "script")

	code, html := ask(t, app, alice, "GET "+preview[1], "")
	assert.Equal(t, 200, code)
	assert.Contains(t, html, "<h3>The plan</h3>")
	assert.NotContains(t, html, "<script")
	assert.NotContains(t, html, "javascript:")

	addresses := []string{src[1], preview[1]}
	for _, address := range addresses {
		code, _ = ask(t, app, bob, "GET "+address, "")
		assert.Equal(t, http.StatusNotFound, code, "another tenant: %s", address)
	}
	store.AssertNumberOfCalls(t, "Find", 2) // the refusal came before the copies

	x.Links = nil // both copies are still stored, the bytes of the picture are cached
	for _, address := range addresses {
		code, body := ask(t, app, alice, "GET "+address, "")
		assert.Equal(t, http.StatusNotFound, code, "a removed link: %s", address)
		assert.NotContains(t, body, "The plan")
	}
}
