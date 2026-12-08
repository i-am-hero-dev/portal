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

	"iamhero.dev/pkg/guardpaths"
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
}

// PRState is a pull request as GitHub reports it now.
type PRState struct {
	Open           bool
	Merged         bool
	Draft          bool
	MergeableState string
	HeadSHA        string
	HeadRef        string
	// ChangedFiles is how many files GitHub says the PR changes; Files are
	// their paths as far as they were read (HERO-263). The adapter reads at
	// most MaxPRFiles: a PR with more is blocked rather than judged on a part.
	ChangedFiles int
	Files        []string
}

// Check is one check run on the head commit.
type Check struct {
	Name       string
	Status     string
	Conclusion string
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

// EvaluateRemote judges GitHub's current state of the PR and its checks.
// total is how many check runs GitHub has for the head (checks may be only
// the first MaxChecks of them).
func EvaluateRemote(f *Facts, pr PRState, checks []Check, total int) Decision {
	switch {
	case pr.Merged || !pr.Open:
		return Decision{Action: ActionIgnore, Reason: "the PR is already closed"}
	case pr.HeadSHA != f.TriggerSHA:
		return Decision{Action: ActionIgnore, Reason: "the check run is for an older commit than the PR head"}
	case pr.HeadRef != "hero/"+f.TaskKey:
		return Decision{Action: ActionBlock, Reason: "PR head branch " + pr.HeadRef + " is not the run's branch hero/" + f.TaskKey}
	case pr.ChangedFiles > MaxPRFiles:
		return Decision{Action: ActionBlock, Reason: fmt.Sprintf("the PR changes %d files, more than the %d the gate lists", pr.ChangedFiles, MaxPRFiles)}
	case len(pr.Files) < pr.ChangedFiles:
		return Decision{Action: ActionBlock, Reason: "the PR's changed files could not all be listed"}
	case len(guardpaths.Filter(pr.Files)) > 0:
		return Decision{Action: ActionBlock, Reason: "the PR changes " + strings.Join(firstN(guardpaths.Filter(pr.Files), 3), ", ") + " (CI, recipe, agent settings or CODEOWNERS): read and merge it yourself"}
	case f.PushedSHA == "":
		return Decision{Action: ActionBlock, Reason: "no push of the run's branch was recorded, so its last pushed commit is unknown"}
	case pr.HeadSHA != f.PushedSHA:
		return Decision{Action: ActionBlock, Reason: "PR head " + short(pr.HeadSHA) + " is not the run's last pushed commit " + short(f.PushedSHA)}
	case len(checks) == 0:
		return Decision{Action: ActionBlock, Reason: "no checks reported on the head commit"}
	case total > len(checks) || len(checks) > MaxChecks:
		return Decision{Action: ActionBlock, Reason: fmt.Sprintf("the head commit has %d checks, more than the %d read", total, MaxChecks)}
	}
	if d, done := judgeChecks(checks); done {
		return d
	}
	if d, bad := judgeRequired(f.RequiredChecks, checks); bad {
		return d
	}
	switch {
	case pr.Draft:
		return Decision{Action: ActionBlock, Reason: "the PR is a draft"}
	case pr.MergeableState == "unknown" || pr.MergeableState == "":
		return Decision{Action: ActionWait, Reason: "GitHub is still computing whether the PR is mergeable"}
	case pr.MergeableState != "clean":
		return Decision{Action: ActionBlock, Reason: "the PR is not mergeable (GitHub says " + pr.MergeableState + ")"}
	}
	return Decision{Action: ActionMerge, Passed: len(checks)}
}

// judgeChecks: a failed check wins over a pending one (tell the owner at
// once); then pending waits; then any other non-success blocks. done is
// false when every check succeeded.
func judgeChecks(checks []Check) (d Decision, done bool) {
	pending := 0
	var other *Check
	for i := range checks {
		c := &checks[i]
		switch {
		case c.Status != "completed":
			pending++
		case slices.Contains(failing, c.Conclusion):
			return Decision{Action: ActionFail, Check: c.Name, Reason: "check " + c.Name + " " + c.Conclusion}, true
		case c.Conclusion != "success" && other == nil:
			other = c
		}
	}
	switch {
	case pending > 0:
		return Decision{Action: ActionWait, Reason: fmt.Sprintf("%d checks are still running", pending)}, true
	case other != nil:
		return Decision{Action: ActionBlock, Reason: "check " + other.Name + " concluded " + other.Conclusion + ", not success"}, true
	}
	return Decision{}, false
}

// short is the first 7 characters of a sha.
func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
