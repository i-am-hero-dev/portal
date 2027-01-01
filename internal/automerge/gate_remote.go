package automerge

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/pkg/taskkey"
)

// EvaluateRemote judges GitHub's current state of the PR and its checks.
// total is how many check runs GitHub has for the head (checks may be only
// the first MaxChecks of them).
func EvaluateRemote(f *Facts, pr *PRState, checks []Check, total int) Decision {
	if d, bad := judgePull(f, pr); bad {
		return d
	}
	switch {
	case len(checks) == 0 && pr.RulesProblem != "": // nobody can tell how its checks start
		return Decision{Action: ActionBlock, Reason: "no checks reported on the head commit: " + pr.RulesProblem}
	case len(checks) == 0 && !pr.CI.ByLabel():
		return Decision{Action: ActionBlock, Reason: "no checks reported on the head commit"}
	case total > len(checks) || len(checks) > MaxChecks:
		return Decision{Action: ActionBlock, Reason: fmt.Sprintf("the head commit has %d checks, more than the %d read", total, MaxChecks)}
	}
	checks = f.counted(pr, checks)
	if d, done := judgeChecks(checks, f.Now); done {
		return d
	}
	if pr.CI.ByLabel() {
		if d, done := f.labelCheck(pr, checks); done {
			return d
		}
	}
	if !f.anyTrusted(checks) {
		return Decision{Action: ActionBlock, Reason: "no check on the head commit comes from an allowed GitHub App"}
	}
	if d, bad := judgeRequired(f, checks); bad {
		return d
	}
	switch {
	case pr.Draft:
		return Decision{Action: ActionBlock, pull: true, Reason: "the PR is a draft"}
	case pr.computing():
		return Decision{Action: ActionWait, pull: true, Reason: mergeableWait}
	case pr.MergeableState != "clean":
		return Decision{Action: ActionBlock, pull: true, Reason: "the PR is not mergeable (GitHub says " + pr.MergeableState + ")"}
	}
	return Decision{Action: ActionMerge, Passed: len(checks), Owner: pr.ownerMerges(), Session: pr.sessionMerges()}
}

// judgePull judges the pull request itself, before its checks: bad is false when nothing of
// it is in the way.
func judgePull(f *Facts, pr *PRState) (d Decision, bad bool) {
	switch {
	case pr.Merged || !pr.Open:
		return Decision{pull: true, Action: ActionIgnore, Reason: "the PR is already closed"}, true
	case pr.HeadSHA != f.TriggerSHA:
		return Decision{pull: true, Action: ActionIgnore, Reason: "the check run is for an older commit than the PR head"}, true
	case pr.HeadRef != taskkey.Branch(f.TaskKey):
		return Decision{pull: true, Action: ActionBlock, Reason: "PR head branch " + pr.HeadRef + " is not the task's branch " + taskkey.Branch(f.TaskKey)}, true
	case pr.DefaultBranch == "" || pr.BaseRef != pr.DefaultBranch:
		return Decision{pull: true, Action: ActionBlock, Reason: "the PR does not target the repo's default branch (" + pr.BaseRef + ")"}, true
	case !strings.EqualFold(pr.HeadRepo, f.Repo) || !strings.EqualFold(pr.BaseRepo, f.Repo):
		return Decision{pull: true, Action: ActionBlock, Reason: "the PR's head or base repo is not " + f.Repo + " (a fork?)"}, true
	case pr.ChangedFiles > MaxPRFiles:
		return Decision{pull: true, Action: ActionBlock, Reason: fmt.Sprintf("the PR changes %d files, more than the %d the gate lists", pr.ChangedFiles, MaxPRFiles) + pr.checksByHand()}, true
	case pr.ListingIncomplete():
		return Decision{pull: true, Action: ActionBlock, Reason: "the PR's changed files could not all be listed"}, true
	case pr.HeadSHA != f.PushedSHA: // also when none is recorded
		return Decision{pull: true, Action: ActionWait, Reason: pushWait}, true
	case pr.MergeableState == "dirty": // before the checks: GitHub starts none on a conflict
		return Decision{pull: true, Action: ActionFail, Conflict: true, Reason: "the PR conflicts with " + pr.BaseRef}, true
	}
	return Decision{}, false
}

// checksByHand says who starts the checks of a pull request that iamhero does not judge. ""
// when they start by themselves. The orchestrator gets the reason only while it is plain words
// of at most 200 characters, with the tier mark behind it: so it is short.
func (p *PRState) checksByHand() string {
	if !p.CI.ByLabel() {
		return ""
	}
	label := p.CI.Label
	if len(label) > maxNamedLabel || !plainLabel.MatchString(label) {
		label = "of " + prpolicy.CIPath
	}
	return ". No CI by itself: a person adds label " + label + " after the ok, off first if on"
}

const maxNamedLabel = 25

var plainLabel = regexp.MustCompile(`^[A-Za-z0-9_./#:-]+$`)

// mergeableWait: GitHub does not know yet whether there is a conflict.
const mergeableWait = "GitHub is still computing whether the PR is mergeable"

func (p *PRState) computing() bool { return p.MergeableState == "unknown" || p.MergeableState == "" }

// judgeChecks: a failed check wins over a pending one (tell the owner at
// once), but one that was cancelled just now waits for its newer run; then pending
// waits; then any other non-success blocks. done is
// false when every check succeeded.
func judgeChecks(checks []Check, now time.Time) (d Decision, done bool) {
	var pending []string
	var cancelled, other *Check
	for i := range checks {
		c := &checks[i]
		switch {
		case c.Status != "completed":
			pending = append(pending, c.Name)
		case c.cancelled():
			cancelled = c
		case slices.Contains(failing, c.Conclusion):
			return Decision{Action: ActionFail, Check: c.Name, Reason: "check " + c.Name + " " + c.Conclusion}, true
		case c.Conclusion != "success" && other == nil:
			other = c
		}
	}
	switch {
	case cancelled != nil && justCancelled(checks, now):
		return Decision{Action: ActionWait, Reason: cancelWait}, true
	case cancelled != nil:
		return Decision{Action: ActionFail, Check: cancelled.Name, Reason: "check " + cancelled.Name + " was cancelled and no newer run replaced it"}, true
	case len(pending) > 0:
		return Decision{Action: ActionWait, Reason: stillRun(pending)}, true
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

// built: every check of the head is green, the one that the label starts included. Whether
// GitHub would merge the pull request now is another question.
func (f *Facts) built(pr *PRState, checks []Check) bool {
	if !pr.CI.ByLabel() {
		return false
	}
	counted := f.counted(pr, checks)
	_, red := judgeChecks(counted, f.Now)
	_, missing := f.labelCheck(pr, counted)
	return !red && !missing
}
