package handlers_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/handlers"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

func TestCard_OffIsOnlyItsHeader(t *testing.T) {
	code, html := newRig().do(t, http.MethodGet, "/orchestrator", nil)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, html, ">off</span>")
	assert.Contains(t, html, "/settings/orchestrator")
	for _, absent := range []string{"t-kv", "t-list", "/pause"} {
		assert.NotContains(t, html, absent)
	}
}

func TestCard_PauseAndResume(t *testing.T) {
	r := newRig().on()
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	for _, want := range []string{">waiting</span>", "/orchestrator/pause", `href="/t/DEMO-1"`, "0.00 of 5.00 USD spent, 0%", "At the limit no new run starts", "handed to", "claimed by", "What starts a run", "spend-changed-", "reviewed by", "not taken in time", "never"} {
		assert.Contains(t, html, want)
	}
	assert.NotContains(t, html, "Not in the sum")
	r.st.Today.UnpricedRuns = 1
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "Not in the sum: 1 run without a known price.")
	r.st.Status = orchestrator.StatusPaused // what the read after the write returns
	code, html := r.do(t, http.MethodPost, "/orchestrator/pause", nil)
	assert.Equal(t, http.StatusOK, code)
	assert.True(t, r.owner)
	assert.Contains(t, html, ">paused</span>")
	assert.Contains(t, html, "/orchestrator/resume")
	assert.Contains(t, html, "no run starts")
	r.st.Status = orchestrator.StatusWaiting
	_, html = r.do(t, http.MethodPost, "/orchestrator/resume", nil)
	assert.Equal(t, []bool{true, false}, r.paused)
	assert.Contains(t, html, ">waiting</span>")

	r.err = orchestrator.ErrOwnerOnly
	code, _ = r.do(t, http.MethodPost, "/orchestrator/pause", nil)
	assert.Equal(t, http.StatusForbidden, code)
}

// A live run can always be stopped, also after the orchestrator was switched off.
func TestCard_StopsTheLiveRun(t *testing.T) {
	r := newRig()
	r.st.Running = &model.Run{RunID: bson.NewObjectID(), TaskID: bson.NewObjectID()}
	r.st.Session, r.st.Live = r.st.Running, &orchestrator.LiveRun{}
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "/orchestrator/stop")
	assert.Contains(t, html, "waits for a computer")
	assert.Contains(t, html, "run-changed-"+r.st.Running.TaskID.Hex())
	r.st.Live = &orchestrator.LiveRun{Stopping: true} // what the read after the write returns
	code, html := r.do(t, http.MethodPost, "/orchestrator/stop", nil)
	assert.Equal(t, 1, r.stopped)
	assert.Equal(t, http.StatusOK, code)
	assert.True(t, r.owner)
	assert.Contains(t, html, "its session is stopping")
	assert.NotContains(t, html, "/orchestrator/stop")

	r.st.Live = &orchestrator.LiveRun{Machine: "laptop", Others: true}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "only they can stop it")
	assert.NotContains(t, html, "/orchestrator/stop")

	r.err = errx.Conflict("no session of the orchestrator is live")
	r.st.Running, r.st.Live = nil, nil
	code, html = r.do(t, http.MethodPost, "/orchestrator/stop", nil)
	assert.Equal(t, http.StatusOK, code, "the card shows how it is now")
	assert.Contains(t, html, "no session of the orchestrator is live")
	r.err = orchestrator.ErrOwnerOnly
	code, _ = r.do(t, http.MethodPost, "/orchestrator/stop", nil)
	assert.Equal(t, http.StatusForbidden, code)
}

