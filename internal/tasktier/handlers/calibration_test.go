package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier/handlers"
	"iamhero.dev/internal/tasktier/views"
	"iamhero.dev/internal/tiercalib"
	"iamhero.dev/pkg/errx"
)

// fakeCalib answers the report, and the page's rows from tasks (by key); it
// records how many keys it was asked for, to show that only one page is read.
type fakeCalib struct {
	rep   *tiercalib.Report
	tasks map[string]*taskmodel.Task
	asked *int
}

func (f fakeCalib) Rows(_ context.Context, _ string, keys []string) ([]*taskmodel.Task, error) {
	if f.asked != nil {
		*f.asked = len(keys)
	}
	var out []*taskmodel.Task
	for _, k := range keys {
		if t, ok := f.tasks[k]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f fakeCalib) Report(context.Context, string, *tiercalib.Group) (tiercalib.Report, error) {
	return *f.rep, nil
}

// tasksOf makes a live task for every key, so a list shows them as links.
func tasksOf(keys []string) map[string]*taskmodel.Task {
	m := make(map[string]*taskmodel.Task, len(keys))
	for _, k := range keys {
		m[k] = &taskmodel.Task{Key: k, Title: "task " + k, Status: taskmodel.StatusTodo}
	}
	return m
}

func calibApp(t *testing.T, rep *tiercalib.Report) (app *fiber.App, url string) {
	t.Helper()
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO", Name: "Hero"}
	app = fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	handlers.New(&fakeSets{}, fakeProjects{p}, zap.NewNop()).WithCalibration(fakeCalib{rep: rep, tasks: tasksOf(rep.Wanted.Keys)}).RegisterRoutes(app)
	return app, "/projects/" + p.ID.Hex() + "/tiers/calibration"
}

func TestCalibration_NoDoneTasksIsOneLine(t *testing.T) {
	app, url := calibApp(t, &tiercalib.Report{})
	code, body := do(t, app, http.MethodGet, url, nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "no done tasks yet")
	assert.NotContains(t, body, "(0%)")
	assert.Contains(t, body, "no labelled sample")
}

// Done tasks but no diff decided any: say so, never "0%".
func TestCalibration_NoCompleteActualSaysSo(t *testing.T) {
	rep := &tiercalib.Report{Done: tiercalib.Tasks{N: 3}, Coverage: tiercalib.Coverage{Unknown: tiercalib.Tasks{N: 3}}}
	app, url := calibApp(t, rep)
	_, body := do(t, app, http.MethodGet, url, nil)
	assert.Contains(t, body, "agreement cannot be judged")
	assert.Contains(t, body, "none of 3")
	assert.NotContains(t, body, "(0%)")
	assert.Contains(t, body, `/tiers/calibration/tasks?a=unknown&amp;k=cov`, "the number links to its tasks")
}

func TestCalibration_ShowsCountsAndLinks(t *testing.T) {
	rep := &tiercalib.Report{
		Done:        tiercalib.Tasks{N: 5},
		Coverage:    tiercalib.Coverage{Decided: tiercalib.Tasks{N: 3}, Unknown: tiercalib.Tasks{N: 2}},
		ByTier:      []tiercalib.TierRow{{Predicted: "contract", Agreement: tiercalib.Agreement{Exact: tiercalib.Tasks{N: 1}, Miss: tiercalib.Tasks{N: 1}}}},
		Total:       tiercalib.Agreement{Exact: tiercalib.Tasks{N: 1}, Miss: tiercalib.Tasks{N: 1}},
		Unpredicted: tiercalib.Tasks{N: 1},
	}
	app, url := calibApp(t, rep)
	_, body := do(t, app, http.MethodGet, url, nil)
	assert.Contains(t, body, "3 of 5 (60%)")
	assert.Contains(t, body, "1 of 2 (50%)")
	for _, link := range []string{
		"a=done&amp;k=cov", "a=decided&amp;k=cov", "a=contract&amp;b=miss&amp;k=agree", "b=all&amp;k=total", "b=exact&amp;k=total", "k=nopred",
	} {
		assert.Contains(t, body, link)
	}
	assert.NotContains(t, body, "no prediction</td>", "no-prediction tasks are not a table row")
}

// Keys and tier names come from tasks and files others write: text only.
func TestCalibration_EscapesUntrustedText(t *testing.T) {
	payload := `<img src=x onerror=alert(1)>`
	rep := &tiercalib.Report{
		Done:         tiercalib.Tasks{N: 1},
		Coverage:     tiercalib.Coverage{Decided: tiercalib.Tasks{N: 1}},
		ByTier:       []tiercalib.TierRow{{Predicted: "<script>alert(1)</script>", Agreement: tiercalib.Agreement{Miss: tiercalib.Tasks{N: 1}}}},
		OwnerChanges: []tiercalib.OwnerChange{{From: tiercalib.Ref{Kind: tiercalib.RefTier, Name: payload}, To: tiercalib.Ref{Kind: tiercalib.RefTier, Name: "[x](javascript:alert(1))"}, Tasks: tiercalib.Tasks{N: 1}}},
	}
	app, url := calibApp(t, rep)
	_, body := do(t, app, http.MethodGet, url, nil)
	assert.NotContains(t, body, "<img src=x")
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, `"><script>`)
	assert.NotContains(t, body, `href="javascript`)
}

