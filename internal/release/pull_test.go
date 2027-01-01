package release

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/utc"
)

func TestPulls_WhyAPullRequestWaits(t *testing.T) {
	look := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ok, back := ofB(secondHead, true, 1), ofB(secondHead, false, 2)
	for name, tc := range map[string]struct {
		change   func(d *deliverymodel.Delivery, pr *deliverymodel.PR)
		verdicts []Verdict
		reviewed string
		waits    string
	}{
		"no review":               {nil, nil, "", "no review of DEMO-B"},
		"ok at an earlier head":   {nil, []Verdict{ofB(firstHead, true, 1)}, "", "no review of DEMO-B"},
		"back at an earlier head": {nil, []Verdict{ofB(firstHead, false, 1)}, "", "about another one"},
		"sent back":               {nil, []Verdict{ok, back}, ReviewBack, "back"},
		"reviewed":                {nil, []Verdict{ok}, ReviewOK, "nothing recorded holds it"},
		"on hold": {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) {
			pr.AddHold(&deliverymodel.PRHold{ID: bson.NewObjectID(), Reason: "count the rows"})
		}, []Verdict{ok}, ReviewOK, "on hold: count the rows"},
		"a failed check": {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) {
			pr.Checks = []deliverymodel.PRCheck{{Name: "lint", Conclusion: "success"}, {Name: "tests", Conclusion: "failure"}, {Name: "docs", Conclusion: "skipped"}}
		}, []Verdict{ok}, ReviewOK, "checks that did not pass: tests"},
		"another branch": {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) { pr.Branch = "fix" }, []Verdict{ok}, ReviewOK, "a person merges it"},
		"another branch with a failed check": {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) {
			pr.Branch, pr.Checks = "fix", []deliverymodel.PRCheck{{Name: "tests", Conclusion: "failure"}}
		}, []Verdict{ok}, ReviewOK, "checks that did not pass: tests; its branch is not hero/DEMO-B, so a person merges it on GitHub"},
		"another branch without a head": {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) { pr.Branch, pr.HeadSHA = "fix", "" }, []Verdict{ok}, "", "so a person merges it on GitHub"},
		"no head":                       {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) { pr.HeadSHA = "" }, []Verdict{ok}, "", "not known yet"},
		"the merge gate's reason": {func(d *deliverymodel.Delivery, _ *deliverymodel.PR) {
			d.AutoMerges = []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 7, SHA: secondHead, Outcome: deliverymodel.AutoMergeNotMerged, Reason: "conflicts with main"}}
		}, []Verdict{ok}, ReviewOK, "conflicts with main"},
		"the work of another task": {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) { pr.Branch = "hero/DEMO-3" }, []Verdict{ok}, ReviewOK, "as the work of DEMO-3"},
		"a merge without an answer": {func(d *deliverymodel.Delivery, _ *deliverymodel.PR) {
			d.AutoMerges = []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 7, SHA: secondHead, Outcome: deliverymodel.AutoMergeMerging}}
		}, []Verdict{ok}, ReviewOK, "GitHub did not answer"},
		"a merge that goes on under an older one": {func(d *deliverymodel.Delivery, _ *deliverymodel.PR) {
			d.AutoMerges = []deliverymodel.AutoMerge{{
				Repo: "acme/app", Number: 7, SHA: secondHead, Outcome: deliverymodel.AutoMergeMerging,
				Under: []deliverymodel.AutoMerge{{Outcome: deliverymodel.AutoMergeMerging, At: utc.Now()}},
			}}
		}, []Verdict{ok}, ReviewOK, "iamhero is merging it"},
		"a failed check that passed since": {func(d *deliverymodel.Delivery, pr *deliverymodel.PR) {
			at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			d.AutoMerges = []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 7, SHA: secondHead, Outcome: deliverymodel.AutoMergeCheckFailed, Reason: "check lint failure", At: at}}
			pr.Checks = []deliverymodel.PRCheck{{Name: "lint", Conclusion: "success", At: at.Add(time.Minute)}}
		}, []Verdict{ok}, ReviewOK, "nothing recorded holds it"},
		"checks that still run": {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) {
			pr.Gate = lookedAt(secondHead, look, "still running: build")
		}, []Verdict{ok}, ReviewOK, "at the last look of iamhero (2026-01-02 03:04 UTC): still running: build; answer S1"},
		"checks of an earlier head": {func(_ *deliverymodel.Delivery, pr *deliverymodel.PR) {
			pr.Gate = lookedAt(firstHead, look, "still running: build")
		}, []Verdict{ok}, ReviewOK, "no look of iamhero at this commit is recorded"},
		"a look after the one that refused": {func(d *deliverymodel.Delivery, pr *deliverymodel.PR) {
			d.AutoMerges = []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 7, SHA: secondHead, Outcome: deliverymodel.AutoMergeNotMerged, Reason: "sent back", At: look.Add(-time.Hour)}}
			pr.Gate = lookedAt(secondHead, look, "still running: build")
		}, []Verdict{ok}, ReviewOK, "still running: build"},
		"the look that refused": {func(d *deliverymodel.Delivery, pr *deliverymodel.PR) {
			d.AutoMerges = []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 7, SHA: secondHead, Outcome: deliverymodel.AutoMergeNotMerged, Reason: "build did not start", At: look.Add(time.Second)}}
			pr.Gate = lookedAt(secondHead, look, "asked for")
		}, []Verdict{ok}, ReviewOK, "at the last look of iamhero: build did not start"},
		"a look at a failed check that passed since": {func(d *deliverymodel.Delivery, pr *deliverymodel.PR) {
			d.AutoMerges = []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 7, SHA: secondHead, Outcome: deliverymodel.AutoMergeCheckFailed, Reason: "check lint failure", At: look}}
			pr.Checks = []deliverymodel.PRCheck{{Name: "lint", Conclusion: "success", At: look.Add(time.Minute)}}
			pr.Gate = lookedAt(secondHead, look, "check lint failure")
		}, []Verdict{ok}, ReviewOK, "nothing recorded holds it. If"},
		"a hold that was cleared": {func(d *deliverymodel.Delivery, _ *deliverymodel.PR) {
			d.AutoMerges = []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 7, SHA: secondHead, Outcome: deliverymodel.AutoMergeNotMerged, Reason: "on hold: x"}}
		}, []Verdict{ok}, ReviewOK, "nothing recorded holds it"},
	} {
		t.Run(name, func(t *testing.T) {
			d := &deliverymodel.Delivery{TaskKey: "DEMO-B", PRs: []deliverymodel.PR{
				{Repo: "acme/app", Number: 6, State: deliverymodel.PRMerged},
				{Repo: "Acme/app", Number: 7, State: deliverymodel.PROpen, Branch: "hero/DEMO-B", HeadSHA: secondHead},
			}}
			if tc.change != nil {
				tc.change(d, &d.PRs[1])
			}
			got := Pulls(d, tc.verdicts)
			require.Len(t, got, 1)
			assert.Equal(t, 7, got[0].Number)
			assert.Equal(t, tc.reviewed, got[0].Reviewed)
			assert.Contains(t, got[0].Waits, tc.waits)
		})
	}
}

// lookedAt is what a look found that got as far as the checks.
func lookedAt(sha string, at time.Time, checks string) *deliverymodel.MergeGate {
	return &deliverymodel.MergeGate{SHA: sha, At: at, Checks: []deliverymodel.GateCheck{
		{Name: deliverymodel.GatePull, State: deliverymodel.GatePassed, Reason: "open"},
		{Name: deliverymodel.GateCI, State: deliverymodel.GateWaits, Reason: checks},
		{Name: deliverymodel.GateTier, State: deliverymodel.GateUnseen},
		{Name: deliverymodel.GateScenarios, State: deliverymodel.GateHolds, Reason: "answer S1"},
	}}
}
