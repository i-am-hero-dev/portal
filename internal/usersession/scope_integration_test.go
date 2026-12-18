//go:build integration

package usersession_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	fiberredis "github.com/gofiber/storage/redis/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/audit"
	auditstorage "iamhero.dev/internal/audit/storage"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/project"
	projecthandlers "iamhero.dev/internal/project/handlers/view"
	projectsvc "iamhero.dev/internal/project/service"
	projectstorage "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	taskapi "iamhero.dev/internal/task/handlers/api"
	taskview "iamhero.dev/internal/task/handlers/view"
	tasksvc "iamhero.dev/internal/task/service"
	taskstorage "iamhero.dev/internal/task/storage"
	thoughtsvc "iamhero.dev/internal/thought/service"
	thoughtstorage "iamhero.dev/internal/thought/storage"
	"iamhero.dev/internal/usersession"
	sessionstore "iamhero.dev/internal/usersession/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

type noLimit struct{}

func (noLimit) CheckProjectLimit(context.Context) error { return nil }

type chain struct {
	app                         *fiber.App
	sessions                    *usersession.Service
	workProject, homeProject    string
	workTask, homeTask, homeKey string
	cookie                      *http.Cookie // session cookie issued by the last cookie-less call
}

// newChain builds the hub's real order (session middleware on Redis,
// TenantInjection, usersession.Guard) in front of the real project, task,
// attachment and inbox routes, on a real Mongo, with one Work and one Home
// project (a task each) and a private inbox note.
func newChain(t *testing.T) *chain {
	t.Helper()
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_session_scope")
	require.NoError(t, ses.Connect(context.Background()))
	log, pub := zap.NewNop(), event.NewNoopPublisher(zap.NewNop())
	ctx := context.Background()

	taskStore := taskstorage.NewMongoStorage(ses, log)
	require.NoError(t, taskStore.EnsureIndexes(ctx))
	projStore := projectstorage.NewMongoStorage(ses, log)
	require.NoError(t, projStore.EnsureIndexes(ctx))
	projects, err := projectsvc.New(projectsvc.Config{Storage: projStore, TaskStorage: taskStore, Logger: log, Publisher: pub, BillingChecker: noLimit{}})
	require.NoError(t, err)
	tasks, err := tasksvc.New(tasksvc.Config{Storage: taskStore, ProjectStorage: projStore, Publisher: pub, AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log})
	require.NoError(t, err)
	thoughts, err := thoughtsvc.New(thoughtsvc.Config{Storage: thoughtstorage.NewMongoStorage(ses, log), Publisher: pub, Logger: log})
	require.NoError(t, err)
	in, err := inbox.New(thoughts, tasks, log)
	require.NoError(t, err)
	attach := attachment.New(ses)
	require.NoError(t, attach.EnsureIndexes(ctx))

	owner := actor.Set(tenant.Set(ctx, "u1"), actor.Actor{ID: "u1", Type: actor.TypeUser})
	work, err := projects.Create(owner, &project.CreateInput{Name: "Work", Area: "Work"})
	require.NoError(t, err)
	home, err := projects.Create(owner, &project.CreateInput{Name: "Home", Area: "Home"})
	require.NoError(t, err)
	wt, err := tasks.Create(owner, &task.CreateInput{ProjectID: work.ID.Hex(), Title: "work task"})
	require.NoError(t, err)
	ht, err := tasks.Create(owner, &task.CreateInput{ProjectID: home.ID.Hex(), Title: "home task"})
	require.NoError(t, err)
	_, err = in.Capture(owner, "private home note", "web")
	require.NoError(t, err)

	store := sessionstore.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(ctx))
	sessions := usersession.New(store, audit.NewNoOpService(), log)

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	sessionHandler, _ := session.NewWithStore(session.Config{Storage: fiberredis.New(fiberredis.Config{URL: "redis://" + mr.Addr()})})

	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		if errx.IsDomainError(err) {
			return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
		}
		return c.Status(http.StatusInternalServerError).SendString(err.Error())
	}})
	app.Use(sessionHandler)
	app.Use(authmw.TenantInjection(nil, zap.NewNop()))
	app.Use(usersession.Guard(sessions, projects, rdb, log))
	app.Get("/login-as", func(c fiber.Ctx) error {
		in := usersession.BeginInput{UserID: "u1", Method: "device"}
		if c.Query("scoped") == "1" {
			in.Areas = []string{"Work"}
		}
		return sessions.Begin(c, in)
	})
	protected := app.Group("", authmw.RequireAuth())
	projecthandlers.New(projects, log).RegisterRoutes(protected)
	taskview.New(tasks, projects, log).RegisterRoutes(protected)
	taskapi.New(tasks, log).RegisterRoutes(protected)
	inbox.NewHandler(in).RegisterRoutes(protected)
	attachment.NewHandler(attach,
		func(ctx context.Context, id string) (bson.ObjectID, error) {
			tk, err := tasks.GetByID(ctx, id)
			if err != nil {
				return bson.ObjectID{}, err
			}
			return tk.ProjectID, nil
		},
		func(ctx context.Context, id string) error { _, err := projects.GetByID(ctx, id); return err },
	).RegisterRoutes(protected)
	return &chain{app: app, sessions: sessions, workProject: work.ID.Hex(), homeProject: home.ID.Hex(), workTask: wt.ID.Hex(), homeTask: ht.ID.Hex(), homeKey: ht.Key}
}