// A group of 101 tasks: the first page has 100, the second has the last one.
func TestCalibrationTasks_PagesReachTheLastTask(t *testing.T) {
	var keys []string
	for i := 1; i <= 101; i++ {
		keys = append(keys, fmt.Sprintf("P-%d", i))
	}
	rep := &tiercalib.Report{Wanted: tiercalib.Tasks{N: 101, Keys: keys}}
	app, url := calibApp(t, rep)
	list := url + "/tasks?k=cov&a=done"
	_, body := do(t, app, http.MethodGet, list, nil)
	assert.Contains(t, body, `href="/t/P-100"`)
	assert.NotContains(t, body, `href="/t/P-101"`)
	assert.Contains(t, body, "page 1 of 2")
	assert.Contains(t, body, "NEXT")
	_, body = do(t, app, http.MethodGet, list+"&p=2", nil)
	assert.Contains(t, body, `href="/t/P-101"`)
	assert.NotContains(t, body, `href="/t/P-1"`)
	assert.Contains(t, body, "PREVIOUS")
	_, body = do(t, app, http.MethodGet, list+"&p=99", nil)
	assert.Contains(t, body, "page 2 of 2", "a page past the end shows the last")
}

func TestCalibrationTasks_UnknownGroupIsRefusedAndKeysAreEscaped(t *testing.T) {
	app, url := calibApp(t, &tiercalib.Report{Wanted: tiercalib.Tasks{N: 1, Keys: []string{`<img src=x onerror=alert(1)>`}}})
	code, _ := do(t, app, http.MethodGet, url+"/tasks?k=bogus", nil)
	assert.Equal(t, 422, code)
	_, body := do(t, app, http.MethodGet, url+"/tasks?k=cov&a=done", nil)
	assert.NotContains(t, body, "<img src=x")
}

// Labels with no prediction to compare say what is missing; with predictions
// they show the agreement of the compared ones against the sample size.
func TestCalibration_LabelsPanelStates(t *testing.T) {
	rep := &tiercalib.Report{Labels: &tiercalib.LabelReport{Sample: 50}}
	app, url := calibApp(t, rep)
	_, body := do(t, app, http.MethodGet, url, nil)
	assert.Contains(t, body, "50 labelled tasks")
	assert.Contains(t, body, "none has a predicted tier yet")

	rep.Labels = &tiercalib.LabelReport{Sample: 50, Labelled: 10, Agree: 7, ByTier: []tiercalib.LabelRow{{Label: "fix", Agree: tiercalib.Tasks{N: 7}, Other: tiercalib.Tasks{N: 3}}}}
	_, body = do(t, app, http.MethodGet, url, nil)
	assert.Contains(t, body, "The prediction matched your label on 7 of 10 (70%). 10 of 50 labelled tasks had a prediction.")
	assert.Contains(t, body, "k=label")
}

