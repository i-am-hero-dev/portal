package view

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// deferredRig is one project and its deferred tasks behind the mocks of the card's reads.
type deferredRig struct {
	p     *projectmodel.Project
	tasks []*model.Task
	reads int
}

// projects finds the rig's project and no other one.
func (r *deferredRig) projects(t *testing.T) *viewmocks.ProjectByID {
	t.Helper()
	m := viewmocks.NewProjectByID(t)
	other := mock.MatchedBy(func(id string) bool { return id != r.p.ID.Hex() })
	m.EXPECT().GetByID(mock.Anything, r.p.ID.Hex()).Return(r.p, nil).Maybe()
	m.EXPECT().GetByID(mock.Anything, other).Return(nil, errx.NotFound("project not found")).Maybe()
	return m
}

func (r *deferredRig) get(t *testing.T, id string) (code int, html string) {
	t.Helper()
	deferred := viewmocks.NewDeferredTasks(t)
	deferred.EXPECT().DeferredInProject(mock.Anything, r.p.ID, mock.Anything).
		RunAndReturn(func(_ context.Context, _ bson.ObjectID, limit int) ([]*model.Task, error) {
			r.reads++
			return r.tasks[:min(limit, len(r.tasks))], nil
		}).Maybe()
	app := fiber.New()
	NewDeferredHandler(r.projects(t), deferred).RegisterRoutes(app)
	resp, err := app.Test(httptest.NewRequest("GET", "/projects/"+id+"/deferred", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func deferredTask(key, title, reason string, until time.Time) *model.Task {
	return &model.Task{ID: bson.NewObjectID(), Key: key, Title: title, DeferUntil: &until, DeferReason: reason}
}

func TestDeferredCard_DateAndReason(t *testing.T) {
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	r := &deferredRig{p: &projectmodel.Project{ID: bson.NewObjectID()}, tasks: []*model.Task{
		deferredTask("DEMO-1", "Read the logs", "needs a day of prod logs", day),
		deferredTask("DEMO-2", "No reason", "", day.Add(15*time.Hour+30*time.Minute)),
	}}
	code, html := r.get(t, r.p.ID.Hex())
	require.Equal(t, 200, code)
	assert.Equal(t, 1, r.reads, "one read however many tasks")
	assert.Contains(t, html, "2026-12-20</span>")
	assert.Contains(t, html, "needs a day of prod logs")
	assert.Contains(t, html, `href="/t/DEMO-1"`)
	assert.Contains(t, html, "2026-12-20 15:30", "a date with a time shows it")
	assert.Equal(t, 1, strings.Count(html, "t-defer-why"), "no reason, no reason line")
}

func TestDeferredCard_TextIsEscaped(t *testing.T) {
	const evil = `<img src=x onerror=alert(1)>`
	r := &deferredRig{p: &projectmodel.Project{ID: bson.NewObjectID()}, tasks: []*model.Task{
		deferredTask("DEMO-1", evil, evil, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)),
	}}
	_, html := r.get(t, r.p.ID.Hex())
	assert.NotContains(t, html, "<img")
	assert.Equal(t, 2, strings.Count(html, "&lt;img"))
}

func TestDeferredCard_EmptyLongAndOutOfReach(t *testing.T) {
	r := &deferredRig{p: &projectmodel.Project{ID: bson.NewObjectID()}}
	code, html := r.get(t, r.p.ID.Hex())
	assert.Equal(t, 200, code)
	assert.Contains(t, html, " hidden")
	assert.Contains(t, html, "gtd-changed from:body", "it appears by itself")

	for i := range views.MaxDeferred + 5 {
		r.tasks = append(r.tasks, deferredTask(fmt.Sprintf("DEMO-%d", i), "t", "", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)))
	}
	_, html = r.get(t, r.p.ID.Hex())
	assert.Contains(t, html, "100+")
	assert.Equal(t, views.MaxDeferred, strings.Count(html, `class="t-defer"`))

	r.reads = 0
	code, _ = r.get(t, bson.NewObjectID().Hex())
	assert.NotEqual(t, 200, code)
	assert.Zero(t, r.reads, "nothing is read for a project out of reach")
}
