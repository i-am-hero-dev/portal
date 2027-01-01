package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/handlers"
	"iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

type folderList struct {
	stuckList
	row model.SessionRow
	old bool // not in the list any more
}

func (l *folderList) ListSessions(context.Context) ([]model.SessionRow, error) {
	if l.old {
		return nil, nil
	}
	return []model.SessionRow{l.row}, nil
}

func (l *folderList) SessionsWithProjects(context.Context, []string) ([]model.SessionRow, error) {
	return []model.SessionRow{l.row}, nil
}

func (l *folderList) GetSession(context.Context, string) (*model.SessionRow, error) {
	return &l.row, nil
}

type oneProject struct{ id bson.ObjectID }

func (p oneProject) List(context.Context) ([]*projectmodel.Project, error) {
	return []*projectmodel.Project{{ID: p.id, Key: "DEMO", Name: "Demo <b>"}}, nil
}

type addedFolders struct{ got []string }

func (a *addedFolders) AddDirectory(_ context.Context, pid, dir string) (*model.Route, int, error) {
	a.got = append(a.got, pid+" "+dir)
	return &model.Route{Pattern: dir, ProjectKey: "DEMO"}, 0, nil
}

func TestSessionFolder_AddedByTheOwnerOnly(t *testing.T) {
	id := bson.NewObjectID()
	list := &folderList{row: model.SessionRow{State: model.LivenessActive, ProjectsKnown: true,
		Session: model.Session{SessionID: "s-1", Cwd: "/tmp/tree", RepoRoot: "/work/demo", LastEventAt: utc.Now()}}}
	added := &addedFolders{}
	byToken := false
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	app.Use(func(c fiber.Ctx) error {
		if byToken {
			c.SetContext(tokenhandlers.WithToken(c.Context(), &tokenmodel.Token{}))
		}
		return c.Next()
	})
	handlers.NewAllSessions(list, boardOf(list), stuckMsgs{}).WithFolders(oneProject{id}, added).RegisterRoutes(app)
	do := func(method, path, project string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(url.Values{"project": {project}, "dir": {"/etc"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		res, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return res.StatusCode, string(b)
	}

	_, page := do(http.MethodGet, "/sessions", "")
	assert.Contains(t, page, "no project</span>")
	assert.NotContains(t, page, "Sessions in /work/demo", "the form comes with the details")
	_, sheets, _ := strings.Cut(page, `id="sessions-list"`)
	for _, sheet := range []string{"help-sessions", "help-no-tab", "help-no-folder"} {
		assert.Contains(t, sheets, `id="`+sheet+`"`)
	}
	_, page = do(http.MethodGet, "/sessions/s-1/detail", "")
	assert.Contains(t, page, "no project</span>")
	assert.Contains(t, page, "Sessions in /work/demo and below, now and later")
	assert.Contains(t, page, "DEMO · Demo &lt;b&gt;")

	code, _ := do(http.MethodPost, "/sessions/s-1/project", "")
	assert.Equal(t, http.StatusUnprocessableEntity, code)
	byToken = true
	code, _ = do(http.MethodPost, "/sessions/s-1/project", id.Hex())
	assert.Equal(t, http.StatusForbidden, code, "an agent cannot let itself into a project")
	assert.Empty(t, added.got)
	byToken = false
	code, page = do(http.MethodPost, "/sessions/s-1/project", id.Hex())
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, []string{id.Hex() + " /work/demo"}, added.got, "the stored folder, not one from the form")
	assert.Contains(t, page, "Sessions in /work/demo and below now count as DEMO.")

	list.old = true
	code, _ = do(http.MethodPost, "/sessions/s-1/project", id.Hex())
	assert.Equal(t, http.StatusOK, code, "a page left open for a week still answers")
	list.old = false

	list.row.RepoRoot, list.row.Cwd = "", "/tmp"
	_, page = do(http.MethodGet, "/sessions/s-1/detail", "")
	assert.Contains(t, page, "too wide to add to a project")
	assert.NotContains(t, page, "sproj-btn-", "no form that can only fail")

	assert.NotContains(t, page, "this session has not reported its folder")

	list.row.Cwd, list.row.Machine = "", "laptop"
	for _, state := range []model.LivenessState{model.LivenessActive, model.LivenessIdle} {
		list.row.State = state
		_, page = do(http.MethodGet, "/sessions/s-1/detail", "")
		assert.Contains(t, page, "this session has not reported its folder", state)
		assert.Contains(t, page, `data-dialog-open="help-no-folder"`, state)
		assert.NotContains(t, page, "No project lists this session", "the reason in the chip is the true one")
		assert.NotContains(t, page, "sproj-btn-")
	}
	list.row.Machine = ""
	_, page = do(http.MethodGet, "/sessions/s-1/detail", "")
	assert.Contains(t, page, "this session has reported neither its folder nor its computer")
	list.row.Machine = "laptop"

	list.row.Projects = []model.ProjectRef{{ID: id, Key: "DEMO"}}
	_, page = do(http.MethodGet, "/sessions/s-1/detail", "")
	assert.Contains(t, page, `href="/projects/`+id.Hex())
	assert.NotContains(t, page, "sproj-btn-")
}
