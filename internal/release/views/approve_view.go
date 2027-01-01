package views

import (
	"slices"

	"iamhero.dev/internal/release"
)

// CoversField of the Approve form is what the question before it named: the task's
// work up to the commit, or the commit alone. The server refuses when it changed.
const (
	CoversField  = "covers"
	CoversTask   = "task"
	CoversCommit = "commit"
)

func covers(taskKey string, s *release.Standing) string {
	if s.TakesTask(taskKey) {
		return CoversTask
	}
	return CoversCommit
}

// approveQuestion says what the approval lets ship.
func approveQuestion(taskKey string, s *release.Standing) string {
	sha := s.Commit.ShortSHA()
	if !s.TakesTask(taskKey) {
		return "Approve " + sha + " alone? No earlier commit is approved with it. While one that it is built on is held, this one cannot ship either."
	}
	q := "Approve " + sha + " and"
	freed := s.Freed(taskKey)
	if freed != nil {
		q = sha + " is approved already. Also approve"
	}
	q += " the earlier commits of " + taskKey + " that it is built on? They may then ship without an ok review, even those a review sent back."
	if freed != nil && freed.After != nil {
		q += " " + sha + " will still wait for " + freed.After.ShortSHA() + ", which this does not approve."
	}
	if len(s.Tasks) > 1 {
		q += " Earlier commits of its other tasks are not approved."
	}
	return q
}

// canApprove: an approval would lift what holds the commit, also when an agent gave an older
// one and a later review sent the commit back. Or it is approved, and an
// approval of the task here would free the earlier commits.
func canApprove(taskKey string, s *release.Standing) bool {
	return !s.MayShip && s.Block != nil && s.Block.Approvable() || s.Freed(taskKey) != nil
}

const approveEarlier = "Approve earlier work too"

func approveLabel(taskKey string, s *release.Standing) string {
	if s.Freed(taskKey) != nil {
		return approveEarlier
	}
	if s.Approval != nil {
		return "Approve again"
	}
	return "Approve"
}

// approveOnce tells which Approve is enough when several commits of the task are
// held, "" when only one is. An approval covers what its commit is built on, so one
// is enough only when it is built on all the others, and none is of two tasks.
func (v *TaskView) approveOnce(waiting []*release.Standing) string {
	var newest *release.Standing
	var held []*release.Standing
	for _, s := range waiting {
		if !canApprove(v.TaskKey, s) {
			continue
		}
		if held = append(held, s); newest == nil && s.TakesTask(v.TaskKey) {
			newest = s
		}
	}
	if len(held) < 2 || newest == nil {
		return ""
	}
	press := approveLabel(v.TaskKey, newest) + " at " + newest.Commit.ShortSHA()
	covered := v.State.ApprovalCovers(v.TaskKey, newest.Commit.SHA)
	for _, s := range held {
		if s.Block == nil { // approved itself
			continue
		}
		if s != newest && (len(s.Tasks) > 1 || !slices.Contains(covered, s.Commit.SHA)) {
			return press + " covers only the commits of " + v.TaskKey + " that it is built on. After pressing it, any row that still has Approve needs its own."
		}
	}
	if newest.Freed(v.TaskKey) != nil {
		return "" // the button says it
	}
	return press + " covers the earlier ones of " + v.TaskKey + " too."
}
