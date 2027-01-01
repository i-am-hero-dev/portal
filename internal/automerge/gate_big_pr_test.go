package automerge

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/internal/tasktier"
)

// Such a pull request waits for a person, who needs the checks that only the label starts.
func TestEvaluateRemote_TooManyFilesNamesTheLabel(t *testing.T) {
	byLabel := prpolicy.CI{Label: "ci", Check: "build"}
	green := []Check{{Name: "build", Status: "completed", Conclusion: "success", AppID: GitHubActionsAppID}}
	tests := []struct {
		name   string
		ci     prpolicy.CI
		checks []Check
		named  bool
	}{
		{name: "no check yet", ci: byLabel, named: true},
		{name: "the check is green: still a person merges", ci: byLabel, checks: green, named: true},
		{name: "checks start by themselves", checks: green},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, pr := okFacts(), okPR()
			pr.ChangedFiles, pr.CI = MaxPRFiles+1, tc.ci
			d := EvaluateRemote(&f, &pr, tc.checks, len(tc.checks))
			assert.Equal(t, ActionBlock, d.Action)
			assert.Contains(t, d.Reason, "more than the 300")
			if tc.named {
				assert.Contains(t, d.Reason, "a person adds label ci after the ok")
			} else {
				assert.NotContains(t, d.Reason, "label")
			}
		})
	}
}

// The wake of the orchestrator drops a reason that is long or has other than plain words.
func TestEvaluateRemote_TheReasonReachesTheWake(t *testing.T) {
	for label, named := range map[string]string{
		"ci":                        "label ci after",
		strings.Repeat("x", 25):     "label " + strings.Repeat("x", 25) + " after",
		strings.Repeat("x", 50):     "label of .iamhero/ci.yaml after",
		"run ci \U0001F680, please": "label of .iamhero/ci.yaml after",
	} {
		f, pr := okFacts(), okPR()
		pr.ChangedFiles, pr.CI = 3000, prpolicy.CI{Label: label, Check: "build"}
		reason := EvaluateRemote(&f, &pr, nil, 0).Reason
		assert.Contains(t, reason, named, label)
		marked := reason + "; " + tasktier.UnavailableMark
		assert.Equal(t, marked, model.Plain(marked), label)
	}
}
