package handlers_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// Between two runs the card says that the session is open, links the last run to
// it and compares the price of a run with the time before.
func TestCard_TheSessionWaits(t *testing.T) {
	r := newRig().on()
	host := bson.NewObjectID()
	r.st.Status, r.st.Mine = orchestrator.StatusWaiting, true
	r.st.Session = &model.Run{RunID: host, TaskID: bson.NewObjectID(), At: utc.Now().Add(-48 * time.Hour)}
	r.st.Last = &model.Run{RunID: bson.NewObjectID(), At: utc.Now(), Turn: model.Turn{Session: host}}
	r.st.Live = &orchestrator.LiveRun{Machine: "laptop", Idle: true}
	r.st.Price = orchestrator.Price{Ticks: 50, TodayUSD: 3.5, Ended: 49, EndedUSD: 3.43, Runs: 100, RunUSD: 6, Span: 12 * time.Hour}
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "session open since "+r.st.Session.At.Format("02 Jan 15:04 UTC")+" on laptop, waits for the next event")
	assert.Contains(t, html, "/runner-sessions/"+host.Hex())
	assert.NotContains(t, html, "/runner-sessions/"+r.st.Last.RunID.Hex())
	assert.Contains(t, html, "Stop session")
	assert.Contains(t, html, "run-changed-"+r.st.Session.TaskID.Hex(), "it hears of the next run")
	assert.Contains(t, html, "50 runs today, 3.50 USD so far (0.070 per finished run)")
	assert.Contains(t, html, "Before, with a new session for each: 0.060 USD a run, about 12.00 USD in 24 hours.")

	r.st.Live, r.st.Price = &orchestrator.LiveRun{Machine: "laptop", Finishing: true}, orchestrator.Price{Ticks: 1, TodayUSD: 0.2}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "its session on laptop is ending")
	assert.Contains(t, html, "1 run today, 0.20 USD")
	assert.NotContains(t, html, "Before, with a new session")

	r.st.Price = orchestrator.Price{TodayUSD: 0.12}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "no run started today, 0.12 USD so far for an earlier one<", "a run that began yesterday still works")
}

// Its computer has no free place for the next run: nothing on the card says that
// this run is under way.
func TestCard_TheNextRunWaitsForAPlace(t *testing.T) {
	r := newRig().on()
	now := utc.Now()
	tick, sent := bson.NewObjectID(), now.Add(-25*time.Minute)
	r.st.Status, r.st.Mine = orchestrator.StatusRunning, true
	r.st.Session = &model.Run{RunID: bson.NewObjectID(), TaskID: bson.NewObjectID(), At: now.Add(-5 * time.Hour)}
	r.st.Running = &model.Run{RunID: tick, At: sent}
	r.st.Last = r.st.Running
	r.log = []orchestrator.LoggedRun{{Run: *r.st.Running, Result: orchestrator.Result{Live: true}}}
	r.st.Live = &orchestrator.LiveRun{Machine: "laptop", NoPlaceSince: sent}
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "waits for a free place on laptop since ")
	assert.Contains(t, html, sent.Format("15:04 UTC")+" (25 min), the computer&#39;s limit of runs is reached")
	assert.Contains(t, html, `t-s-out">waiting</span>`)
	assert.Contains(t, html, "has not begun, waits for a free place")
	assert.NotContains(t, html, "running since")
	assert.NotContains(t, html, "still running")
	assert.NotContains(t, html, ">running")
	assert.Contains(t, html, "Stop session")

	// Another member reads the same, without the name of the computer and the button.
	r.st.Live = &orchestrator.LiveRun{Machine: "laptop", Others: true, NoPlaceSince: sent}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "waits for a free place on another member&#39;s computer since ")
	assert.Contains(t, html, sent.Format("15:04 UTC")+" (25 min), the computer&#39;s limit of runs is reached, only they can stop it")
	assert.NotContains(t, html, "laptop")
	assert.NotContains(t, html, "/orchestrator/stop")
	r.st.Live.Stopping = true
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "its session is stopping, waits for another member&#39;s computer")
	assert.NotContains(t, html, "laptop")

	r.st.Live = &orchestrator.LiveRun{NoPlaceSince: sent}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "waits for a free place on its computer since ")
	assert.NotContains(t, html, "waits for a computer")

	r.st.Live = &orchestrator.LiveRun{Machine: "laptop"}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "running since "+sent.Format("15:04 UTC"))
	assert.Contains(t, html, `t-s-green">running</span>`)
	assert.NotContains(t, html, "waits for a free place on ")
}
