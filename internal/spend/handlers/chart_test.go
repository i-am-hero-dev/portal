package handlers_test

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/spend/handlers"
	"iamhero.dev/internal/spend/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// chartRig is one project with stored hours.
type chartRig struct {
	*projectRig
	parts    []model.TaskBar
	named    []*taskmodel.Task
	err      error
	reads    int
	from, to time.Time
	unit     string
	loc      *time.Location
	now      time.Time // of the request, zero for 23 December
}

func (r *chartRig) Bars(_ context.Context, _ bson.ObjectID, from, to time.Time, unit string, loc *time.Location) ([]model.TaskBar, error) {
	r.reads++
	r.from, r.to, r.unit, r.loc = from, to, unit, loc
	return r.parts, r.err
}

func (r *chartRig) ByIDs(context.Context, []bson.ObjectID) ([]*taskmodel.Task, error) {
	return r.named, nil
}

func (r *chartRig) get(t *testing.T, query, zone string) (code int, body string) {
	t.Helper()
	a := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.SendStatus(errx.HTTPStatus(err))
	}})
	now := r.now
	if now.IsZero() {
		now = time.Date(2026, 12, 23, 22, 30, 0, 0, time.UTC)
	}
	handlers.NewChart(r, r, r).WithNow(func() time.Time { return now }).RegisterRoutes(a)
	req := httptest.NewRequest("GET", "/projects/"+r.p.ID.Hex()+"/spend-chart"+query, nil)
	req.Header.Set("X-Timezone", zone)
	resp, err := a.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func newChartRig() *chartRig {
	r := &chartRig{projectRig: newProjectRig()}
	id := bson.NewObjectID()
	r.named = []*taskmodel.Task{{ID: id, Key: "DEMO-7", Title: "Import <b>rows</b>"}}
	at := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	r.parts = []model.TaskBar{
		{At: at, TaskID: id, USD: 3, UnpricedTokens: 2_500_000},
		{At: at, TaskID: bson.NewObjectID(), USD: 1},
	}
	return r
}

func TestChart_DaysAndTheTasksOfTheNewestOne(t *testing.T) {
	r := newChartRig()
	code, body := r.get(t, "", "Europe/Kyiv")
	require.Equal(t, 200, code)
	assert.Equal(t, "day", r.unit)
	assert.Equal(t, "Europe/Kyiv", r.loc.String())
	assert.Equal(t, time.Date(2026, 12, 24, 22, 0, 0, 0, time.UTC), r.to.UTC(), "in Kyiv it is already the 24th")
	assert.Equal(t, 30, strings.Count(body, `class="t-spend-bar"`))
	assert.Contains(t, body, "Mon 21 Dec: $4.00 and 2.5M tokens without a price")
	assert.Contains(t, body, `href="/t/DEMO-7"`)
	assert.Contains(t, body, "Import &lt;b&gt;rows&lt;/b&gt;")
	assert.Contains(t, body, "75%")
	assert.Contains(t, body, "a task that was deleted or that you cannot see")
	assert.Contains(t, body, "day=2026-12-21&amp;view=day", "opens the hours of the day")
}

func TestChart_HoursKeepTheChosenBar(t *testing.T) {
	r := newChartRig()
	code, body := r.get(t, "?view=day&day=2026-12-21&at=1797836400", "UTC") // 07:00
	require.Equal(t, 200, code)
	assert.Equal(t, "hour", r.unit)
	assert.Equal(t, 24, strings.Count(body, `class="t-spend-bar"`))
	assert.Contains(t, body, "07:00–08:00")
	assert.Contains(t, body, "no agent work")
	assert.Contains(t, body, `hx-get="/projects/`+r.p.ID.Hex()+`/spend-chart?at=1797836400&amp;day=2026-12-21&amp;view=day"`)

	code, body = r.get(t, "?view=48h", "nowhere/at-all")
	require.Equal(t, 200, code)
	assert.Equal(t, time.UTC, r.loc)
	assert.Equal(t, 48, strings.Count(body, `class="t-spend-bar"`))
}

func TestChart_NothingSpentIsOneLine(t *testing.T) {
	r := newChartRig()
	r.parts = nil
	_, body := r.get(t, "", "UTC")
	assert.Contains(t, body, "no agent work in 30 days")
	assert.NotContains(t, body, "t-spend-bar")
}

func TestChart_Refuses(t *testing.T) {
	r := newChartRig()
	for _, q := range []string{"?view=year", "?view=day", "?view=day&day=2026-11-01", "?view=day&day=2027-01-01"} {
		code, _ := r.get(t, q, "UTC")
		assert.Equal(t, 422, code, q)
	}
	code, _ := r.get(t, "?at=soon", "UTC")
	assert.Equal(t, 422, code)

	r.err = errors.New("database is away")
	code, _ = r.get(t, "", "UTC")
	assert.Equal(t, 500, code)

	hidden := newChartRig()
	hidden.hidden = true
	code, _ = hidden.get(t, "", "UTC")
	assert.Equal(t, 404, code)
	assert.Zero(t, hidden.reads, "nothing is read for a project out of reach")
}

// In Santiago the clocks jump from 00:00 to 01:00 on 6 September: the hours that
// open from its bar are those of the 6th, not of the day before.
func TestChart_OpensTheDayThatHasNoMidnight(t *testing.T) {
	r := newChartRig()
	r.now = time.Date(2026, 9, 7, 15, 0, 0, 0, time.UTC)
	start := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC)
	r.parts = []model.TaskBar{{At: start, TaskID: r.named[0].ID, USD: 3}}
	code, body := r.get(t, "", "America/Santiago")
	require.Equal(t, 200, code)
	assert.Contains(t, body, "Sun 6 Sep: $3.00")
	require.Contains(t, body, "day=2026-09-06&amp;view=day")

	code, body = r.get(t, "?view=day&day=2026-09-06", "America/Santiago")
	require.Equal(t, 200, code)
	assert.Contains(t, body, "Sun 6 Sep")
	assert.Equal(t, 23, strings.Count(body, `class="t-spend-bar"`))
	assert.Equal(t, start, r.from.UTC(), "01:00 on the 6th")
	assert.Equal(t, time.Date(2026, 9, 7, 3, 0, 0, 0, time.UTC), r.to.UTC(), "00:00 on the 7th")
	assert.Contains(t, body, "day=2026-09-06&amp;view=day", "a refresh stays on the 6th")
}
