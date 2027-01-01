package handlers_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// The line of a heartbeat that started no run stays until a run comes after it.
func TestCard_AFreeHeartbeat(t *testing.T) {
	r := newRig().on()
	card := func() string {
		_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
		return html
	}
	assert.NotContains(t, card(), "orchestrator-checked")
	r.st.Settings.CheckedAt = utc.Now().Add(-3 * time.Minute)
	assert.Contains(t, card(), "checked 3 min ago, nothing stuck, no run needed")
	r.st.Settings.CheckedKnown = 1
	assert.Contains(t, card(), ": 1 stuck item, already sent to a run, no new run")
	r.st.Settings.CheckedKnown = 4
	assert.Contains(t, card(), ": 4 stuck items, already sent to a run, no new run")
	r.st.Status = orchestrator.StatusPaused
	assert.NotContains(t, card(), "orchestrator-checked")
	r.st.Status = orchestrator.StatusWaiting
	r.st.Last = &model.Run{RunID: bson.NewObjectID(), At: utc.Now()}
	assert.NotContains(t, card(), "orchestrator-checked")
}

func TestCard_LogOfItsRuns(t *testing.T) {
	at := time.Date(2026, 12, 27, 16, 18, 46, 0, time.UTC)
	l := model.NewLog([]model.Reason{{Kind: model.EventReady, TaskKey: "DEMO-2"}, {Kind: model.EventReady, TaskKey: "DEMO-3"}, {Kind: "new-kind"}})
	l.Steps = []model.Step{
		{Tool: "assign_task", TaskKey: "DEMO-2", Who: "0b5e4c1a-0000-4000-8000-000000000000", Error: "session not found " + evil},
		{Tool: "assign_task", TaskKey: "DEMO-2", Who: evil, Note: "rule 4: " + evil},
		{Tool: "start_review", TaskKey: "DEMO-3", Who: "Codex", SHA: "a1b2c3d4e5f6"},
		{Tool: "some_tool", Note: "x"},
	}
	l.StepCount, l.Open = 6, false
	quiet := model.NewLog([]model.Reason{{Kind: model.EventHeartbeat}})
	quiet.Open = false
	r := newRig().on()
	run := bson.NewObjectID()
	r.log = []orchestrator.LoggedRun{
		{Run: model.Run{RunID: run, At: at, EndedAt: at.Add(72 * time.Second), Log: l}, Result: orchestrator.Result{USD: 0.154, Models: []string{"model-one"}, Failed: "time is up", Mine: true}},
		{Run: model.Run{RunID: bson.NewObjectID(), At: at.Add(-time.Hour), Log: quiet}, Result: orchestrator.Result{Floor: true}},
		{Run: model.Run{RunID: bson.NewObjectID(), At: at.Add(-2 * time.Hour)}, Gone: true},
	}
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	for _, want := range []string{
		"/runner-sessions/" + run.Hex(), "1m12s · 0.15 USD · model-one", "FAILED", "time is up", "can be started", "new-kind", `href="/t/DEMO-3"`,
		"refused:", "session not found", "assigned", "rule 4", "by Codex a1b2c3d4", "some tool", "2 more steps are not shown",
		"heartbeat", "changed nothing", "cost not known", "from before the log", "/orchestrator?runs=" + orchestrator.AfterRun(&r.log[2].Run).String(), "OLDER", "/wal\"",
	} {
		assert.Contains(t, html, want)
	}
	assert.NotContains(t, html, "NEWEST")

	r.log[0].Mine = false
	from := "1798388326482_" + run.Hex()
	_, html = r.do(t, http.MethodGet, "/orchestrator?runs="+from, nil)
	assert.Equal(t, from, r.from.String())
	assert.Contains(t, html, `/orchestrator?runs=`+from+`"`, "a refresh stays on the page")
	assert.Contains(t, html, "/orchestrator/pause?runs="+from)
	assert.Contains(t, html, "NEWEST")
	assert.NotContains(t, html, "OLDER")
	assert.NotContains(t, html, "/runner-sessions/", "only their owner can open them")
	r.do(t, http.MethodGet, "/orchestrator?runs=x", nil)
	assert.True(t, r.from.IsZero())

	again := r.log[1]
	r.log = append(r.log, again, again)
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "2 runs changed nothing", "neighbours are one line")

	assert.Contains(t, html, `id="orchestrator-quiet-last"`, "its name stays when the oldest run leaves the page")
	asked := again
	asked.Log = model.NewLog([]model.Reason{{Kind: model.EventCommand, TaskKey: "DEMO-2"}})
	asked.Log.Open = false
	passed := again
	passed.Log = model.NewLog([]model.Reason{{Kind: model.EventNobody, TaskKey: "DEMO-3"}})
	passed.Log.Open, passed.Log.Missed = false, []string{"DEMO-3"}
	r.log = []orchestrator.LoggedRun{again, passed, again}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.NotContains(t, html, "<details id=\"orchestrator-quiet", "nor does a run that passed over a task fold")
	assert.Contains(t, html, "woke this run; nothing was done and no reason was written:")

	r.log = []orchestrator.LoggedRun{again, asked, again}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.NotContains(t, html, "<details id=\"orchestrator-quiet", "a command of the owner stays in sight")

	r.st.Settings.On = false
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "What its runs did", "the log stays when it is off")
}

// Only a log that is read to its end may say that nothing was changed.
func TestCard_ALogThatIsNotKnown(t *testing.T) {
	const reading, partial, nothing = "still being read", "INCOMPLETE", "changed no"
	for name, c := range map[string]struct {
		open, partial, live bool
		want                string
	}{
		"over, not read": {open: true, want: reading},
		"not complete":   {partial: true, want: partial},
		"running":        {open: true, live: true, want: "running"},
		"read":           {want: nothing},
	} {
		r := newRig().on()
		l := model.NewLog([]model.Reason{{Kind: model.EventHeartbeat}})
		l.Open, l.Partial = c.open, c.partial
		row := orchestrator.LoggedRun{Run: model.Run{RunID: bson.NewObjectID(), At: time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC), Log: l}, Result: orchestrator.Result{Live: c.live}}
		r.log = []orchestrator.LoggedRun{row, row}
		_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
		assert.Contains(t, html, c.want, name)
		assert.Equal(t, c.partial, strings.Contains(html, "could not be read"), name)
		for _, other := range []string{reading, partial, nothing} {
			if other != c.want {
				assert.NotContains(t, html, other, name)
			}
		}
	}
}

// Who changed the settings is on the card, also when it is off.
func TestCard_ChangesOfTheSettings(t *testing.T) {
	r := newRig()
	_, html := r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.NotContains(t, html, "orchestrator-changes")
	at := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)
	r.st.Settings.Changes = []model.Change{{At: at, What: []string{"turned on"}}}
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "a person on the site")
	assert.NotContains(t, html, "orchestrator-changes-btn")
	r.st.Settings.Changes = append(r.st.Settings.Changes, model.Change{At: at.Add(time.Hour), By: evil, Session: "codex-0b5e4c1a-0000", What: []string{"live executors 2 → 4", "paused"}})
	_, html = r.do(t, http.MethodGet, "/orchestrator", nil)
	assert.Contains(t, html, "live executors 2 → 4; paused")
	assert.Contains(t, html, "(codex-0b5e4c1a)")
	assert.Contains(t, html, "1 earlier")
	assert.NotContains(t, html, evil)
	assert.Less(t, strings.Index(html, "09:00 UTC"), strings.Index(html, "08:00 UTC"), "the newest first")
}
