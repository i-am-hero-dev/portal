package handlers_test

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/spend/handlers"
	"iamhero.dev/internal/spend/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// projectRig is one project with its done tasks and their spend.
type projectRig struct {
	p      *projectmodel.Project
	tasks  []*taskmodel.Task
	spends map[bson.ObjectID]model.Total
	err    error
	reads  int
	hidden bool // the caller may not see the project
}

func newProjectRig() *projectRig {
	return &projectRig{p: &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}, spends: map[bson.ObjectID]model.Total{}}
}

func (r *projectRig) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if r.hidden || id != r.p.ID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return r.p, nil
}

func (r *projectRig) DoneInProject(_ context.Context, _ bson.ObjectID, from, to time.Time) ([]*taskmodel.Task, error) {
	var out []*taskmodel.Task
	for _, t := range r.tasks {
		if !t.CompletedAt.Before(from) && t.CompletedAt.Before(to) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (r *projectRig) Totals(context.Context, []bson.ObjectID) (map[bson.ObjectID]model.Total, error) {
	r.reads++
	return r.spends, r.err
}

func (r *projectRig) done(day, key, title string, spent *model.Total) {
	at, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err)
	}
	t := &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Title: title, CompletedAt: &at}
	r.tasks = append(r.tasks, t)
	if spent != nil {
		r.spends[t.ID] = *spent
	}
}

func (r *projectRig) get(t *testing.T, path string) (code int, body string) {
	t.Helper()
	a := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	handlers.NewProject(r, r, r).WithNow(func() time.Time { return now }).RegisterRoutes(a)
	resp, err := a.Test(httptest.NewRequest("GET", "/projects/"+r.p.ID.Hex()+path, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func usage(usd float64) *model.Total { return &model.Total{USD: usd} }

// Done tasks in three weeks: the card lists each week, and each week shows
// its own sum and median.
func TestProject_WeeklyTotals(t *testing.T) {
	r := newProjectRig()
	r.done("2026-12-22", "DEMO-1", "one", usage(2))
	r.done("2026-12-15", "DEMO-2", "two", usage(1))
	r.done("2026-12-20", "DEMO-3", "three", usage(9))
	r.done("2026-12-16", "DEMO-4", "four", usage(5))
	r.done("2026-12-01", "DEMO-5", "five", usage(7))

	code, card := r.get(t, "/spend")
	require.Equal(t, 200, code)
	assert.Zero(t, r.reads, "the card itself reads no prices")
	for _, week := range []string{"2026-12-21", "2026-12-14", "2026-11-30"} {
		assert.Contains(t, card, `hx-get="/projects/`+r.p.ID.Hex()+`/spend/`+week+`"`)
	}
	assert.Contains(t, card, `data-week="2026-12-07"`, "an empty week between is shown")
	assert.NotContains(t, card, `data-week="2026-11-23"`, "weeks before the first done task are not")

	for week, want := range map[string][2]string{
		"2026-12-21": {"$2.00", "$2.00"}, "2026-12-14": {"$15.00", "$5.00"}, "2026-11-30": {"$7.00", "$7.00"},
	} {
		code, row := r.get(t, "/spend/"+week)
		require.Equal(t, 200, code)
		assert.Contains(t, row, `whitespace-nowrap">`+want[0]+`</td>`, week)
		assert.Contains(t, row, want[1]+`</b> </td>`, week+": the plain median, nothing is left out")
		assert.NotContains(t, row, "unknown:")
		assert.NotContains(t, row, "≥")
	}
}

func TestProject_UnknownIsNotZero(t *testing.T) {
	r := newProjectRig()
	r.done("2026-12-15", "DEMO-1", "priced", usage(4))
	r.done("2026-12-15", "DEMO-2", `<img src=x onerror=alert(1)>`, &model.Total{Partial: true})
	r.done("2026-12-15", "DEMO-3", "by hand", nil)

	_, row := r.get(t, "/spend/2026-12-14")
	assert.Contains(t, row, "unknown: 1")
	assert.Contains(t, row, "≥ $4.00", "the sum is a minimum")
	assert.Contains(t, row, "$4.00</b>", "no zero in the median")
	assert.Contains(t, row, "(1 of 2<", "the median says it leaves a task out")
	assert.Contains(t, row, `href="/t/DEMO-2"`, "the unknown task is listed")
	assert.Contains(t, row, "no agent work recorded: 1")
	assert.NotContains(t, row, "<img", "a title is text")
}

func TestProject_NothingDoneIsHidden(t *testing.T) {
	code, card := newProjectRig().get(t, "/spend")
	assert.Equal(t, 200, code)
	assert.Contains(t, card, "hidden")
	assert.NotContains(t, card, "<table")
}

func TestProject_FailedReadIsSaid(t *testing.T) {
	r := newProjectRig()
	r.done("2026-12-15", "DEMO-1", "one", usage(4))
	r.err = errors.New("db down")
	code, _ := r.get(t, "/spend/2026-12-14")
	assert.Equal(t, 500, code)
	_, card := r.get(t, "/spend")
	assert.Contains(t, card, `data-lazy-fail="Couldn&#39;t load the week 14 Dec – 20 Dec"`, "app.js names the week that failed")
	assert.Contains(t, card, "data-error-host")
}

func TestProject_BadWeekIsRefused(t *testing.T) {
	r := newProjectRig()
	for _, week := range []string{"x", "2026-12-15", "2025-01-06", "2027-01-04"} {
		code, _ := r.get(t, "/spend/"+week)
		assert.Equal(t, 422, code, week)
	}
	assert.Zero(t, r.reads)
}

func TestProject_OutOfReachIsNotFoundAndNothingIsRead(t *testing.T) {
	r := newProjectRig()
	r.hidden = true
	for _, path := range []string{"/spend", "/spend/2026-12-14"} {
		code, _ := r.get(t, path)
		assert.Equal(t, 404, code, path)
	}
	assert.Zero(t, r.reads)
}
