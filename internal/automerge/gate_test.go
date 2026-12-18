package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	sha1 = "1111111111111111111111111111111111111111"
	sha2 = "2222222222222222222222222222222222222222"
)

// okFacts is a PR that passes the local gate.
func okFacts() Facts {
	return Facts{
		Enabled: true, ProjectRepos: []string{"tggo/iamhero.dev"}, Repo: "tggo/iamhero.dev", Number: 7, TriggerSHA: sha1,
		TaskKey: "HERO-9", PushedSHA: sha1,
		RunPRs: []RunPR{{Repo: "tggo/iamhero.dev", Number: 7, URL: "https://github.com/tggo/iamhero.dev/pull/7"}},
	}
}

func TestEvaluate_EveryLocalConditionFalseDoesNotProceed(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Facts)
		action Action
		reason string
	}{
		{"all hold", func(*Facts) {}, ActionProceed, ""},
		{"setting off", func(f *Facts) { f.Enabled = false }, ActionIgnore, "auto-merge is off for this project"},
		{"repo not the project's", func(f *Facts) { f.ProjectRepos = []string{"tggo/other"} }, ActionBlock, "is not one of the project's repos"},
		{"project without repos", func(f *Facts) { f.ProjectRepos = nil }, ActionBlock, "is not one of the project's repos"},
		{"no run recorded a PR", func(f *Facts) { f.RunPRs = nil }, ActionBlock, "PR #7 was not opened by a run of this project"},
		{"run recorded another number", func(f *Facts) { f.RunPRs[0].Number = 8 }, ActionBlock, "was not opened by a run"},
		{"run recorded another repo", func(f *Facts) { f.RunPRs[0].Repo = "tggo/other" }, ActionBlock, "was not opened by a run"},
		{"run url is not the PR's", func(f *Facts) { f.RunPRs[0].URL = "https://github.com/tggo/iamhero.dev/pull/70" }, ActionBlock, "was not opened by a run"},
		{"repo case differs only", func(f *Facts) { f.Repo = "TgGo/Iamhero.dev" }, ActionProceed, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := okFacts()
			tc.mutate(&f)
			d := Evaluate(&f)
			assert.Equal(t, tc.action, d.Action)
			assert.Contains(t, d.Reason, tc.reason)
		})
	}
}

func okChecks() []Check {
	return []Check{{Name: "test", Status: "completed", Conclusion: "success", AppID: GitHubActionsAppID}, {Name: "lint", Status: "completed", Conclusion: "success", AppID: GitHubActionsAppID}}
}

func okPR() PRState {
	return PRState{Open: true, MergeableState: "clean", HeadSHA: sha1, HeadRef: "hero/HERO-9",
		BaseRef: "main", DefaultBranch: "main", BaseRepo: "tggo/iamhero.dev", HeadRepo: "tggo/iamhero.dev"}
}

