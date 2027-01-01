package automerge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// lookBegan is when the first check of the head in scenarioWorld started.
var lookBegan = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// scenarioWorld is a pull request that every other rule lets merge, of a tier that asks for
// scenarios. The record has it, so what the gate finds is kept.
func scenarioWorld(t *testing.T, tags ...string) (*world, *fakeTiers) {
	t.Helper()
	w, ft := tierWorld(t, "a.go")
	ft.checks = []string{tasktier.CheckScenarios}
	for i, tag := range tags {
		id := "S" + string(rune('1'+i))
		text := "@test\nScenario: x\nWhen y\nThen z"
		if tag == "ci" {
			text = "@ci\nScenario: x\nThen it is green\ncheck: test"
		}
		w.tasks.task.Scenarios = append(w.tasks.task.Scenarios, taskmodel.Scenario{ID: id, Tag: tag, Text: text})
	}
	for i := range w.gh.repo.checks {
		w.gh.repo.checks[i].StartedAt = lookBegan
	}
	w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, State: model.PROpen, HeadSHA: sha1, Branch: "hero/HERO-9"}}
	return w, ft
}

func (w *world) answer(id, result string) {
	w.tasks.task.LastAnswers = append(w.tasks.task.LastAnswers, taskmodel.ScenarioResult{ID: id, Result: result})
}

// gate is what the task page shows of the conditions, "" when nothing is stored.
func (w *world) gate(name string) (state, reason string) {
	if g := w.recs.rec.PRs[0].GateNow(); g != nil {
		for _, c := range g.Checks {
			if c.Name == name {
				return c.State, c.Reason + later(c.Later)
			}
		}
	}
	return "", ""
}

func later(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return " later: " + strings.Join(ids, ", ")
}

func TestScenarioGate_HoldsOnlyTheTierThatAsks(t *testing.T) {
	w, _ := scenarioWorld(t, "test", "prod")
	w.reserves("+a", "-a")
	w.answer("S1", "fail")
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.run(t)
	assert.Empty(t, w.gh.repo.merges)
	require.Len(t, w.tasks.comments, 1, "said once for the head")
	assert.Contains(t, w.tasks.comments[0], "failed: S1")
	assert.NotContains(t, w.tasks.comments[0], "S2")
	assert.Empty(t, w.tasks.moves)
	state, reason := w.gate(model.GateScenarios)
	assert.Equal(t, model.GateHolds, state)
	assert.Equal(t, "failed: S1 later: S2", reason)
	for _, name := range []string{model.GatePull, model.GateCI, model.GateTier, model.GateReviews} {
		state, _ = w.gate(name)
		assert.Equal(t, model.GatePassed, state, name)
	}

	w, ft := scenarioWorld(t, "test")
	ft.checks = nil
	w.answer("S1", "fail")
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Len(t, w.gh.repo.merges, 1)

	w, ft = scenarioWorld(t, "test")
	ft.on = false
	w.act.Tiers = nil
	assert.Equal(t, ActionMerge, w.run(t).Action, "without tier gates nothing asks")
}

// Every open scenario is named, those with one reason together; another set of them is
// another reason, so the task is told again.
func TestScenarioGate_ManyOpenOnesAreAllNamed(t *testing.T) {
	w, _ := scenarioWorld(t, strings.Fields(strings.Repeat("test ", 7))...)
	require.Equal(t, ActionBlock, w.run(t).Action)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "has no answer: S1, S2, S3, S4, S5, S6, S7")
	_, reason := w.gate(model.GateScenarios)
	assert.Equal(t, "has no answer: S1, S2, S3, S4, S5, S6, S7", reason)

	w.answer("S6", "pass")
	w.answer("S7", "fail")
	require.Equal(t, ActionBlock, w.run(t).Action)
	require.Len(t, w.tasks.comments, 2, "a new set is told")
	assert.Contains(t, w.tasks.comments[1], "has no answer: S1, S2, S3, S4, S5; failed: S7")
}

func TestScenarioGate_APassOfAnotherHeadDoesNotCount(t *testing.T) {
	w, _ := scenarioWorld(t, "ci")
	w.reserves("+a", "-a")
	w.answer("S1", "pass")
	w.tasks.task.CIChecks = []taskmodel.CICheck{{ScenarioID: "S1", Name: "test", Pass: true, SHA: sha2}}
	w.gh.repo.checks[0].Name = "another"
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Contains(t, w.tasks.comments[0], "has no passed check test on this commit: S1")

	w.gh.repo.checks[0].Name, w.gh.repo.checks[0].AppID = "test", 99
	assert.NotEqual(t, ActionMerge, w.run(t).Action, "made by an app that is not allowed")
	w.gh.repo.checks[0].AppID = GitHubActionsAppID
	assert.Equal(t, ActionMerge, w.run(t).Action)
}

func TestScenarioGate_NeverHoldsTheStartOfTheChecks(t *testing.T) {
	w, _ := scenarioWorld(t, "ci", "test")
	for _, action := range []Action{ActionStartCI, ActionRerun, ActionWait, ActionFail} {
		d, c, err := w.act.scenarioGate(context.Background(), w.tasks.task, &Facts{}, &w.gh.repo.pr, nil, Decision{Action: action, tierChecks: []string{tasktier.CheckScenarios}})
		require.NoError(t, err)
		assert.Equal(t, action, d.Action)
		assert.Equal(t, model.GateUnseen, c.State)
	}
}

