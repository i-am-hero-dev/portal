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
	"time"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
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
	// ActionFail: a check failed or the PR has a conflict; never merge, the task
	// goes back to work.
	ActionFail Action = "fail"
	// ActionIgnore: not ours to act on (setting off, PR already closed, a
	// check run of an older commit). Silent.
	ActionIgnore Action = "ignore"
	// ActionStartCI: all that is missing are the checks, which start by a label once
	// the review lets the head merge.
	ActionStartCI Action = "start_ci"
	// ActionRerun: a check was cut off before it had a result; it runs once more.
	ActionRerun Action = "rerun"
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
	Built []model.HandBuild // started builds that the owner asked for on the head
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
	// Reran are the checks of the head that were cut off and run again: the second run counts.
	Reran []model.Rerun
	// labelled is when iamhero first asked for the checks of this head by the label, zero = never.
	labelled time.Time
	// runs are those on the head; read for a red check, or a green one of the label's name.
	runs headRuns
	// LastTry: no look comes after this one, so what cannot be read now is a blocker.
	LastTry bool
	// Now is when the checks are judged.
	Now time.Time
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
	// BaseSHA is the commit of BaseRef that GitHub compares the head with.
	BaseSHA            string
	BaseRepo, HeadRepo string
	// MergeSHA is the commit the merge made; empty until the PR is merged.
	MergeSHA string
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
	// OwnerMerges are the repo's own paths that iamhero does not merge by itself, as its
	// default branch has them; RulesProblem says why they cannot be told.
	OwnerMerges  []string
	RulesProblem string
	// CI says which label starts the checks of the repo; Labels are those on the PR.
	CI     prpolicy.CI
	Labels []string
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
	// ID is the check run, for GitHub Actions also the job, and URL its page. 0 = unknown.
	ID  int64
	URL string
	// Suite is the check suite: one per workflow run.
	Suite      int64
	Name       string
	Status     string
	Conclusion string
	// AppID is the GitHub App that made the run (0 = unknown).
	AppID int64
	// StartedAt and CompletedAt are zero when GitHub does not tell.
	StartedAt, CompletedAt time.Time
}

// pushWait is why a head is not merged yet that is not the last recorded push of the
// run's branch. The events of one push come in any order, late or not at all, and the
// record is put right by a read of GitHub that each of them asks for (package prheads).
// So this is no verdict: the workflow looks again, with the budget of mergeWait. A
// correction that takes longer has the pull request judged again by itself.
const pushWait = "the record does not have this head as the last push of the run's branch yet"

// MaxChecks is how many check runs the gate reads; more is refused.
const MaxChecks = 100

// MaxPRFiles is how many changed files of a PR the gate lists, page by page; a
// bigger PR is blocked.
const MaxPRFiles = 300

// Decision is the gate's answer.
type Decision struct {
	Action Action
	Reason string
	// Check names the failed check for ActionFail.
	Check string
	// Conflict: ActionFail because the PR conflicts with its base branch.
	Conflict bool
	// Fix is what an ActionFail asks of the author when it is about neither a conflict nor a
	// red check.
	Fix string
	// run is the check run with the fault, 0 when its app does not count. said is what it
	// says of itself, added to the advice.
	run  int64
	said string
	// Quiet: a wait that is normally over in seconds; recorded, not commented.
	Quiet bool
	// Passed counts the successful checks for ActionMerge.
	Passed int
	// Owner is why this ActionMerge needs the permission of the owner too, "" when it does
	// not. It comes before Session.
	Owner string
	// Session is why iamhero leaves this ActionMerge to a session, "" when it merges.
	Session string
	// Rerun is the check that ActionRerun runs once more, seen what was recorded of it.
	Rerun, seen *model.Rerun
	// Blocker: the task is told with a comment of that type.
	Blocker bool
	// needsOK: it is about the start of the checks, which only an ok asks for, so it is said
	// only while reviews is still the version, also under a hold, which stops only the merge.
	needsOK bool
	// finishing: the task was moved for it by a try before, only the comment is left.
	finishing bool
	// pull: it is about the pull request itself and not about its checks.
	pull bool
	// tierOn: the tier gates of the project are on. tierChecks is what the tier asks for before
	// the merge, and proof how the scenarios were judged by, nil when the tier asks for none.
	tierOn     bool
	tierChecks []string
	proof      *taskmodel.HeadChecks
	// reviews is Reviews.Version as it was before the reviews let the head merge.
	reviews string
	// headOK: a review said ok to the head; what still holds it is the reviews of the tier.
	headOK bool
}

// failing are the conclusions that mean "the check found a problem" (or never
// finished its job): they send the task back. Anything else that is not
// success (neutral, skipped) blocks the merge without blaming the work.
var failing = []string{"failure", "timed_out", "cancelled", "action_required", "stale", "startup_failure"}

// Evaluate judges what the hub knows without GitHub: the setting, the repo,
// and that the PR is one iamhero or a run of the task opened. It returns
// ActionProceed when GitHub's state must be read next.
func Evaluate(f *Facts) Decision {
	switch {
	case !f.Enabled:
		return Decision{Action: ActionIgnore, Reason: "auto-merge is off for this project"}
	case !slices.Contains(f.ProjectRepos, strings.ToLower(f.Repo)):
		return Decision{Action: ActionBlock, Reason: "repo " + f.Repo + " is not one of the project's repos"}
	case !f.recorded():
		return Decision{Action: ActionBlock, Reason: fmt.Sprintf("PR #%d was opened neither by iamhero for this task (open_pr) nor by a run of it", f.Number)}
	}
	return Decision{Action: ActionProceed}
}

// recorded: this very PR is on record (repo, number and URL agree), opened by a run
// of the task or by iamhero when a session asked for it.
func (f *Facts) recorded() bool {
	for _, p := range f.RunPRs {
		if strings.EqualFold(p.Repo, f.Repo) && p.Number == f.Number && strings.EqualFold(p.URL, fmt.Sprintf("https://github.com/%s/pull/%d", p.Repo, p.Number)) {
			return true
		}
	}
	return false
}
