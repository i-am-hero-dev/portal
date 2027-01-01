package handlers_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/handlers"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type fakeTasks struct{ t *taskmodel.Task }

func (f fakeTasks) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	if id != f.t.ID.Hex() {
		return nil, errx.NotFound("task not found")
	}
	return f.t, nil
}

// fakeValues resolves a task's tier like the service would, over a fixed set,
// and records the owner's pick.
type fakeValues struct {
	hasRepo bool
	picked  *string
	view    func(*tasktier.TaskView) // changes the answer
}

func (f *fakeValues) TaskView(_ context.Context, t *taskmodel.Task) (tasktier.TaskView, error) {
	set := tasktier.Builtin()
	v := tasktier.TaskView{Values: valuesOf(t), Effective: tasktier.Resolve(t.Tier, set, f.hasRepo), Source: "user", Version: set.Version(), Names: set.Names()}
	if f.view != nil {
		f.view(&v)
	}
	return v, nil
}

func (f *fakeValues) SetOwner(_ context.Context, _ *taskmodel.Task, name, _ string) error {
	if name != "" && name != "fix" {
		return errx.Validation(`tier "` + name + `" is not in the set in force; allowed: fix`)
	}
	f.picked = &name
	return nil
}

func valuesOf(t *taskmodel.Task) tasktier.Values {
	if t.Tier == nil {
		return tasktier.Values{}
	}
	return *t.Tier
}

func taskApp(t *testing.T, task *taskmodel.Task, vals *fakeValues) *fiber.App {
	t.Helper()
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO", Name: "Hero"}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	handlers.New(&fakeSets{}, fakeProjects{p}, zap.NewNop()).WithTasks(fakeTasks{task}, vals).RegisterRoutes(app)
	return app
}

func TestTaskBlock_ShowsValuesFlagsAndHistory(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Tier: &tasktier.Values{
		Predicted: "fix",
		Actual:    tasktier.Actual{State: tasktier.StateComplete, Names: []string{"contract"}, SHAs: []string{"0123456789abcdef"}, Version: "v1"},
		History:   []tasktier.Change{{Kind: tasktier.KindActual, Names: []string{"contract"}, By: tasktier.BySystem, Reason: "review"}},
	}}
	app := taskApp(t, task, &fakeValues{hasRepo: true})
	code, body := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "PERSON CHECKS")
	assert.Contains(t, body, "MISMATCH")
	assert.Contains(t, body, "0123456")
	assert.Contains(t, body, "history")
	assert.Contains(t, body, `data-dialog-open="help-task-tier"`)
	assert.Contains(t, body, `id="help-task-tier"`)
	assert.Contains(t, body, `hx-post="/tasks/`+task.ID.Hex()+`/tier"`)
}

func TestTaskBlock_NoRepoNoValuesIsNotDrawn(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	app := taskApp(t, task, &fakeValues{hasRepo: false})
	_, body := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.NotContains(t, body, "Tier</h2>")
	assert.NotContains(t, body, "<form")
}

func TestTaskBlock_RepoRemovedKeepsValuesGreyedWithoutForm(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Tier: &tasktier.Values{Owner: "fix"}}
	app := taskApp(t, task, &fakeValues{hasRepo: false})
	_, body := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.Contains(t, body, "no confirmed repo")
	assert.Contains(t, body, "t-panel text-muted-foreground")
	assert.NotContains(t, body, "<form")
}

func TestTaskBlock_SetOwnerAndRefusal(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	vals := &fakeValues{hasRepo: true}
	app := taskApp(t, task, vals)
	code, _ := do(t, app, http.MethodPost, "/tasks/"+task.ID.Hex()+"/tier", url.Values{"tier": {"fix"}})
	assert.Equal(t, 200, code)
	if assert.NotNil(t, vals.picked) {
		assert.Equal(t, "fix", *vals.picked)
	}
	code, body := do(t, app, http.MethodPost, "/tasks/"+task.ID.Hex()+"/tier", url.Values{"tier": {"cicd"}})
	assert.Equal(t, 422, code)
	assert.Contains(t, body, "allowed: fix")
	code, _ = do(t, app, http.MethodGet, "/tasks/"+bson.NewObjectID().Hex()+"/tier/panel", nil)
	assert.Equal(t, 404, code)
}