func (c *chain) do(t *testing.T, path string, cookie *http.Cookie) (code int, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Accept", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := c.app.Test(req)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	if cookie == nil {
		for _, ck := range resp.Cookies() {
			if ck.Name == "session_id" {
				c.cookie = ck
			}
		}
	}
	return resp.StatusCode, string(raw)
}

func (c *chain) login(t *testing.T, scoped bool) *http.Cookie {
	t.Helper()
	c.cookie = nil
	path := "/login-as"
	if scoped {
		path += "?scoped=1"
	}
	code, _ := c.do(t, path, nil)
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, c.cookie)
	return c.cookie
}

// A session approved for Work only gets the same walls as a Work-only API
// token, through the real middleware chain.
func TestScopedSession_CannotReachHomeData(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	c := newChain(t)
	work := c.login(t, true)

	for _, p := range []string{
		"/projects/" + c.homeProject,                  // Home project page
		"/api/v1/tasks/" + c.homeTask,                 // Home task (API)
		"/tasks/" + c.homeTask,                        // Home task page
		"/tasks/" + c.homeTask + "/attachments",       // Home task's attachments
		"/projects/" + c.homeProject + "/attachments", // Home project's files
	} {
		code, _ := c.do(t, p, work)
		require.Equal(t, http.StatusNotFound, code, p)
	}

	code, body := c.do(t, "/api/v1/tasks?projectID="+c.workProject, work)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "work task")
	code, body = c.do(t, "/api/v1/tasks?projectID="+c.homeProject, work)
	require.Equal(t, http.StatusOK, code, body)
	require.JSONEq(t, `{"data":[]}`, body, "the Home task list is empty for a Work-only session")

	code, _ = c.do(t, "/api/v1/inbox", work)
	require.Equal(t, http.StatusForbidden, code, "the inbox is add-only for a limited session")

	// Control: the same routes work for what is inside Work.
	for _, p := range []string{"/projects/" + c.workProject, "/api/v1/tasks/" + c.workTask, "/tasks/" + c.workTask + "/attachments"} {
		code, _ = c.do(t, p, work)
		require.Equal(t, http.StatusOK, code, p)
	}

	// And an unlimited session sees Home and the inbox.
	full := c.login(t, false)
	for _, p := range []string{"/projects/" + c.homeProject, "/api/v1/tasks/" + c.homeTask, "/api/v1/inbox"} {
		code, _ = c.do(t, p, full)
		require.Equal(t, http.StatusOK, code, p)
	}
}

// Revoking the session row ends the session on its very next request; a
// session with no row (created before this feature) keeps working.
func TestRevokedSessionRowIsSignedOut(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	c := newChain(t)
	cookie := c.login(t, true)
	code, body := c.do(t, "/api/v1/tasks?projectID="+c.workProject, cookie)
	require.Equal(t, http.StatusOK, code, body)

	owner := tenant.Set(context.Background(), "u1")
	rows, err := c.sessions.List(owner)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NoError(t, c.sessions.Revoke(owner, "u1", rows[0].ID))

	code, _ = c.do(t, "/api/v1/tasks?projectID="+c.workProject, cookie)
	require.Equal(t, http.StatusUnauthorized, code)
	code, _ = c.do(t, "/projects/"+c.workProject, cookie)
	require.Equal(t, http.StatusUnauthorized, code, "and stays signed out")
}
