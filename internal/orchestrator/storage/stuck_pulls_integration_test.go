//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// pullsUnclosed returns what the heartbeat of an hour later says of the tasks with their ok.
func (r *handRig) pullsUnclosed() map[string]string {
	r.t.Helper()
	found, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", Goal: "DEMO-1", At: r.now.Add(62 * time.Minute)})
	require.NoError(r.t, err)
	out := map[string]string{}
	for _, e := range found {
		if e.Kind == model.EventUnclosed {
			out[e.TaskKey] = e.Detail
		}
	}
	return out
}

// The heartbeat finds a task with its ok whose pull request stands still and says what
// is missing.
func TestWake_APullRequestThatStandsStill(t *testing.T) {
	r := newHand(t)
	long := r.now.Add(-3 * time.Hour)
	add := func(key string, change func(*taskmodel.Task), at time.Time) {
		k := r.put(key, taskmodel.StatusReview, "", change)
		r.pullsOK(k)
		p := pullsPR(5, "open", at)
		p["branch"] = "hero/" + key
		r.pullsStore(k, "", nil, p)
	}
	add("DEMO-30", nil, long)
	add("DEMO-31", func(k *taskmodel.Task) { k.Questions = []taskmodel.Question{{ID: "q1", Text: "Which one?"}} }, long)
	add("DEMO-32", nil, r.now.Add(60*time.Minute))
	found := r.pullsUnclosed()
	assert.Contains(t, found["DEMO-30"], "Missing is the merge of pull request #5 of acme/app")
	assert.NotContains(t, found, "DEMO-31", "the owner comes first")
	assert.NotContains(t, found, "DEMO-32", "the checks and the merge take their time")
}

// The checks of a merged task start by the deploy marker. When that does not come, or
// the start failed, nothing else would ever name the task.
func TestWake_AProductionCheckThatDidNotStart(t *testing.T) {
	r := newHand(t)
	now, never := r.now, time.Time{}
	up := taskmodel.Scenario{ID: "S1", Tag: "prod", Text: "@prod\nScenario: up\nThen GET https://example.com/up\nAnd expect status 200"}
	add := func(key string, merged time.Time, live bool, checked time.Time, more ...func(*taskmodel.Task)) {
		k := r.put(key, taskmodel.StatusReview, "", func(k *taskmodel.Task) {
			k.Scenarios = []taskmodel.Scenario{up}
			if !checked.IsZero() {
				k.ProdChecks = []taskmodel.ProdCheck{{ScenarioID: "S1", URL: "https://example.com/up", Pass: checked.Before(merged), At: checked}}
			}
			for _, change := range more {
				change(k)
			}
		})
		r.pullsOK(k)
		commit := bson.M{"repo": "acme/app", "sha": strings.Repeat("b", 40), "onDefault": true, "at": merged}
		if live {
			commit["releasedAt"] = merged.Add(time.Minute)
		}
		p := pullsPR(5, "merged", merged)
		p["base"] = ""
		r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "projectID": r.project, "taskID": k.ID, "taskKey": key, "updatedAt": merged, "prs": bson.A{p}, "commits": bson.A{commit}})
	}
	add("DEMO-40", now.Add(-3*time.Hour), true, never)
	add("DEMO-41", now.Add(-30*time.Hour), false, never)
	add("DEMO-42", now.Add(-3*time.Hour), false, never)
	add("DEMO-43", now.Add(-3*time.Hour), true, now)
	add("DEMO-45", now.Add(-3*time.Hour), true, now.Add(-5*time.Hour))
	add("DEMO-47", now.Add(-30*time.Hour), false, now.Add(-time.Hour))
	add("DEMO-46", now.Add(-3*time.Hour), false, now.Add(-5*time.Hour))
	second := func(passed bool) func(*taskmodel.Task) {
		return func(k *taskmodel.Task) { // added an hour ago, after the check of the first one
			k.ProdChecks[0].Pass = passed
			k.Scenarios = append(k.Scenarios, taskmodel.Scenario{ID: "S2", Tag: "prod", Text: up.Text, UpdatedAt: now.Add(-time.Hour)})
		}
	}
	add("DEMO-48", now.Add(-3*time.Hour), true, now.Add(-2*time.Hour), second(true))
	add("DEMO-49", now.Add(-3*time.Hour), true, now.Add(-2*time.Hour), second(false))
	other := r.put("DEMO-44", taskmodel.StatusReview, "", func(k *taskmodel.Task) { k.Scenarios = []taskmodel.Scenario{up} })
	r.pullsOK(other)
	r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "projectID": r.project, "taskID": other.ID, "taskKey": other.Key, "prs": bson.A{pullsPR(6, "merged", now.Add(-30*time.Hour))}})

	found := r.pullsUnclosed()
	says := func(key, want string, msg ...any) {
		assert.Contains(t, found[key], "Missing is "+want, append([]any{key}, msg...)...)
	}
	says("DEMO-44", "a production check: no deploy marker", "merged into another branch, and no further")
	says("DEMO-40", "a production check: it did not start though the merge is on production")
	says("DEMO-41", "a production check: no deploy marker has the merge for a day")
	says("DEMO-47", "a production check: no deploy marker", "a late check says nothing without a release")
	assert.NotContains(t, found, "DEMO-42", "it may still be deployed")
	says("DEMO-45", "a production check: it did not start", "the pass is of an earlier release")
	assert.NotContains(t, found, "DEMO-46", "it passed before the merge, and the deploy may still come")
	says("DEMO-43", "a production check that passes", "it ran and failed")
	const started = "a production check: it did not start though the merge is on production, run it for S2"
	says("DEMO-48", started, "the check of S1 is none of S2")
	assert.NotContains(t, found["DEMO-48"], started+", and")
	says("DEMO-49", started+", and a production check that passes", "S1 failed besides")
}
