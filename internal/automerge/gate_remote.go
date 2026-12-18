package automerge

import (
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/pkg/guardpaths"
)

// EvaluateRemote judges GitHub's current state of the PR and its checks.
// total is how many check runs GitHub has for the head (checks may be only
// the first MaxChecks of them).
func EvaluateRemote(f *Facts, pr *PRState, checks []Check, total int) Decision {
	switch {
	case pr.Merged || !pr.Open:
		return Decision{Action: ActionIgnore, Reason: "the PR is already closed"}
	case pr.HeadSHA != f.TriggerSHA:
		return Decision{Action: ActionIgnore, Reason: "the check run is for an older commit than the PR head"}
	case pr.HeadRef != "hero/"+f.TaskKey:
		return Decision{Action: ActionBlock, Reason: "PR head branch " + pr.HeadRef + " is not the run's branch hero/" + f.TaskKey}
	case pr.DefaultBranch == "" || pr.BaseRef != pr.DefaultBranch:
		return Decision{Action: ActionBlock, Reason: "the PR does not target the repo's default branch (" + pr.BaseRef + ")"}
	case !strings.EqualFold(pr.HeadRepo, f.Repo) || !strings.EqualFold(pr.BaseRepo, f.Repo):
		return Decision{Action: ActionBlock, Reason: "the PR's head or base repo is not " + f.Repo + " (a fork?)"}
	case pr.ChangedFiles > MaxPRFiles:
		return Decision{Action: ActionBlock, Reason: fmt.Sprintf("the PR changes %d files, more than the %d the gate lists", pr.ChangedFiles, MaxPRFiles)}
	case pr.ListingIncomplete():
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
	if !f.anyTrusted(checks) {
		return Decision{Action: ActionBlock, Reason: "no check on the head commit comes from an allowed GitHub App"}
	}
	if d, bad := judgeRequired(f, checks); bad {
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
