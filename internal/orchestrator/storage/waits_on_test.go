package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A reviewed task whose production check ran and failed, or whose merge is not on
// record, does not wait for anything that comes by itself: the heartbeat names it.
func TestWaitsOn_AProductionCheckThatFailedIsNoWait(t *testing.T) {
	now := utc.Now()
	prod := func(checks ...taskmodel.ProdCheck) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusReview,
			Scenarios: []taskmodel.Scenario{{ID: "S1", Tag: "prod", Text: "@prod\nScenario: up\nThen GET https://example.com/\nAnd expect status 200", UpdatedAt: now.Add(-time.Hour)}}, ProdChecks: checks}
	}
	failed := taskmodel.ProdCheck{ScenarioID: "S1", URL: "https://example.com/", Pass: false, At: now.Add(-time.Minute)}
	for name, tc := range map[string]struct {
		task   *taskmodel.Task
		merged *deliverymodel.Delivery
	}{
		"the check failed":           {prod(failed), &deliverymodel.Delivery{}},
		"no merge on record":         {prod(), nil},
		"no merge, the check failed": {prod(failed), nil},
	} {
		t.Run(name, func(t *testing.T) {
			b := &board{q: &orchestrator.StuckQuery{At: now}, merged: map[bson.ObjectID]*deliverymodel.Delivery{}}
			if tc.merged != nil {
				b.merged[tc.task.ID] = tc.merged
			}
			assert.False(t, waitsOn(b, tc.task))
		})
	}
}

// Only the owner's yes ends the need for a check that failed. While the merge waits for
// its deploy, a failed check is of the release before, and a new one comes by itself.
func TestWaitsOn_AFailedCheckAndTheVerdictOfTheOwner(t *testing.T) {
	now := utc.Now()
	const text = "@prod\nScenario: up\nThen GET https://example.com/\nAnd expect status 200"
	live := &deliverymodel.Delivery{}
	deployed := func(ago time.Duration) *deliverymodel.Delivery {
		return &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Number: 1, State: deliverymodel.PRMerged, MergeSHA: "aaa1111", At: now.Add(-time.Hour)}},
			Commits: []deliverymodel.Commit{{SHA: "aaa1111", OnDefault: true, ReleasedAt: now.Add(-ago)}}}
	}
	undeployed := &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Number: 1, State: deliverymodel.PRMerged, At: now.Add(-time.Hour)}}}
	for name, tc := range map[string]struct {
		verdict  string // of S1
		merged   *deliverymodel.Delivery
		s2Failed bool
		left     bool
		waits    bool
	}{
		"rejected":                            {taskmodel.VerdictRejected, live, false, true, false},
		"accepted, another one failed":        {taskmodel.VerdictAccepted, live, true, true, false},
		"accepted, nothing is left":           {taskmodel.VerdictAccepted, live, false, false, false},
		"rejected, the merge is not deployed": {taskmodel.VerdictRejected, undeployed, false, true, true},
		"failed after the deploy":             {"", deployed(2 * time.Minute), false, true, false},
		"failed before the deploy, just now":  {"", deployed(30 * time.Second), false, true, true},
		"failed before the deploy, long ago":  {"", deployed(patience + time.Minute), false, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			tk := &taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusReview}
			if tc.verdict != "" {
				tk.Verdicts = []taskmodel.ScenarioVerdict{{ID: "S1", Verdict: tc.verdict}}
			}
			checked := now.Add(-time.Minute)
			if name == "failed before the deploy, long ago" {
				checked = now.Add(-patience - 2*time.Minute)
			}
			for _, id := range []string{"S1", "S2"} {
				tk.Scenarios = append(tk.Scenarios, taskmodel.Scenario{ID: id, Tag: "prod", Text: text, UpdatedAt: now.Add(-time.Hour)})
				tk.ProdChecks = append(tk.ProdChecks, taskmodel.ProdCheck{ScenarioID: id, URL: "https://example.com/", Pass: id == "S2" && !tc.s2Failed, At: checked})
			}
			b := &board{q: &orchestrator.StuckQuery{At: now}, merged: map[bson.ObjectID]*deliverymodel.Delivery{tk.ID: tc.merged}}
			assert.Equal(t, tc.left, checkLeft(tc.merged, tk))
			assert.Equal(t, tc.waits, waitsOn(b, tk))
			if tc.left {
				until := now.Add(time.Hour)
				tk.HeldBy = &taskmodel.HeldReason{Kind: taskmodel.HeldWindow, Text: "a day of latency", Until: &until}
				b.merged = nil
				assert.True(t, waitsOn(b, tk), "a measuring window goes on")
			}
		})
	}
}