func TestEvaluateRemote_EveryConditionFalseDoesNotMerge(t *testing.T) {
	tests := []struct {
		name   string
		pr     func(*PRState)
		facts  func(*Facts)
		checks []Check
		total  int // zero means len(checks)
		action Action
		reason string
		check  string
	}{
		{name: "all hold", checks: okChecks(), action: ActionMerge},
		{name: "PR merged already", pr: func(p *PRState) { p.Merged = true }, checks: okChecks(), action: ActionIgnore, reason: "already closed"},
		{name: "PR closed", pr: func(p *PRState) { p.Open = false }, checks: okChecks(), action: ActionIgnore, reason: "already closed"},
		{name: "event for an older commit", pr: func(p *PRState) { p.HeadSHA = sha2 }, checks: okChecks(), action: ActionIgnore, reason: "older commit"},
		{name: "head branch is not the run's", pr: func(p *PRState) { p.HeadRef = "feature/x" }, checks: okChecks(), action: ActionBlock, reason: "is not the run's branch hero/HERO-9"},
		// HERO-343
		{name: "base is not the default branch", pr: func(p *PRState) { p.BaseRef = "release" }, checks: okChecks(), action: ActionBlock, reason: "default branch"},
		{name: "head is from a fork", pr: func(p *PRState) { p.HeadRepo = "evil/iamhero.dev" }, checks: okChecks(), action: ActionBlock, reason: "a fork"},
		{name: "only a foreign app's green check", checks: []Check{{Name: "test", Status: "completed", Conclusion: "success", AppID: 999}}, action: ActionBlock, reason: "allowed GitHub App"},
		{name: "required check made by a foreign app", facts: func(f *Facts) { f.RequiredChecks = []string{"e2e"} }, checks: append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "success", AppID: 999}), action: ActionBlock, reason: "required check"},
		{name: "foreign app's failure still fails", checks: append(okChecks(), Check{Name: "x", Status: "completed", Conclusion: "failure", AppID: 999}), action: ActionFail, check: "x"},
		{name: "owner-allowed app counts", facts: func(f *Facts) { f.CIApps = []int64{42} }, checks: []Check{{Name: "test", Status: "completed", Conclusion: "success", AppID: 42}, {Name: "lint", Status: "completed", Conclusion: "success", AppID: 42}}, action: ActionMerge},
		{name: "no push recorded", facts: func(f *Facts) { f.PushedSHA = "" }, checks: okChecks(), action: ActionBlock, reason: "last pushed commit is unknown"},
		{name: "head is not the last pushed sha", facts: func(f *Facts) { f.PushedSHA = sha2 }, checks: okChecks(), action: ActionBlock, reason: "is not the run's last pushed commit 2222222"},
		{name: "no checks", checks: nil, action: ActionBlock, reason: "no checks reported"},
		{name: "more checks than read", checks: okChecks(), total: 150, action: ActionBlock, reason: "150 checks"},
		{name: "a check failed", checks: append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "failure"}), action: ActionFail, reason: "check e2e failure", check: "e2e"},
		{name: "a check timed out", checks: []Check{{Name: "e2e", Status: "completed", Conclusion: "timed_out"}}, action: ActionFail, check: "e2e"},
		{name: "a check was cancelled", checks: []Check{{Name: "e2e", Status: "completed", Conclusion: "cancelled"}}, action: ActionFail, check: "e2e"},
		{name: "failure wins over pending", checks: []Check{{Name: "a", Status: "in_progress"}, {Name: "b", Status: "completed", Conclusion: "failure"}}, action: ActionFail, check: "b"},
		{name: "a check is pending", checks: append(okChecks(), Check{Name: "e2e", Status: "in_progress"}), action: ActionWait, reason: "1 checks are still running"},
		{name: "a check is queued", checks: append(okChecks(), Check{Name: "e2e", Status: "queued"}), action: ActionWait},
		{name: "a check was skipped", checks: append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "skipped"}), action: ActionBlock, reason: "check e2e concluded skipped, not success"},
		{name: "a check is neutral", checks: append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "neutral"}), action: ActionBlock, reason: "neutral"},
		{name: "PR is a draft", pr: func(p *PRState) { p.Draft = true; p.MergeableState = "draft" }, checks: okChecks(), action: ActionBlock, reason: "draft"},
		{name: "mergeable state unknown", pr: func(p *PRState) { p.MergeableState = "unknown" }, checks: okChecks(), action: ActionWait, reason: "still computing"},
		{name: "mergeable state empty", pr: func(p *PRState) { p.MergeableState = "" }, checks: okChecks(), action: ActionWait},
		{name: "conflicts", pr: func(p *PRState) { p.MergeableState = "dirty" }, checks: okChecks(), action: ActionBlock, reason: "GitHub says dirty"},
		{name: "blocked by protection", pr: func(p *PRState) { p.MergeableState = "blocked" }, checks: okChecks(), action: ActionBlock, reason: "GitHub says blocked"},
		{name: "behind base", pr: func(p *PRState) { p.MergeableState = "behind" }, checks: okChecks(), action: ActionBlock, reason: "GitHub says behind"},
		{name: "unstable", pr: func(p *PRState) { p.MergeableState = "unstable" }, checks: okChecks(), action: ActionBlock, reason: "GitHub says unstable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, pr := okFacts(), okPR()
			if tc.pr != nil {
				tc.pr(&pr)
			}
			if tc.facts != nil {
				tc.facts(&f)
			}
			total := tc.total
			if total == 0 {
				total = len(tc.checks)
			}
			d := EvaluateRemote(&f, &pr, tc.checks, total)
			assert.Equal(t, tc.action, d.Action)
			assert.Contains(t, d.Reason, tc.reason)
			assert.Equal(t, tc.check, d.Check)
			if tc.action == ActionMerge {
				assert.Equal(t, 2, d.Passed)
			}
		})
	}
}
