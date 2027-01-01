package view_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task/handlers/view"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// A linked repo file shows on the task page from the stored copy: the panel has
// nothing to ask GitHub with.
func TestLinkedRepoFile_ShowsFromTheStoredCopy(t *testing.T) {
	const at = "https://github.com/acme/app/blob/0123456789abcdef0123456789abcdef01234567/"
	x := &model.Task{ID: bson.NewObjectID()}
	for _, path := range []string{"docs/x/gantt.svg", "docs/plan.md", "gone.png"} {
		x.Links = append(x.Links, model.Link{Kind: model.LinkFile, URL: at + path})
	}
	keys := model.FileKeys(x.Links)
	require.Len(t, keys, 3)
	svc, files := mocks.NewService(t), viewmocks.NewRepoFiles(t)
	svc.EXPECT().GetByID(mock.Anything, x.ID.Hex()).Return(x, nil)
	app := newApp()
	view.NewLinkHandler(svc, zap.NewNop()).WithFiles(files).RegisterRoutes(app)
	panel := func() string {
		code, body := ask(t, app, alice, "GET /tasks/"+x.ID.Hex()+"/links", "")
		require.Equal(t, 200, code)
		return body
	}

	files.EXPECT().OfTask(mock.Anything, x).Return(nil, nil).Once()
	assert.Equal(t, 3, strings.Count(panel(), "being read from GitHub"))

	files.EXPECT().OfTask(mock.Anything, x).Return(map[string]*repofile.File{
		keys[0]: {ID: bson.NewObjectID(), TaskID: x.ID, Kind: repofile.KindImage, ContentType: "image/svg+xml", Path: "docs/x/gantt.svg"},
		keys[1]: {ID: bson.NewObjectID(), TaskID: x.ID, Kind: repofile.KindMarkdown, Path: "docs/plan.md"},
		keys[2]: {Problem: "the repo has no such file at this commit"},
	}, nil).Once()
	body := panel()
	id := x.ID.Hex()
	assert.Regexp(t, regexp.MustCompile(`<img src="/tasks/`+id+`/repo-files/[0-9a-f]{24}"`), body)
	assert.NotContains(t, body, "<svg", "never inline")
	assert.Regexp(t, regexp.MustCompile(`hx-get="/tasks/[^"]+/preview"`), body)
	assert.Contains(t, body, "the repo has no such file at this commit")

	files.EXPECT().OfTask(mock.Anything, x).Return(map[string]*repofile.File{
		keys[2]: {NotStarted: true, Problem: "the read did not start. Add the link again to retry"},
	}, nil).Once()
	assert.Contains(t, panel(), "the read did not start")
}
