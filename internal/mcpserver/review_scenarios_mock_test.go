package mcpserver_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

func rvScenario(name string) string {
	return "@test\nScenario: " + name + "\n  Given a push\n  Then nothing merges"
}

// rvTested is a finding with what is said about its test.
func rvTested(severity, what string, more map[string]any) map[string]any {
	p := rvFinding(severity, what)[0]
	for k, v := range more {
		p[k] = v
	}
	return p
}

// adds expects the scenarios of a verdict on s, in one write.
func (v *rvRig) adds(s *taskmodel.Task, left int, texts ...string) {
	v.tasks.ScenarioEditor.EXPECT().AddScenarios(mock.Anything, s.ID.Hex(), texts).Return(len(texts)-left, left, nil).Once()
}

// files expects n findings filed into WORK-7, which it returns.
func (v *rvRig) files(n int) *taskmodel.Task {
	later := v.newTask("WORK-7", "findings")
	v.has(later)
	f := mocks.NewFollowUps(v.t)
	f.EXPECT().File(mock.Anything, mock.Anything, rvSHA, mock.MatchedBy(func(ps []taskmodel.ReviewPoint) bool { return len(ps) == n })).Return("WORK-7", nil).Once()
	v.cfg.FollowUps = f
	return later
}

// The points of a back bring their tests to the task, those of its follow-ups to the task
// that collects them. A nit is filed nowhere, and neither is its test.
func TestReviewTask_FindingsBecomeScenarios(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	v.stores()
	v.answered(id, rvSHA)
	v.sentBack()
	v.adds(v.files(1), 0, rvScenario("a rare one"))
	v.adds(v.work, 1, rvScenario("a late event"), rvScenario("a second push"))
	v.serve()

	args := v.verdict(id, "back")
	args["points"] = []map[string]any{
		rvTested("blocker", "it merges", map[string]any{"scenario": rvScenario("a late event")[len("@test\n"):]}),
		rvTested("should", "it says so twice", map[string]any{"scenario": rvScenario("a late event")}),
		rvTested("should", "it merges again", map[string]any{"scenario": rvScenario("a second push")}),
		rvTested("should", "no test", nil),
		rvTested("should", "a rare order", map[string]any{"likelihood": "sometimes", "scenario": rvScenario("a rare one")}),
	}
	args["follow_ups"] = []map[string]any{rvTested("nit", "a word", map[string]any{"scenario": rvScenario("a word")})}
	out := v.must("review_task", args)
	assert.Contains(t, out, "1 scenarios added to WORK-7")
	assert.Contains(t, out, fmt.Sprintf("1 scenarios added to WORK-1, 1 not: a task has at most %d", taskmodel.MaxScenarios))
}

// A text that is no test refuses the whole verdict, and an ok brings the task nothing.
func TestReviewTask_ScenariosOnlyFromAGoodBack(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	v.serve()
	for _, bad := range []string{"it breaks", "@manual\n" + rvScenario("a late event")[len("@test\n"):]} {
		args := v.verdict(id, "back")
		args["points"] = []map[string]any{rvTested("blocker", "it merges", map[string]any{"scenario": bad})}
		assert.Contains(t, v.refused("review_task", args), "the scenario of point 1")
	}
	v.stores()
	v.answered(id, rvSHA)
	args := v.verdict(id, "ok")
	args["points"] = []map[string]any{rvTested("nit", "a word", map[string]any{"scenario": rvScenario("a word")})}
	v.must("review_task", args)
}

// The task had the cited scenario when the verdict was read. Whoever edits or removes it
// before the scenarios are added wants it so: the old text does not come back.
func TestReviewTask_ACitedScenarioIsNotAddedAgain(t *testing.T) {
	v := newRVRig(t)
	v.work.Scenarios = []taskmodel.Scenario{{ID: "S1", Text: rvScenario("a late event"), Tag: "test"}}
	id := v.held(rvSHA)
	stored := v.stores()
	v.answered(id, rvSHA)
	v.sentBack()
	args := v.verdict(id, "back")
	args["points"] = []map[string]any{rvTested("blocker", "it merges", map[string]any{"scenario_id": "S1"})}
	v.serve().must("review_task", args) // no AddScenarios is expected
	assert.Equal(t, rvScenario("a late event"), stored.review.Points[0].Scenario)
}

// The task that collects a follow-up does not have the cited scenario, so it gets the
// text, also when the finding was a point that iamhero made a follow-up of.
func TestReviewTask_ACitedScenarioGoesWithItsFollowUp(t *testing.T) {
	for name, c := range map[string]struct {
		list string
		more map[string]any
	}{
		"a follow-up":               {"follow_ups", nil},
		"a new case among points":   {"points", map[string]any{"new_case": true}},
		"a rare order among points": {"points", map[string]any{"likelihood": "theoretical"}},
		"both, the point names it":  {"both", map[string]any{"new_case": true}},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.work.Scenarios = []taskmodel.Scenario{{ID: "S1", Text: rvScenario("a late event"), Tag: "test"}}
			id := v.held(rvSHA)
			v.stores()
			v.answered(id, rvSHA)
			v.adds(v.files(1), 0, rvScenario("a late event"))
			p := rvTested("should", "New case: a late event", c.more)
			p["scenario_id"] = "S1"
			args := v.verdict(id, "ok")
			args["points"], args["follow_ups"] = []map[string]any{p}, []map[string]any{rvTested("should", "New case: a late event", nil)}
			switch c.list {
			case "points":
				delete(args, "follow_ups")
				args["verdict"] = "back"
			case "follow_ups":
				delete(args, "points")
				args["follow_ups"] = []map[string]any{p}
			}
			assert.Contains(t, v.serve().must("review_task", args), "1 scenarios added to WORK-7")
		})
	}
}

// A back that counts brings the scenarios of its points, but not to a task that was closed
// meanwhile, and not from a review for the release alone, which is only a record.
func TestCodexReview_WhichBackBringsScenarios(t *testing.T) {
	for name, c := range map[string]struct {
		status string
		alone  bool
		want   bool
	}{
		"work of the task":      {taskmodel.StatusReview, false, true},
		"closed meanwhile":      {taskmodel.StatusDone, false, false},
		"for the release alone": {taskmodel.StatusReview, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			v.work.Status = c.status
			rec, id := v.rvRecord(tasktier.HoldsBoth)
			rec.ForRelease = c.alone
			v.settles(v.asked(rec), rec, "back", nil)
			v.stores()
			v.leaves(rec, c.alone)
			if c.want {
				v.adds(v.work, 0, rvScenario("a late event"))
			}
			args := v.verdict(id, "back")
			args["session_id"] = "0199-ab"
			args["points"] = []map[string]any{rvTested("should", "it waits", map[string]any{"scenario": rvScenario("a late event")})}
			v.serve().must("review_task", args)
		})
	}
}

// No test can answer a cited @manual or @prod scenario, so the task that collects the
// finding does not get it.
func TestReviewTask_ACitedManualScenarioStays(t *testing.T) {
	v := newRVRig(t)
	v.work.Scenarios = []taskmodel.Scenario{{ID: "S1", Text: "@manual\nScenario: a look\n  Then it looks right", Tag: "manual"}}
	id := v.held(rvSHA)
	stored := v.stores()
	v.answered(id, rvSHA)
	v.files(1)
	args := v.verdict(id, "ok")
	args["follow_ups"] = []map[string]any{rvTested("should", "it looks odd", map[string]any{"scenario_id": "S1"})}
	v.serve().must("review_task", args) // no AddScenarios is expected
	assert.Contains(t, stored.review.FollowUps[0].Scenario, "a look")
}
