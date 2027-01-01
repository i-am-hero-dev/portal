package tasktier

import "strings"

// Diff is what a caller read of a task's changes, before the classifier runs.
type Diff struct {
	// Files are every changed path of every repo of the task, both names of a
	// rename and deleted files included. Only meaningful when Unavailable is "".
	Files []string
	// SHAs are the head commits the diff was read at, one per repo.
	SHAs []string
	// Unavailable says why the diff could not be read in full ("" = it was):
	// GitHub down, too many files to list, a repo of the task not readable.
	// It is never read as an empty diff.
	Unavailable string
	// NoCode: the task has no commits and no PR, so there is nothing to
	// classify (state not_applicable).
	NoCode bool
}

// Verdict is the tier gate's answer for a merge.
type Verdict struct {
	// GatesOn: the project's switch is on and the task has a tier (a repo).
	// When false the merge is judged as before tiers existed.
	GatesOn bool
	// Wait is why the tier cannot be judged yet: the tier file is about to be
	// read. Nothing was recorded; the merge is judged again after that read.
	Wait string
	// Overdue: that read takes longer than it should, so the wait is worth
	// telling to a person.
	Overdue bool
	// Hold is the reason the tier holds the merge; "" = the tier allows it.
	Hold string
	// Session is why iamhero does not merge it by itself although nothing is wrong:
	// the tier has auto-merge off. A session merges it after the ok.
	Session string
	// Checks are what the effective tiers ask for before the merge, see Tier.Checks.
	// Only set when the tier neither waits nor holds.
	Checks []string
}

// HoldPrefix starts every reason with which the tier gates hold a merge.
// The reason is stored on the delivery record, so the "waiting on you" block
// can tell a tier hold from any other not-merged reason by this text.
const HoldPrefix = "tier gates hold it"

// WaitPrefix starts the reason of a merge that waits for another PR of the
// task to appear. It is not a hold: nothing is wrong with the PR, and the
// owner has nothing to do.
const WaitPrefix = "tier gates wait"

// FileWaitPrefix starts the reason of a merge that waits for the repo's tier
// file to be read. The end of that read wakes the PRs stored with it.
const FileWaitPrefix = "waiting for the tier file"

// UnavailableMark is the text the auto-merge activity appends to its own
// "files could not all be listed" block when the tier gates are on.
const UnavailableMark = "tier gates: the actual tier is unavailable"

// IsTierHold reports whether a stored auto-merge reason is a hold by the tier
// gates (rather than CI, mergeability or the older rules).
func IsTierHold(reason string) bool {
	return strings.HasPrefix(reason, HoldPrefix) || strings.Contains(reason, UnavailableMark)
}
