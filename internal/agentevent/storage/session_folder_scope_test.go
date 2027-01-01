//go:build integration

package storage_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/handlers"
	handlermocks "iamhero.dev/internal/agentevent/handlers/mocks"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	projectmodel "iamhero.dev/internal/project/model"
	projectstorage "iamhero.dev/internal/project/storage"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// storedProjects reads projects the way the project service does.
type storedProjects struct {
	*projectstorage.MongoStorage
}

func (p storedProjects) GetByID(ctx context.Context, id string) (*projectmodel.Project, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	return p.FindByID(ctx, oid)
}

// The form can name any project: only one of the caller's account and areas gets the folder.
func TestSessionFolder_OnlyIntoAnOwnProject(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	ses := dockermongo.SharedSession(t, "test_session_folder")
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	projects := storedProjects{projectstorage.NewMongoStorage(ses, zap.NewNop())}
	tasks := eventmocks.NewTaskResolver(t)
	tasks.EXPECT().GetByKey(mock.Anything, mock.Anything).Return(nil, errx.NotFound("no task")).Maybe()
	routes, err := service.NewRouteService(service.RouteConfig{
		Storage: store, Sessions: store, Projects: projects, Tasks: tasks, Logger: zap.NewNop(),
	})
	require.NoError(t, err)

	alice := tenant.Set(context.Background(), "alice")
	insert := func(tenantID, key, area string, deleted bool) string {
		p := projectmodel.Project{ID: bson.NewObjectID(), TenantID: tenantID, Key: key, Name: key, Area: area}
		if deleted {
			now := utc.Now()
			p.DeletedAt = &now
		}
		_, insertErr := ses.Collection("projects").InsertOne(context.Background(), p)
		require.NoError(t, insertErr)
		return p.ID.Hex()
	}
	own, foreign := insert("alice", "DEMO", "Work", false), insert("bob", "FILM", "Work", false)
	home, gone := insert("alice", "HOME", "Home", false), insert("alice", "GONE", "Work", true)

	row := model.SessionRow{State: model.LivenessActive, ProjectsKnown: true,
		Session: model.Session{SessionID: "s-1", Cwd: "/work/demo", LastEventAt: utc.Now()}}
	list := eventmocks.NewSessionList(t)
	list.EXPECT().ListSessions(mock.Anything).Return([]model.SessionRow{row}, nil).Maybe()
	list.EXPECT().GetSession(mock.Anything, "s-1").Return(&row, nil)
	msgs := handlermocks.NewSessionMessenger(t)
	msgs.EXPECT().SessionHistories(mock.Anything, []string{"s-1"}, 5).Return(nil, nil)
	lister := handlermocks.NewProjectLister(t)
	lister.EXPECT().List(mock.Anything).Return([]*projectmodel.Project{{ID: bson.NewObjectID(), Key: "DEMO", Name: "Demo <b>"}}, nil)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(areascope.With(alice, &areascope.Scope{Areas: []string{"Work"}}))
		return c.Next()
	})
	handlers.NewAllSessions(list, &service.SessionBoard{List: list}, msgs).WithFolders(lister, routes).RegisterRoutes(app)
	post := func(project string) int {
		req := httptest.NewRequest(http.MethodPost, "/sessions/s-1/project", strings.NewReader(url.Values{"project": {project}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		res, testErr := app.Test(req, fiber.TestConfig{Timeout: 0})
		require.NoError(t, testErr)
		require.NoError(t, res.Body.Close())
		return res.StatusCode
	}
	stored := func() int64 {
		n, countErr := ses.Collection("agent_routes").CountDocuments(context.Background(), bson.D{})
		require.NoError(t, countErr)
		return n
	}

	assert.Equal(t, http.StatusNotFound, post(foreign), "another account's project")
	assert.Equal(t, http.StatusNotFound, post(home), "a project outside the caller's areas")
	assert.Equal(t, http.StatusNotFound, post(gone), "a deleted project")
	assert.Zero(t, stored(), "a refused project gets no rule")
	assert.Equal(t, http.StatusOK, post(own))
	assert.EqualValues(t, 1, stored())
}