// An open split proposal waits for the owner, as CriticalOpen and readyOf count it.
func TestAsksOwner_ASplitProposal(t *testing.T) {
	split := &taskmodel.Task{Questions: []taskmodel.Question{{ID: "Q1", Ref: taskmodel.SplitRefPrefix + "1", Text: "split?"}}}
	assert.True(t, asksOwner(split))
	split.Questions[0].Ref = ""
	assert.True(t, asksOwner(split), "an ordinary open question too")
	assert.False(t, asksOwner(&taskmodel.Task{}))
}

// A check of one scenario says nothing about another one. Each has its own time to start:
// from the deploy, or from its last edit when that came later.
func TestNotChecked_EachScenarioForItself(t *testing.T) {
	now := utc.Now()
	live := now.Add(-3 * time.Hour)
	d := &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Number: 1, State: deliverymodel.PRMerged, MergeSHA: "aaa1111", At: live}},
		Commits: []deliverymodel.Commit{{SHA: "aaa1111", OnDefault: true, ReleasedAt: live}}}
	type sc struct {
		id      string
		edited  time.Time
		checked time.Time // zero: never
		failed  bool
		verdict string
	}
	old, hourAgo := now.Add(-5*time.Hour), now.Add(-time.Hour)
	passed := sc{id: "S1", edited: old, checked: now.Add(-2 * time.Hour)}
	for name, tc := range map[string]struct {
		scenarios []sc
		names     string // "" when there is time, or nothing to start
		since     time.Time
		waits     bool
	}{
		"added after the check of another one":  {[]sc{passed, {id: "S2", edited: hourAgo}}, "S2", hourAgo.Add(patience), false},
		"added just now":                        {[]sc{passed, {id: "S2", edited: now.Add(-time.Minute)}}, "", time.Time{}, true},
		"added exactly the patience ago":        {[]sc{passed, {id: "S2", edited: now.Add(-patience)}}, "", time.Time{}, true},
		"edited after its own check":            {[]sc{{id: "S1", edited: hourAgo, checked: now.Add(-2 * time.Hour)}}, "S1", hourAgo.Add(patience), false},
		"checked before the deploy":             {[]sc{passed, {id: "S2", edited: old, checked: now.Add(-4 * time.Hour)}}, "S2", live.Add(patience), false},
		"one is late, one has time":             {[]sc{{id: "S1", edited: old}, {id: "S2", edited: now.Add(-time.Minute)}}, "S1", live.Add(patience), false},
		"two are late, the later one counts":    {[]sc{{id: "S1", edited: old}, {id: "S2", edited: hourAgo}}, "S1, S2", hourAgo.Add(patience), false},
		"accepted, so it needs none":            {[]sc{passed, {id: "S2", edited: hourAgo, verdict: taskmodel.VerdictAccepted}}, "", time.Time{}, false},
		"rejected and never checked":            {[]sc{passed, {id: "S2", edited: hourAgo, verdict: taskmodel.VerdictRejected}}, "S2", hourAgo.Add(patience), false},
		"rejected, it passed before the deploy": {[]sc{{id: "S1", edited: old, checked: now.Add(-4 * time.Hour), verdict: taskmodel.VerdictRejected}, {id: "S2", edited: old, checked: hourAgo, failed: true}}, "", time.Time{}, false},
		"another one failed":                    {[]sc{{id: "S1", edited: old, checked: hourAgo, failed: true}, {id: "S2", edited: hourAgo}}, "S2", hourAgo.Add(patience), false},
	} {
		t.Run(name, func(t *testing.T) {
			tk := &taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusReview}
			for _, s := range tc.scenarios {
				tk.Scenarios = append(tk.Scenarios, taskmodel.Scenario{ID: s.id, Tag: "prod", Text: "@prod\nScenario: up\nThen GET https://example.com/\nAnd expect status 200", UpdatedAt: s.edited})
				if !s.checked.IsZero() {
					tk.ProdChecks = append(tk.ProdChecks, taskmodel.ProdCheck{ScenarioID: s.id, URL: "https://example.com/", Pass: !s.failed, At: s.checked})
				}
				if s.verdict != "" {
					tk.Verdicts = append(tk.Verdicts, taskmodel.ScenarioVerdict{ID: s.id, Verdict: s.verdict})
				}
			}
			missing, since := notChecked(d, tk, now)
			if tc.names == "" {
				assert.Empty(t, missing)
			} else {
				assert.Equal(t, "a production check: it did not start though the merge is on production, run it for "+tc.names, missing)
			}
			assert.Equal(t, tc.since, since)
			b := &board{q: &orchestrator.StuckQuery{At: now}, merged: map[bson.ObjectID]*deliverymodel.Delivery{tk.ID: d}}
			assert.Equal(t, tc.waits, waitsOn(b, tk))
		})
	}
}
