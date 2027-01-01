package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A PR that touches CI, the recipe, agent settings or CODEOWNERS is never
// merged by iamhero itself, and the project's required checks must all be green.
func TestEvaluateRemote_PathsAndRequiredChecks(t *testing.T) {
	tests := []struct {
		name     string
		pr       func(*PRState)
		required []string
		checks   []Check
		action   Action
		reason   string
		session  string // why iamhero leaves the merge to a session
		owner    string // why it needs the permission of the owner
	}{
		{name: "plain files merge", pr: func(p *PRState) { p.ChangedFiles, p.Files = 2, []string{"a.go", "b/c.go"} }, checks: okChecks(), action: ActionMerge},
		{name: "workflow", pr: func(p *PRState) { p.ChangedFiles, p.Files = 2, []string{"a.go", ".github/workflows/ci.yml"} }, checks: okChecks(), action: ActionMerge, session: ".github/workflows/ci.yml"},
		{name: "recipe", pr: func(p *PRState) { p.ChangedFiles, p.Files = 1, []string{".iamhero/run.yaml"} }, checks: okChecks(), action: ActionMerge, owner: ".iamhero/run.yaml", session: ".iamhero/run.yaml"},
		{name: "claude settings", pr: func(p *PRState) { p.ChangedFiles, p.Files = 1, []string{".claude/settings.json"} }, checks: okChecks(), action: ActionMerge, owner: "settings.json", session: "settings.json"},
		{name: "codeowners", pr: func(p *PRState) { p.ChangedFiles, p.Files = 1, []string{"docs/CODEOWNERS"} }, checks: okChecks(), action: ActionMerge, owner: "CODEOWNERS", session: "CODEOWNERS"},
		{name: "rename out of .github", pr: func(p *PRState) { p.ChangedFiles, p.Files = 1, []string{"ci.yml", ".github/ci.yml"} }, checks: okChecks(), action: ActionMerge, session: ".github/ci.yml"},
		{name: "too many files", pr: func(p *PRState) { p.ChangedFiles = MaxPRFiles + 1 }, checks: okChecks(), action: ActionBlock, reason: "more than the 300"},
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
			assert.Contains(t, d.Session, tc.session)
			assert.Equal(t, tc.session != "", d.Session != "")
			assert.Contains(t, d.Owner, tc.owner)
			assert.Equal(t, tc.owner != "", d.Owner != "")
		})
	}
}
