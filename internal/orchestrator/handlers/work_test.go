package handlers_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// words is the text of the page with its spaces folded.
func words(html string) string {
	return strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(html, " ")), " ")
}

// A session is named the same whichever way it has the task, and a token label
// is not shown.
func TestCard_NamesTheSessionsThatHaveTasks(t *testing.T) {
	r, now := newRig().on(), utc.Now()
	const label = "claude hook · key 1a2b3c · session 378620-100"
	claim := func(actor string, ago time.Duration) *taskmodel.Claim {
		return &taskmodel.Claim{ActorID: actor, ActorType: "agent", ActorName: label, ClaimedAt: now.Add(-ago), ExpiresAt: now.Add(time.Hour)}
	}
	r.named = []eventmodel.Session{
		{SessionID: "s1", Name: "builder", Machine: "laptop", MCPCallers: []string{"tok#7-100-5"}},
		{SessionID: "s1-before-clear", Name: "older", Closed: true, MCPCallers: []string{"tok#7-100-5"}},
		{SessionID: "s2", Title: "checker"},
	}
	r.held = []*taskmodel.Task{
		{ID: bson.NewObjectID(), Key: "DEMO-10", Status: taskmodel.StatusTodo, Assignment: &taskmodel.Assignment{SessionID: "s1", SessionName: "its old name", AssignedAt: now.Add(-3 * time.Minute), ExpiresAt: now.Add(time.Hour)}},
		{ID: bson.NewObjectID(), Key: "DEMO-11", Status: taskmodel.StatusReview, ReviewHold: &taskmodel.ReviewHold{SessionID: "s2", Reviewer: "Model", StartedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}},
		{ID: bson.NewObjectID(), Key: "DEMO-12", Status: taskmodel.StatusInProgress, Claim: claim("tok#7-999-5", 50*time.Hour)},
		{ID: bson.NewObjectID(), Key: "DEMO-13", Status: taskmodel.StatusInProgress, Claim: claim("tok#7-100-5", 12*time.Minute)},
	}
	r.st.Settings.Sessions, r.st.Settings.Reviewers = []string{"s1", "s3"}, []string{"s2"}
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	text := words(html)
	for _, want := range []string{
		"in progress DEMO-13 claimed by ◆ builder on laptop · 12 min ago",
		"in progress DEMO-12 claimed by ◆ claude hook, session not known · 2 d ago",
		"review DEMO-11 reviewed by ◆ checker · 1 h ago",
		"todo DEMO-10 handed to ◆ builder on laptop · 3 min ago",
		"1 of 2 have a task here", "1 of 1 are reviewing here",
	} {
		assert.Contains(t, text, want)
	}
	assert.NotContains(t, text, "key 1a2b3c")
	r.st.Settings.Reviewers = []string{"s1"}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, words(html), "0 of 1 are reviewing here", "it has tasks, no review")
	at := -1
	for _, key := range []string{"DEMO-13", "DEMO-12", "DEMO-11", "DEMO-10"} {
		i := strings.Index(text, key)
		assert.Greater(t, i, at, "by status, then the newest: %s", key)
		at = i
	}
}

func TestCard_SpentAndTheLimit(t *testing.T) {
	r := newRig().on()
	r.st.Settings.DailyUSD, r.st.Today.USD, r.st.Today.UnpricedRuns = 30, 19.67, 3
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "19.67 of 30.00 USD spent, 65%")
	assert.Contains(t, html, `aria-valuenow="65"`)
	assert.Contains(t, html, "Not in the sum: 3 runs without a known price. At the limit no new run starts until 00:00 UTC")
	r.st.Today.USD, r.st.Status = 33, orchestrator.StatusLimit
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "33.00 of 30.00 USD spent, 110%")
	assert.Contains(t, html, `aria-valuenow="100"`)
	assert.Contains(t, html, "The limit is reached")
	r.st.Status = orchestrator.StatusPaused
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "The limit is reached", "paused over the limit")
}