// Tier names and reasons are written by repo files and agents: they must come
// out as text.
func TestTaskBlock_EscapesUntrustedText(t *testing.T) {
	payload := `<img src=x onerror=alert(1)>`
	task := &taskmodel.Task{ID: bson.NewObjectID(), Tier: &tasktier.Values{
		Owner: payload, Predicted: "<script>alert(1)</script>",
		History: []tasktier.Change{{Kind: tasktier.KindOwner, Names: []string{payload}, By: "[x](javascript:alert(1))", Reason: payload, Source: "<script>"}},
	}}
	app := taskApp(t, task, &fakeValues{hasRepo: true})
	_, body := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.NotContains(t, body, "<img src=x")
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, `href="javascript`)
}

// A pending diff reads as "not read yet" in the row and in the panel, never as
// a bare UNKNOWN, and the prediction is not described as "the diff gives no other".
func TestTaskRow_PendingActualSaysDiffNotReadYet(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Tier: &tasktier.Values{Predicted: "fix"}}
	app := taskApp(t, task, &fakeValues{hasRepo: true})
	code, row := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/row", nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, row, `id="task-tier-row"`)
	assert.Contains(t, row, "<b class=\"t-chip t-c-gray\">fix</b>")
	assert.Contains(t, row, "DIFF NOT READ YET")
	assert.NotContains(t, row, ">UNKNOWN<")
	assert.Contains(t, row, `data-tier-open="task-tier-dialog"`)
	assert.Contains(t, row, `hx-boost="false"`) // boosted navigation would swallow the click before the modal opens
	assert.NotContains(t, row, " hidden")
	_, panel := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.Contains(t, panel, "the predicted tier (the diff is not read yet)")
	assert.NotContains(t, panel, "the diff gives no other")
}

// A complete, empty diff may rely on the prediction, and says so.
func TestTaskPanel_CompleteEmptyDiffKeepsOldWording(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Tier: &tasktier.Values{Predicted: "fix", Actual: tasktier.Actual{State: tasktier.StateComplete}}}
	app := taskApp(t, task, &fakeValues{hasRepo: true})
	_, panel := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/panel", nil)
	assert.Contains(t, panel, "the diff gives no other")
}

// No tier applies: the row keeps its (hidden) root so it can appear later.
func TestTaskRow_NoTierIsHidden(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	app := taskApp(t, task, &fakeValues{hasRepo: false})
	_, row := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/row", nil)
	assert.Contains(t, row, `id="task-tier-row"`)
	assert.Contains(t, row, " hidden")
}

// A pick made in the panel tells the header row to re-read itself.
func TestTaskBlock_PickTriggersRowRefresh(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID()}
	app := taskApp(t, task, &fakeValues{hasRepo: true})
	req, err := http.NewRequest(http.MethodPost, "/tasks/"+task.ID.Hex()+"/tier", strings.NewReader(url.Values{"tier": {"fix"}}.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	assert.Equal(t, "tier-changed", resp.Header.Get("HX-Trigger"))
}

// A repo that was never read: the row and the panel say so instead of naming a
// tier that nobody can trust, and hear the push that ends it.
func TestTaskRow_SaysThatTheRepoFileIsBeingRead(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Tier: &tasktier.Values{Predicted: "fix"}}
	app := taskApp(t, task, &fakeValues{hasRepo: true, view: func(v *tasktier.TaskView) { v.Reading = true }})
	for _, part := range []string{"row", "panel"} {
		_, body := do(t, app, http.MethodGet, "/tasks/"+task.ID.Hex()+"/tier/"+part, nil)
		assert.Contains(t, body, "READING…", part)
		assert.Contains(t, body, "tiers-changed-"+task.ProjectID.Hex()+" from:body", part)
	}
}
