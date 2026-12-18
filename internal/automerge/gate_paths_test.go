package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A PR that touches CI, the recipe, agent settings or CODEOWNERS is never
// merged by the gate, and the project's required checks must all be green
// (HERO-263).
func TestEvaluateRemote_PathsAndRequiredChecks(t *testing.T) {
	tests := []struct {
		name     string
		pr       func(*PRState)
		required []string
		checks   []Check
		action   Action
		reason   string
	}{
		{name: "plain files merge", pr: func(p *PRState) { p.ChangedFiles, p.Files = 2, []string{"a.go", "b/c.go"} }, checks: okChecks(), action: ActionMerge},
		{name: "workflow", pr: func(p *PRState) { p.ChangedFiles, p.Files = 2, []string{"a.go", ".github/workflows/ci.yml"} }, checks: okChecks(), action: ActionBlock, reason: ".github/workflows/ci.yml"},
		{name: "recipe", pr: func(p *PRState) { p.ChangedFiles, p.Files = 1, []string{".iamhero/run.yaml"} }, checks: okChecks(), action: ActionBlock, reason: ".iamhero/run.yaml"},
		{name: "claude settings", pr: func(p *PRState) { p.ChangedFiles, p.Files = 1, []string{".claude/settings.json"} }, checks: okChecks(), action: ActionBlock},
		{name: "codeowners", pr: func(p *PRState) { p.ChangedFiles, p.Files = 1, []string{"docs/CODEOWNERS"} }, checks: okChecks(), action: ActionBlock},
		{name: "rename out of .github", pr: func(p *PRState) { p.ChangedFiles, p.Files = 1, []string{"ci.yml", ".github/ci.yml"} }, checks: okChecks(), action: ActionBlock},
		{name: "too many files", pr: func(p *PRState) { p.ChangedFiles = MaxPRFiles + 1 }, checks: okChecks(), action: ActionBlock, reason: "more than the 100"},
		{name: "files not all listed", pr: func(p *PRState) { p.ChangedFiles, p.Files = 3, []string{"a.go"} }, checks: okChecks(), action: ActionBlock, reason: "could not all be listed"},
		{name: "required checks present", required: []string{"test", "lint"}, checks: okChecks(), action: ActionMerge},
		{name: "required check never reported", required: []string{"test", "e2e"}, checks: okChecks(), action: ActionBlock, reason: "e2e"},
		{name: "required check skipped", required: []string{"e2e"}, checks: append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "success"})[:2], action: ActionBlock},
		{name: "required name is case sensitive", required: []string{"Test"}, checks: okChecks(), action: ActionBlock},
		{name: "pending beats missing", required: []string{"e2e"}, checks: append(okChecks(), Check{Name: "x", Status: "queued"}), action: ActionWait},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, pr := okFacts(), okPR()
			f.RequiredChecks = tc.required
			if tc.pr != nil {
				tc.pr(&pr)
			}
			d := EvaluateRemote(&f, &pr, tc.checks, len(tc.checks))
			assert.Equal(t, tc.action, d.Action)
			assert.Contains(t, d.Reason, tc.reason)
		})
	}
}