// An acceptance of a scenario of the checks is for the heads that the owner saw. A time
// cannot say which: another check of B may have run long before the owner judged A.
func TestScenarioGate_ACIAcceptanceIsOfItsHead(t *testing.T) {
	for name, c := range map[string]struct {
		heads []string
		want  Action
	}{
		"accepted on this head":           {heads: []string{taskmodel.HeadKey("Alice/Portal", sha1)}, want: ActionMerge},
		"accepted on an earlier head":     {heads: []string{taskmodel.HeadKey("alice/portal", sha2)}, want: ActionBlock},
		"this head in another repo":       {heads: []string{taskmodel.HeadKey("alice/other", sha1)}, want: ActionBlock},
		"accepted before heads were kept": {want: ActionBlock},
	} {
		w, _ := scenarioWorld(t, "ci")
		w.gh.repo.checks[0].Name = "another" // green, but not the check of the scenario
		w.tasks.task.Verdicts = []taskmodel.ScenarioVerdict{{ID: "S1", Verdict: taskmodel.VerdictAccepted, At: lookBegan.Add(time.Hour), Heads: c.heads}}
		assert.Equal(t, c.want, w.run(t).Action, name)
		if c.want == ActionBlock {
			assert.Contains(t, w.tasks.comments[0], "was accepted for another commit, so accept it again: S1", name)
		}
	}
}

func TestScenarioGate_ChangedRightBeforeTheMerge(t *testing.T) {
	for name, change := range map[string]func(*taskmodel.Task){
		"rejected": func(k *taskmodel.Task) {
			k.Verdicts = []taskmodel.ScenarioVerdict{{ID: "S1", Verdict: taskmodel.VerdictRejected}}
		},
		"answered fail": func(k *taskmodel.Task) { k.LastAnswers = []taskmodel.ScenarioResult{{ID: "S1", Result: "fail"}} },
		"a new one":     func(k *taskmodel.Task) { k.Scenarios = append(k.Scenarios, taskmodel.Scenario{ID: "S2", Tag: "ui"}) },
	} {
		w, _ := scenarioWorld(t, "test")
		w.answer("S1", "pass")
		w.act.Reviews = &lastLook{Reviews: &fakeReviews{}, then: func() { change(w.tasks.task) }}
		assert.Equal(t, Result{Action: ActionWait, Reason: scenariosWait}, w.run(t), name)
		assert.Empty(t, w.gh.repo.merges, name)
		assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1), name+": no merge is said to go on")
		assert.Equal(t, ActionBlock, w.run(t).Action, name+": and the next look says why")
	}
}

// failingTasks cannot be read from a moment on.
type failingTasks struct {
	Tasks
	down bool
}

func (f *failingTasks) Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	if f.down {
		return nil, errors.New("mongo: down")
	}
	return f.Tasks.Get(ctx, id)
}

func TestScenarioGate_TheLastReadFails(t *testing.T) {
	w, _ := scenarioWorld(t, "test")
	w.answer("S1", "pass")
	tasks := &failingTasks{Tasks: w.tasks}
	w.act.Tasks = tasks
	w.act.Reviews = &lastLook{Reviews: &fakeReviews{}, then: func() { tasks.down = true }}
	_, err := w.act.Run(context.Background(), w.in)
	require.ErrorContains(t, err, "mongo: down")
	assert.Empty(t, w.gh.repo.merges)
	assert.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1))
	tasks.down = false
	assert.Equal(t, ActionMerge, w.run(t).Action, "the retry merges it")
}

// answering is a review whose ok also answers the scenario.
type answering struct {
	Reviews
	then func()
}

func (a *answering) Version(ctx context.Context, id bson.ObjectID) (string, error) {
	a.then()
	return a.Reviews.Version(ctx, id)
}

func TestScenarioGate_TheOkAnswersIt(t *testing.T) {
	w, _ := scenarioWorld(t, "test")
	w.act.Reviews = &answering{Reviews: &fakeReviews{}, then: func() { w.tasks.task.LastAnswers = []taskmodel.ScenarioResult{{ID: "S1", Result: "pass"}} }}
	assert.Equal(t, ActionMerge, w.run(t).Action)
}

func TestScenarioGate_KeptForThePageOnly(t *testing.T) {
	w, _ := scenarioWorld(t, "test")
	w.reserves("+a", "-a")
	told := 0
	w.act.Changed = func(context.Context, bson.ObjectID) { told++ }
	w.run(t)
	w.run(t)
	assert.Equal(t, 1, told, "the same result is no news")
	w.gh.repo.checks[1].Conclusion, w.gh.repo.checks[1].URL = "failure", "https://github.com/alice/portal/runs/2"
	w.run(t)
	state, reason := w.gate(model.GateCI)
	assert.Equal(t, model.GateHolds, state)
	assert.Contains(t, reason, "lint")
	assert.Equal(t, "https://github.com/alice/portal/runs/2", w.recs.rec.PRs[0].Gate.Checks[1].URL)
	state, _ = w.gate(model.GateScenarios)
	assert.Equal(t, model.GateUnseen, state)
	assert.Equal(t, 2, told)
}