// A row shows the key, the title and the status; a task that is gone stays as
// a bare key, and only the page's keys are looked up.
func TestCalibrationTasks_RowsShowTitleAndStatus(t *testing.T) {
	var keys []string
	tasks := map[string]*taskmodel.Task{}
	for i := 1; i <= 101; i++ {
		k := fmt.Sprintf("P-%d", i)
		keys = append(keys, k)
		tasks[k] = &taskmodel.Task{Key: k, Title: "Title of " + k, Status: taskmodel.StatusInProgress}
	}
	tasks["P-2"].Status = taskmodel.StatusDone
	delete(tasks, "P-3")
	asked := 0
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "P", Name: "P"}
	app := fiber.New()
	handlers.New(&fakeSets{}, fakeProjects{p}, zap.NewNop()).
		WithCalibration(fakeCalib{rep: &tiercalib.Report{Wanted: tiercalib.Tasks{N: 101, Keys: keys}}, tasks: tasks, asked: &asked}).RegisterRoutes(app)
	_, body := do(t, app, http.MethodGet, "/projects/"+p.ID.Hex()+"/tiers/calibration/tasks?k=cov&a=done", nil)
	assert.Equal(t, 100, asked, "one page of keys is read, not the whole group")
	assert.Contains(t, body, "Title of P-1")
	assert.Contains(t, body, "in progress")
	assert.Contains(t, body, "t-dot-done", "P-2 is done")
	assert.Contains(t, body, "no longer found", "P-3 has no task any more")
	assert.NotContains(t, body, "Title of P-101")
}

// A title is written by an agent: it never comes out as markup.
func TestCalibrationTasks_TitleIsEscaped(t *testing.T) {
	hostile := `<img src=x onerror=alert(1)><script>alert(1)</script>[x](javascript:alert(1))`
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "P", Name: "P"}
	app := fiber.New()
	handlers.New(&fakeSets{}, fakeProjects{p}, zap.NewNop()).WithCalibration(fakeCalib{
		rep:   &tiercalib.Report{Wanted: tiercalib.Tasks{N: 1, Keys: []string{"P-1"}}},
		tasks: map[string]*taskmodel.Task{"P-1": {Key: "P-1", Title: hostile, Status: taskmodel.StatusTodo}},
	}).RegisterRoutes(app)
	_, body := do(t, app, http.MethodGet, "/projects/"+p.ID.Hex()+"/tiers/calibration/tasks?k=cov&a=done", nil)
	assert.NotContains(t, body, "<img src=x")
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, `href="javascript:`)
	assert.Contains(t, body, "&lt;img src=x")
}

// The list is ordered by number, not as text, and the page cut follows that
// order: LANE-2 comes before LANE-10.
func TestCalibrationTasks_KeysAreOrderedByNumber(t *testing.T) {
	keys := []string{"P-10", "P-2", "P-100", "P-1"}
	tasks := map[string]*taskmodel.Task{}
	for _, k := range keys {
		tasks[k] = &taskmodel.Task{Key: k, Title: "t " + k, Status: taskmodel.StatusTodo}
	}
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "P", Name: "P"}
	app := fiber.New()
	handlers.New(&fakeSets{}, fakeProjects{p}, zap.NewNop()).WithCalibration(fakeCalib{
		rep: &tiercalib.Report{Wanted: tiercalib.Tasks{N: 4, Keys: keys}}, tasks: tasks,
	}).RegisterRoutes(app)
	_, body := do(t, app, http.MethodGet, "/projects/"+p.ID.Hex()+"/tiers/calibration/tasks?k=cov&a=done", nil)
	last := -1
	for _, k := range []string{"/t/P-1\"", "/t/P-2\"", "/t/P-10\"", "/t/P-100\""} {
		i := strings.Index(body, `href="`+k)
		assert.Greater(t, i, last, k)
		last = i
	}
}

// A task that is gone is a dim row with no link.
func TestCalibrationTasks_MissingTaskHasNoLink(t *testing.T) {
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "P", Name: "P"}
	app := fiber.New()
	handlers.New(&fakeSets{}, fakeProjects{p}, zap.NewNop()).WithCalibration(fakeCalib{
		rep: &tiercalib.Report{Wanted: tiercalib.Tasks{N: 1, Keys: []string{"P-1"}}},
	}).RegisterRoutes(app)
	_, body := do(t, app, http.MethodGet, "/projects/"+p.ID.Hex()+"/tiers/calibration/tasks?k=cov&a=done", nil)
	assert.Contains(t, body, "no longer found")
	assert.NotContains(t, body, `href="/t/P-1"`)
}

// A task on hold reads hold in the lists behind the numbers.
func TestCalibrationRows_ATaskOnHoldReadsHold(t *testing.T) {
	held, plain := &taskmodel.Task{ID: bson.NewObjectID(), Key: "P-1", Status: taskmodel.StatusHold}, &taskmodel.Task{ID: bson.NewObjectID(), Key: "P-2", Status: taskmodel.StatusReview}
	rows := views.CalibrationRows([]string{"P-1", "P-2"}, []*taskmodel.Task{held, plain})
	assert.Equal(t, "hold", rows[0].StatusLabel)
	assert.Equal(t, "review", rows[1].StatusLabel)
}
