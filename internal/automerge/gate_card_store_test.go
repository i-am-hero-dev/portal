package automerge

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func checkOf(t *testing.T, g *model.MergeGate, name string) model.GateCheck {
	t.Helper()
	require.NotNil(t, g)
	for _, c := range g.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no row %s", name)
	return model.GateCheck{}
}

// Long names of missing checks neither hide a scenario on the card nor make two holds the same.
func TestScenarioGate_LongNamesHideNoScenario(t *testing.T) {
	w, _ := scenarioWorld(t, "ci", "ci", "ci", "ci", "prod")
	w.reserves("+a", "-a", "+b")
	missing := func(i int, name string) {
		w.tasks.task.Scenarios[i].Text = "@ci\nScenario: x\nThen it is green\ncheck: " + name
	}
	for i, end := range []string{"x", "b", "c", "d"} {
		missing(i, strings.Repeat("a", 90)+end)
	}
	require.Equal(t, ActionBlock, w.run(t).Action)
	c := checkOf(t, w.recs.rec.PRs[0].GateNow(), model.GateScenarios)
	for _, id := range []string{"S1", "S2", "S3", "S4"} {
		assert.Contains(t, c.Reason, ": "+id)
	}
	assert.Equal(t, []string{"S5"}, c.Later)
	assert.NotContains(t, c.Reason, strings.Repeat("a", 90), "a reason is short on the card")
	assert.Contains(t, c.Reason, "…ax on this commit: S1")
	w.run(t)
	require.Len(t, w.tasks.comments, 1)

	missing(0, strings.Repeat("a", 90)+"y")
	w.run(t)
	require.Len(t, w.tasks.comments, 2, "another check is another reason")
	assert.Contains(t, w.tasks.comments[1], strings.Repeat("a", 90)+"y on this commit: S1")
}

// An overlong name is not repeated in the reason, and still another one is another reason.
func TestScenarioGate_OverlongNamesStayDistinct(t *testing.T) {
	w, _ := scenarioWorld(t, "ci", "ci")
	w.reserves("+a", "-a", "+b")
	name := func(i int, end string) {
		w.tasks.task.Scenarios[i].Text = "@ci\nScenario: x\nThen it is green\ncheck: " + strings.Repeat("a", taskmodel.MaxCheckNameLen) + end
	}
	name(0, "x")
	name(1, "z")
	require.Equal(t, ActionBlock, w.run(t).Action)
	w.run(t)
	require.Len(t, w.tasks.comments, 1, "the same names are told once")
	assert.Equal(t, 2, strings.Count(w.tasks.comments[0], "more than 100 characters"), "two names are two reasons")

	name(0, "y")
	w.run(t)
	require.Len(t, w.tasks.comments, 2, "another name is told again")
	assert.NotContains(t, w.tasks.comments[1], strings.Repeat("a", 20))
}

// Twenty scenarios with the longest names still fit into one comment.
func TestScenarioGate_TheHoldFitsIntoAComment(t *testing.T) {
	for _, long := range []int{taskmodel.MaxCheckNameLen - 2, 1500} {
		w, _ := scenarioWorld(t)
		for i := range taskmodel.MaxScenarios {
			w.tasks.task.Scenarios = append(w.tasks.task.Scenarios, taskmodel.Scenario{ID: fmt.Sprintf("S%d", i+1), Tag: "ci",
				Text: fmt.Sprintf("@ci\nScenario: x\nThen it is green\ncheck: %s%02d", strings.Repeat("a", long), i)})
		}
		require.Equal(t, ActionBlock, w.run(t).Action)
		require.Len(t, w.tasks.comments, 1)
		assert.Less(t, len([]rune(w.tasks.comments[0])), taskmodel.MaxCommentBodyLength)
		for i := range taskmodel.MaxScenarios {
			assert.Regexp(t, fmt.Sprintf(`\bS%d\b`, i+1), w.tasks.comments[0])
		}
	}
}

// The checks always link to GitHub: to the log of the red one, else to all of them.
func TestGateCard_TheChecksHaveALink(t *testing.T) {
	const all, log = "https://github.com/alice/portal/pull/7/checks", "https://github.com/alice/portal/runs/2"
	for name, c := range map[string]struct {
		set  func(*Check)
		want string
	}{
		"one runs":             {func(c *Check) { c.Status, c.Conclusion, c.URL = "in_progress", "", log }, all},
		"one failed":           {func(c *Check) { c.Conclusion, c.URL = "failure", log }, log},
		"failed without a log": {func(c *Check) { c.Conclusion, c.URL = "failure", "" }, all},
	} {
		w, _ := scenarioWorld(t)
		c.set(&w.gh.repo.checks[1])
		w.run(t)
		assert.Equal(t, c.want, checkOf(t, w.recs.rec.PRs[0].GateNow(), model.GateCI).URL, name)
	}
	start := gateOfChecks(&Decision{Action: ActionStartCI}, &Facts{}, nil, Input{Repo: "alice/portal", PR: 7})
	assert.Equal(t, model.GateWaits, start.State)
	assert.Equal(t, all, start.URL, "they wait to be started")
}

// openGroups keep a reason with its scenarios whatever the order.
func TestGrouped(t *testing.T) {
	g := grouped([]string{"S1 failed", "S2 has no answer", "S3 failed"})
	assert.Equal(t, "failed: S1, S3; has no answer: S2", g.text(nil))
	assert.Equal(t, "f: S1, S3; h: S2", g.text(func(s string) string { return s[:1] }))
}
