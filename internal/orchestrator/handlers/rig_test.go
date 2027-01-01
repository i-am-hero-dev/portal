package handlers_test

import (
	"context"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/handlers"
	"iamhero.dev/internal/orchestrator/handlers/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const evil = `"><img src=x onerror=alert(1)>`

type rig struct {
	p       *projectmodel.Project
	st      *orchestrator.State
	saved   *service.Input
	owner   bool
	paused  []bool // the arguments of SetPaused
	stopped int    // calls of StopOwn
	err     error
	stErr   error // reading the state fails
	log     []orchestrator.LoggedRun
	held    []*taskmodel.Task // nil: the two of Held
	named   []eventmodel.Session
	from    orchestrator.RunCursor // the page of the log that was asked for
}

func (r *rig) logPage(_ context.Context, _ bson.ObjectID, before orchestrator.RunCursor) (page []orchestrator.LoggedRun, older bool, err error) {
	r.from = before
	return r.log, before.IsZero() && len(r.log) > 0, nil
}

// mocks are the mockery mocks of what the handler takes; each answers from the rig, so a
// test sets the rig's fields and reads what the handler asked of it there.
func (r *rig) mocks(t *testing.T) (handlers.Orchestrator, handlers.Projects, handlers.Work, handlers.Names) {
	svc, projects, work, names := mocks.NewOrchestrator(t), mocks.NewProjects(t), mocks.NewWork(t), mocks.NewNames(t)
	svc.EXPECT().State(mock.Anything, mock.Anything).RunAndReturn(r.state).Maybe()
	svc.EXPECT().Form(mock.Anything, mock.Anything).RunAndReturn(r.form).Maybe()
	svc.EXPECT().Save(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(r.save).Maybe()
	svc.EXPECT().SetPaused(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(r.setPaused).Maybe()
	svc.EXPECT().StopOwn(mock.Anything, mock.Anything).RunAndReturn(r.stopOwn).Maybe()
	svc.EXPECT().Log(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(r.logPage).Maybe()
	projects.EXPECT().GetByID(mock.Anything, mock.Anything).RunAndReturn(r.getByID).Maybe()
	work.EXPECT().Held(mock.Anything, mock.Anything).RunAndReturn(r.heldTasks).Maybe()
	names.EXPECT().SessionsHolding(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(r.sessionsHolding).Maybe()
	return svc, projects, work, names
}

func newRig() *rig {
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Demo"}
	return &rig{p: p, st: &orchestrator.State{Settings: model.NewSettings(p.ID), Status: orchestrator.StatusOff}}
}

func (r *rig) on() *rig {
	r.st.Settings.On, r.st.Settings.Goal, r.st.Settings.DailyUSD = true, "DEMO-1", 5
	r.st.Status = orchestrator.StatusWaiting
	return r
}

func (r *rig) getByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if id != r.p.ID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return r.p, nil
}

func (r *rig) state(context.Context, bson.ObjectID) (*orchestrator.State, error) {
	return r.st, r.stErr
}

func (r *rig) form(context.Context, bson.ObjectID) (*orchestrator.State, []orchestrator.Session, error) {
	if r.stErr != nil {
		return nil, nil, r.stErr
	}
	return r.st, []orchestrator.Session{{ID: "s1", Name: evil, Machine: "laptop"}}, nil
}

func (r *rig) save(ctx context.Context, _ bson.ObjectID, in *service.Input) error {
	r.saved, r.owner = in, project.IsOwnerSession(ctx)
	return r.err
}

func (r *rig) setPaused(ctx context.Context, _ bson.ObjectID, paused bool) error {
	r.owner, r.paused = project.IsOwnerSession(ctx), append(r.paused, paused)
	return r.err
}

func (r *rig) stopOwn(ctx context.Context, _ bson.ObjectID) error {
	r.owner, r.stopped = project.IsOwnerSession(ctx), r.stopped+1
	return r.err
}

func (r *rig) sessionsHolding(context.Context, []string, []string) ([]eventmodel.Session, error) {
	return r.named, nil
}

func (r *rig) heldTasks(context.Context, string) ([]*taskmodel.Task, error) {
	if r.held != nil {
		return r.held, nil
	}
	now := utc.Now()
	return []*taskmodel.Task{{
		ID: bson.NewObjectID(), Key: "DEMO-2", Title: evil,
		Assignment: &taskmodel.Assignment{SessionID: "0123456789", SessionName: evil, ExpiresAt: now.Add(-time.Minute)},
		ReviewHold: &taskmodel.ReviewHold{Reviewer: evil, ExpiresAt: now.Add(time.Hour)},
	}, {
		ID: bson.NewObjectID(), Key: "DEMO-3", Title: "Taken",
		Claim: &taskmodel.Claim{ActorName: "worker", ExpiresAt: now.Add(time.Hour)},
	}}, nil
}

func (r *rig) do(t *testing.T, method, path string, form url.Values) (code int, html string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	handlers.New(r.mocks(t)).RegisterRoutes(app)
	req := httptest.NewRequest(method, "/projects/"+r.p.ID.Hex()+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.NotContains(t, string(body), "<img")
	return resp.StatusCode, string(body)
}
