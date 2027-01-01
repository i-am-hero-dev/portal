package release

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A machine check from before the merged work came to production proves nothing about
// it: a second merge asks for a second check. What the owner said stands.
func TestNotClosable_ProductionChecksOfTheMerges(t *testing.T) {
	const url = "https://example.com/up"
	const stale = "scenario S1 (@prod) was not checked since the merge came to production"
	day := int(deliverymodel.Unmarked.Minutes())
	facts := func(second deliverymodel.Commit, checked int) *CloseFacts {
		f := closable()
		f.Verdicts = []Verdict{{SHA: sha("a"), OK: true, At: at(3)}, {SHA: sha("b"), OK: true, At: at(3)}}
		first := deliverymodel.Commit{Repo: "acme/app", SHA: sha("c"), OnDefault: true, At: at(4), ReleasedAt: at(5)}
		second.Repo, second.SHA, second.OnDefault, second.At = "acme/app", sha("d"), true, at(10)
		f.Delivery.Commits = []deliverymodel.Commit{first, second}
		f.Delivery.PRs = []deliverymodel.PR{
			{Repo: "acme/app", Number: 1, State: deliverymodel.PRMerged, HeadSHA: sha("a"), MergeSHA: sha("c"), At: at(4)},
			{Repo: "acme/app", Number: 2, State: deliverymodel.PRMerged, HeadSHA: sha("b"), MergeSHA: sha("d"), At: at(10)},
		}
		f.Task.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "prod", Text: "@prod\nScenario: up\nThen GET " + url + "\nAnd expect status 200"}}
		f.Task.LastAnswers = []taskmodel.ScenarioResult{{ID: "S1", Result: "pass"}}
		if checked > 0 {
			f.Task.ProdChecks = []taskmodel.ProdCheck{{ScenarioID: "S1", URL: url, Pass: true, At: at(checked)}}
		}
		return f
	}
	live := deliverymodel.Commit{ReleasedAt: at(12)}
	for _, c := range []struct {
		name   string
		facts  *CloseFacts
		change func(*CloseFacts)
		why    string
	}{
		{"the pass is of the first release", facts(live, 6), nil, stale},
		{"the second merge is not deployed", facts(deliverymodel.Commit{}, 11), nil, stale},
		{"only the agent says that it passes", facts(live, 0), nil, stale},
		{"checked after the second release", facts(live, 12), nil, ""},
		{"the second deploy is late, the pass is of the first release", facts(deliverymodel.Commit{}, 10+day+60), nil, stale},
		{"the late deploy came after the pass", facts(deliverymodel.Commit{ReleasedAt: at(10 + day + 90)}, 10+day+60), nil, stale},
		{"checked after the late deploy", facts(deliverymodel.Commit{ReleasedAt: at(10 + day + 90)}, 10+day+91), nil, ""},
		{"no marker, the owner accepted it", facts(deliverymodel.Commit{}, 0), func(f *CloseFacts) {
			f.Task.Verdicts = []taskmodel.ScenarioVerdict{{ID: "S1", Verdict: taskmodel.VerdictAccepted}}
		}, ""},
		{"it failed after the second release", facts(live, 13), func(f *CloseFacts) { f.Task.ProdChecks[0].Pass = false }, "has no answer that passes"},
		{"the owner accepted it", facts(live, 6), func(f *CloseFacts) {
			f.Task.Verdicts = []taskmodel.ScenarioVerdict{{ID: "S1", Verdict: taskmodel.VerdictAccepted}}
		}, ""},
		{"the owner rejected it", facts(live, 12), func(f *CloseFacts) {
			f.Task.Verdicts = []taskmodel.ScenarioVerdict{{ID: "S1", Verdict: taskmodel.VerdictRejected}}
		}, "the owner rejected scenario S1"},
		{"straight to the default branch", facts(live, 6), func(f *CloseFacts) { f.Delivery.PRs = nil; f.Verdicts[0].SHA, f.Verdicts[1].SHA = sha("c"), sha("d") }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.change != nil {
				c.change(c.facts)
			}
			why := NotClosable(c.facts)
			if c.why == "" {
				assert.Empty(t, why)
				return
			}
			assert.Len(t, why, 1)
			assert.Contains(t, strings.Join(why, " | "), c.why)
		})
	}
}
