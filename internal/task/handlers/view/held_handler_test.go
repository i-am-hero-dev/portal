package view

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/dockertool"
)

type heldRig struct {
	deferredRig
	held map[bson.ObjectID]*task.Held
}

func (r *heldRig) add(key, title string, reasons ...model.HeldReason) {
	t := &model.Task{ID: bson.NewObjectID(), Key: key, Title: title, Status: model.StatusHold, HeldFrom: model.StatusInProgress}
	r.tasks = append(r.tasks, t)
	r.held[t.ID] = &task.Held{Reasons: reasons}
}

func (r *heldRig) get(t *testing.T) string {
	t.Helper()
	app := fiber.New()
	candidates, holds := viewmocks.NewHeldCandidates(t), mocks.NewHolds(t)
	candidates.EXPECT().HeldInProject(mock.Anything, r.p.ID).Return(r.tasks, nil)
	holds.EXPECT().Holds(mock.Anything, r.tasks).Return(r.held, nil).Maybe()
	NewHeldHandler(r.projects(t), candidates, holds).RegisterRoutes(app)
	resp, err := app.Test(httptest.NewRequest("GET", "/projects/"+r.p.ID.Hex()+"/held", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	return string(b)
}

func newHeldRig() *heldRig {
	return &heldRig{deferredRig: deferredRig{p: &projectmodel.Project{ID: bson.NewObjectID()}}, held: map[bson.ObjectID]*task.Held{}}
}

func TestHeldCard_ReasonsAndEscaping(t *testing.T) {
	const evil = `<img src=x onerror=alert(1)>`
	r := newHeldRig()
	r.add("DEMO-1", evil, model.HeldReason{Kind: model.HeldOther, Text: evil})
	r.add("DEMO-2", "Two reasons", model.HeldReason{Kind: model.HeldTask, Ref: "DEMO-9"}, model.HeldReason{Kind: model.HeldDeploy, Ref: "a1b2c3d400"})
	r.add("DEMO-3", "Not on hold")
	html := r.get(t)
	assert.NotContains(t, html, "<img")
	assert.Contains(t, html, "waits for DEMO-9 and the deploy of a1b2c3d4 · then back to in progress<")
	assert.Contains(t, html, "> hold</span>")
	assert.NotContains(t, html, "DEMO-3")
}

func TestHeldCard_NoneAndMany(t *testing.T) {
	r := newHeldRig()
	r.add("DEMO-0", "Not on hold")
	html := r.get(t)
	assert.Contains(t, html, "hidden")
	assert.NotContains(t, html, "On hold")

	for i := 1; i <= views.MaxHeld+1; i++ {
		r.add(fmt.Sprintf("DEMO-%d", i), "x", model.HeldReason{Kind: model.HeldOther, Text: "a part"})
	}
	html = r.get(t)
	assert.Equal(t, views.MaxHeld, strings.Count(html, "t-defer-why"))
	assert.Contains(t, html, "92 more")
	assert.Contains(t, html, ">101<")
}