func TestSettings_SaveAndRefusal(t *testing.T) {
	r := newRig()
	form := url.Values{"on": {"1"}, "goal": {"DEMO-1"}, "daily": {"2,5"}, "executors": {"3"}, "heartbeat": {"30"}, "use": {"tasks:s1", "", "reviews:s2"}, "version": {"7"}}
	code, html := r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, html, "Saved")
	assert.Contains(t, html, `min="1" max="1440"`)
	assert.Contains(t, html, "1 to 1440. When something happens")
	assert.True(t, r.owner)
	assert.Equal(t, &service.Input{On: true, Goal: "DEMO-1", Sessions: []string{"s1"}, Reviewers: []string{"s2"}, Executors: 3, DailyUSD: 2.5, Heartbeat: 30, Version: new(int64(7))}, r.saved)

	r.stErr = errors.New("the database is away")
	code, html = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, html, "the settings are saved", "or a second try would say that nothing was")
	r.stErr = nil

	r.err = errx.Validation("this project has no task DEMO-1")
	code, html = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Contains(t, html, "this project has no task DEMO-1")

	r.saved = nil
	form.Set("executors", evil)
	_, html = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Contains(t, html, "must be a whole number")
	assert.Nil(t, r.saved)

	form.Set("executors", "2")
	for _, daily := range []string{"1,000", "1.000", "1,000.50", "1e-3", "0x5"} {
		form.Set("daily", daily)
		code, _ = r.do(t, http.MethodPost, "/settings/orchestrator", form)
		assert.Equal(t, http.StatusUnprocessableEntity, code, daily)
		assert.Nil(t, r.saved, daily)
	}
	form.Set("daily", "5")
	form.Set("use", "deploys:s1")
	code, _ = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Equal(t, http.StatusUnprocessableEntity, code)
	form.Del("use")
	form.Del("version")
	_, html = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Contains(t, html, "load it again", "a page from before the version")
	assert.Nil(t, r.saved)
	form.Set("version", "7")
	form.Set("sessions", "s1")
	_, html = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Contains(t, html, "load it again", "a page from before the choice would drop the sessions")
	assert.Nil(t, r.saved)
	form.Del("sessions")

	r.err = orchestrator.ErrOwnerOnly
	code, _ = r.do(t, http.MethodPost, "/settings/orchestrator", form)
	assert.Equal(t, http.StatusForbidden, code)
}

// A token, a person's or a run's, is turned away before it is even looked up:
// the paths are not among those a token may call.
func TestSettings_NoTokenReachesThem(t *testing.T) {
	r := newRig()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	app.Use(tokenhandlers.Middleware(nil, nil))
	handlers.New(r.mocks(t)).RegisterRoutes(app)
	for _, path := range []string{"/settings/orchestrator", "/orchestrator/pause", "/orchestrator/resume", "/orchestrator/stop"} {
		req := httptest.NewRequest(http.MethodPost, "/projects/"+r.p.ID.Hex()+path, strings.NewReader("on=1&executors=2&heartbeat=60"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Authorization", "Bearer example")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusForbidden, resp.StatusCode, path)
	}
	assert.Nil(t, r.saved)
	assert.False(t, r.owner)
}

// Why no run started is said only while one is due.
func TestCard_Blocked(t *testing.T) {
	r := newRig().on()
	r.st.Settings.NotStarted = "the runner on studio is offline"
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, r.st.Settings.NotStarted)
	for _, s := range []orchestrator.Status{orchestrator.StatusPaused, orchestrator.StatusLimit, orchestrator.StatusRunning} {
		r.st.Status = s
		_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
		assert.NotContains(t, html, r.st.Settings.NotStarted, s)
	}
}

func TestCard_SaysThatNobodyReviews(t *testing.T) {
	const line = `id="orchestrator-no-reviewer"`
	r := newRig()
	card := func() string {
		code, html := r.do(t, http.MethodGet, "/orchestrator", nil)
		require.Equal(t, http.StatusOK, code)
		return html
	}
	assert.NotContains(t, card(), line, "it is off")
	r.on()
	html := card()
	assert.Contains(t, html, line)
	assert.Contains(t, html, `href="/settings/runners?project=DEMO#run-defaults"`)
	r.st.ReviewsAll = true
	assert.NotContains(t, card(), line)
	r.st.ReviewsAll, r.st.HostsReviews, r.st.Reviewing = false, true, 2
	html = card()
	assert.NotContains(t, html, line, "the runner hosts Codex")
	assert.Contains(t, html, "hosted Codex: 2 running or waiting")
	r.st.HostsReviews, r.st.Reviewing, r.st.Settings.Sessions = false, 0, []string{"s1"}
	assert.NotContains(t, card(), line, "a session can review")
	r.st.Settings.Sessions, r.st.Settings.Reviewers = nil, []string{"s2"}
	html = card()
	assert.NotContains(t, html, line)
	assert.Contains(t, html, "none chosen for tasks")
}

// The form shows what each session is for, also one that is not open any more.
func TestSettings_WhatASessionIsFor(t *testing.T) {
	r := newRig()
	r.st.Settings.Sessions, r.st.Settings.Reviewers = []string{"s1"}, []string{"gone"}
	r.st.Settings.Version = 12
	_, html := r.do(t, http.MethodGet, "/settings/orchestrator", nil)
	assert.Contains(t, html, `name="version" value="12"`)
	assert.Contains(t, html, `value="tasks:s1" selected`)
	assert.Contains(t, html, `value="reviews:gone" selected`)
	assert.Contains(t, html, "(not open now)")
	assert.Contains(t, html, ">Claude</span>")
}
