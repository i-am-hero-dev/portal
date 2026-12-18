// Package automerge is full autonomy for agent PRs (HERO-171), OFF by
// default: when a project opts in, a PR opened by one of its agent runs is
// squash-merged by the GitHub App once every check on its head commit passed.
//
// gate.go is the whole decision, as pure functions of facts: no I/O, so each
// condition has a table test and a reviewer can read the rules in one place.
// activity.go gathers the facts and acts on the decision.
package automerge

import (
	"fmt"
	"slices"
	"strings"
)

// Action is what the gate says to do.
type Action string

const (
	// ActionProceed: the local facts pass, GitHub's state must be read next.
	ActionProceed Action = "proceed"
	// ActionMerge: every condition holds; merge now.
	ActionMerge Action = "merge"
	// ActionWait: not yet (a check is pending, GitHub is still computing
	// mergeable_state). Nothing is said to the owner; the next completed
	// check run, or the workflow's own retry, looks again.
	ActionWait Action = "wait"
	// ActionBlock: never merge this head as it is; Reason says why, and the
	// owner is told once per head sha.
	ActionBlock Action = "block"
	// ActionFail: a check failed; never merge, the task goes back to work.
	ActionFail Action = "fail"
	// ActionIgnore: not ours to act on (setting off, PR already closed, a
	// check run of an older commit). Silent.
	ActionIgnore Action = "ignore"
)

// RunPR is a PR a run of this project recorded when it delivered its branch
// (runner PR delivery, HERO-170).
type RunPR struct {
	Repo   string // owner/name
	Number int
	URL    string
}

// Facts are everything the gate knows before it asks GitHub.
type Facts struct {
	// Enabled is the project's "auto-merge agent PRs" setting.
	Enabled bool
	// ProjectRepos are the project's repos, lowercase owner/name.
	ProjectRepos []string
	// Repo, Number and TriggerSHA say which PR and head the event was about.
	Repo       string
	Number     int
	TriggerSHA string
	// TaskKey names the run's branch, hero/<KEY>.
	TaskKey string
	// RunPRs are the PRs recorded by runs of the task.
	RunPRs []RunPR
	// RequiredChecks are the check names the project requires on the head:
	// every one must be present and successful, not only "whatever ran".
	// Empty = no extra names (the checks that ran must still all pass).
	RequiredChecks []string
	// PushedSHA is the last commit GitHub reported pushed to the run's
	// branch in Repo ("" when no push was recorded).
	PushedSHA string
	// CIApps are the GitHub App ids whose check runs the gate believes
	// (HERO-343); empty = GitHub Actions only, like @ci evidence.
	CIApps []int64
}

// GitHubActionsAppID is GitHub's own Actions app, the default trusted source
// of check runs (the same default as @ci evidence, HERO-263).
const GitHubActionsAppID int64 = 15368

// trusts says whether a check run from this app may satisfy the gate.
func (f *Facts) trusts(appID int64) bool {
	if appID == 0 {
		return false
	}
	if len(f.CIApps) == 0 {
		return appID == GitHubActionsAppID
	}
	return slices.Contains(f.CIApps, appID)
}

// PRState is a pull request as GitHub reports it now.
type PRState struct {
	Open           bool
	Merged         bool
	Draft          bool
	MergeableState string
	HeadSHA        string
	HeadRef        string
	// BaseRef is the branch the PR merges into, DefaultBranch the repo's
	// default; BaseRepo and HeadRepo are owner/name of the target and of the
	// head's repo (a fork differs) (HERO-343).
	BaseRef, DefaultBranch string
	BaseRepo, HeadRepo     string
	// ChangedFiles is how many files GitHub says the PR changes; Files are
	// their paths as far as they were read (HERO-263). The adapter reads at
	// most MaxPRFiles: a PR with more is blocked rather than judged on a part.
	ChangedFiles int
	Files        []string
	// FileRecords is how many entries GitHub returned for the listing, before
	// a rename was expanded into two names: Files can be longer than that, and
	// a rename must not make up for a file that was not listed. 0 = the
	// adapter did not say, and len(Files) is used.
	FileRecords int
}

// ListingIncomplete reports whether the file list is not the whole diff. With
// the adapter's record count the check is exact: GitHub's changed_files and
// the listing come from two calls, and a count that differs either way means
// they were read at different revisions, so neither can be trusted. Without
// the count (an older adapter) names can only be too few.
func (p *PRState) ListingIncomplete() bool {
	if p.FileRecords > 0 {
		return p.FileRecords != p.ChangedFiles
	}
	return len(p.Files) < p.ChangedFiles
}

// Listed is how many changed files the listing covered.
func (p *PRState) Listed() int {
	if p.FileRecords > 0 {
		return p.FileRecords
	}
	return len(p.Files)
}

// Check is one check run on the head commit.
type Check struct {
	Name       string
	Status     string
	Conclusion string
	// AppID is the GitHub App that made the run (0 = unknown).
	AppID int64
}

// MaxChecks is how many check runs the gate reads; more is refused.
const MaxChecks = 100

// MaxPRFiles is how many changed files of a PR the gate lists; a bigger PR
// is blocked (HERO-263).
const MaxPRFiles = 100

// Decision is the gate's answer.
type Decision struct {
	Action Action
	Reason string
	// Check names the failed check for ActionFail.
	Check string
	// Passed counts the successful checks for ActionMerge.
	Passed int
}

// failing are the conclusions that mean "the check found a problem" (or never
// finished its job): they send the task back. Anything else that is not
// success (neutral, skipped) blocks the merge without blaming the work.
var failing = []string{"failure", "timed_out", "cancelled", "action_required", "stale", "startup_failure"}

// Evaluate judges what the hub knows without GitHub: the setting, the repo,
// and that the PR is one a run of this project recorded. It returns
// ActionProceed when GitHub's state must be read next.
func Evaluate(f *Facts) Decision {
	switch {
	case !f.Enabled:
		return Decision{Action: ActionIgnore, Reason: "auto-merge is off for this project"}
	case !slices.Contains(f.ProjectRepos, strings.ToLower(f.Repo)):
		return Decision{Action: ActionBlock, Reason: "repo " + f.Repo + " is not one of the project's repos"}
	case !f.recordedByRun():
		return Decision{Action: ActionBlock, Reason: fmt.Sprintf("PR #%d was not opened by a run of this project", f.Number)}
	}
	return Decision{Action: ActionProceed}
}

// recordedByRun: a run recorded this very PR (repo, number and URL agree).
func (f *Facts) recordedByRun() bool {
	for _, p := range f.RunPRs {
		if strings.EqualFold(p.Repo, f.Repo) && p.Number == f.Number && strings.EqualFold(p.URL, fmt.Sprintf("https://github.com/%s/pull/%d", p.Repo, p.Number)) {
			return true
		}
	}
	return false
}