// The reviews have their own row and their own stop, in words and in red.
func TestCard_TheTwoBudgets(t *testing.T) {
	r := newRig().on()
	r.st.Settings.DailyUSD = 30
	r.st.Work.USD, r.st.Reviews.USD, r.st.Today.USD = 16.59, 13.92, 30.51
	r.st.Status = orchestrator.StatusLimit
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, `<span class="t-chip uppercase t-s-red">stopped: day budget</span>`)
	assert.Contains(t, html, "Orchestrator and its runs 16.59, reviews 13.92. The limit is reached: no new run starts")
	assert.NotContains(t, html, "orchestrator-reviews-today")
	assert.Contains(t, html, `id="orchestrator-today-raise"`)

	r.st.Settings.ReviewUSD, r.st.Status = new(13.0), orchestrator.StatusWaiting
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "16.59 of 30.00 USD spent, 55%")
	assert.Contains(t, html, "13.92 of 13.00 USD spent, 107%")
	assert.Contains(t, html, `t-s-red">reviews stopped: day budget</span>`)
	assert.Contains(t, html, "no hosted review starts until 00:00 UTC")
	assert.Contains(t, html, `id="orchestrator-reviews-today-raise"`)
	assert.NotContains(t, html, `id="orchestrator-today-raise"`)
	help := words(html)
	assert.NotContains(t, help, "except that of an epic")
	assert.Contains(t, help, "The review of a hand-over or an epic waits, and starts by itself within 10 minutes once reviews may start again.")
	r.st.Settings.ReviewUSD = new(20.0)
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.NotContains(t, html, "orchestrator-reviews-stopped")
}

func TestSettings_TheLimitOfReviews(t *testing.T) {
	r := newRig().on()
	r.st.Work.USD, r.st.Reviews.USD, r.st.Today.USD, r.st.Reviews.UnpricedRuns = 16.59, 13.92, 30.51, 1
	_, html := r.do(t, http.MethodGet, "/settings/orchestrator", nil)
	assert.Contains(t, html, "Spent today: 30.51 USD.")
	assert.Contains(t, html, "Spent today: at least 13.92 USD.")
	assert.NotContains(t, html, "except that of an epic")
	assert.Contains(t, html, "The review of a hand-over or an epic waits, and starts by itself within 10 minutes once reviews may start again.")
	r.st.Settings.ReviewUSD = new(20.0)
	_, html = r.do(t, http.MethodGet, "/settings/orchestrator", nil)
	assert.Contains(t, html, "Spent today: 16.59 USD.")
	form := url.Values{"goal": {"DEMO-1"}, "executors": {"2"}, "heartbeat": {"60"}, "version": {"0"}, "daily": {"30"}, "reviews_daily": {"12,50"}}
	code, _ := r.do(t, http.MethodPost, "/settings/orchestrator", form)
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, r.saved.ReviewUSD)
	assert.InDelta(t, 12.5, *r.saved.ReviewUSD, 1e-9)
	form.Set("reviews_daily", " ")
	_, _ = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Nil(t, r.saved.ReviewUSD)
	form.Set("reviews_daily", "1,000")
	code, html = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Contains(t, html, "write the daily limit of reviews without a thousands separator")
}

func TestCard_LiveAndLastRun(t *testing.T) {
	r, at := newRig().on(), utc.Now().Add(-5*time.Minute)
	run := model.Run{RunID: bson.NewObjectID(), At: at}
	r.st.Running, r.st.Last, r.st.Live = &run, &run, &orchestrator.LiveRun{Machine: "laptop"}
	card := func(l *model.Log, res *orchestrator.Result) string {
		logged := run
		logged.Log = l
		r.log = []orchestrator.LoggedRun{{Run: logged, Result: *res}}
		_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
		_, last, _ := strings.Cut(words(html), "last run ")
		return last
	}
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, words(html), "running since "+at.Format("15:04 UTC")+" on laptop (5 min)")

	l := model.NewLog(nil)
	assert.Regexp(t, "^5 min ago still running", card(l, &orchestrator.Result{Live: true}))
	assert.Regexp(t, "^5 min ago what it did is still being read", card(l, &orchestrator.Result{}))
	l.Open = false
	assert.Regexp(t, "^5 min ago changed nothing", card(l, &orchestrator.Result{}))
	assert.Regexp(t, "^5 min ago failed: time is up", card(l, &orchestrator.Result{Failed: "time is up"}))
	l.Steps = []model.Step{
		{Tool: "assign_task", TaskKey: "DEMO-9", Error: "no such session"}, {Tool: "assign_task", TaskKey: "DEMO-2", Who: "builder"},
		{Tool: "wal_append"}, {Tool: "update_task", TaskKey: "DEMO-3"},
	}
	l.StepCount = 5
	assert.Regexp(t, "^5 min ago assigned DEMO-2 to builder, wrote in the WAL and 2 more", card(l, &orchestrator.Result{}))
	l.Partial, l.Steps, l.StepCount = true, l.Steps[1:2], 6
	assert.Regexp(t, `^5 min ago assigned DEMO-2 to builder and 5 more \(may have done more\)`, card(l, &orchestrator.Result{}))
	l.Partial = false
	l.Steps[0].Error, l.StepCount = "no such session", 1
	assert.Regexp(t, "^5 min ago see its row below", card(l, &orchestrator.Result{}))
}
