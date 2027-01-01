package release

import (
	"testing"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A merged task closes when production has every merge of a repo that is deployed at all.
func TestNotClosable_WaitsForProduction(t *testing.T) {
	live := func(minute int) func(*CloseFacts) {
		return func(f *CloseFacts) { f.Delivery.Commits[1].ReleasedAt = at(minute) }
	}
	for _, c := range []struct {
		name   string
		change func(*CloseFacts)
		why    string
	}{
		{"one of two is live", nil, "pull request #2 of acme/app " + notLiveYet},
		{"both are live", live(12), ""},
		{"rolled back", func(f *CloseFacts) {
			live(12)(f)
			f.Delivery.Commits[1].MarkedAt = at(12)
			f.Delivery.DropDeploy(deliverymodel.EnvProduction, map[string]bool{sha("d"): true}, at(13))
		}, "pull request #2 of acme/app " + notLiveYet},
		{"a repo that is never deployed", func(f *CloseFacts) { f.Deployed = nil }, ""},
		{"another repo is deployed", func(f *CloseFacts) { f.Deployed = []string{"acme/app2"} }, ""},
		{"no merge", func(f *CloseFacts) { f.Delivery.PRs = nil; f.Verdicts[1].SHA = sha("d"); f.Verdicts[0].SHA = sha("c") }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := closable()
			f.Deployed = []string{"acme/app"}
			f.Verdicts = []Verdict{{SHA: sha("a"), OK: true, At: at(3)}, {SHA: sha("b"), OK: true, At: at(3)}}
			f.Delivery.Commits = []deliverymodel.Commit{
				{Repo: "acme/app", SHA: sha("c"), OnDefault: true, At: at(4), ReleasedAt: at(5)}, {Repo: "acme/app", SHA: sha("d"), OnDefault: true, At: at(10)},
			}
			f.Delivery.PRs = []deliverymodel.PR{
				{Repo: "acme/app", Number: 1, State: deliverymodel.PRMerged, HeadSHA: sha("a"), MergeSHA: sha("c"), At: at(4)},
				{Repo: "acme/app", Number: 2, State: deliverymodel.PRMerged, HeadSHA: sha("b"), MergeSHA: sha("d"), At: at(10)},
			}
			if c.change != nil {
				c.change(f)
			}
			why := NotClosable(f)
			if c.why == "" {
				assert.Empty(t, why)
				return
			}
			assert.Equal(t, []string{c.why}, why)
			assert.True(t, OnlyDeployMissing(f, why))
			f.Task.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "prod", Text: "curl https://example.com/ returns 200"}}
			if len(f.Task.ProdScenarios()) == 1 {
				assert.True(t, OnlyDeployMissing(f, NotClosable(f)), "its check starts with the deploy")
			}
			f.Task.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "manual"}}
			assert.False(t, OnlyDeployMissing(f, NotClosable(f)), "somebody has to answer S1")
		})
	}
}
