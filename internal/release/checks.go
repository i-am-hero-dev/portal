package release

import (
	"slices"

	"iamhero.dev/internal/release/model"
)

// notGreen says which required check has not succeeded, "" when all have. A
// check that is missing, runs or was cancelled is "not known", and that is not
// green either. head is the commit whose checks count for c, "" for its own, see PullHeads.
func notGreen(f *Facts, c *model.Commit, head string) string {
	if len(f.Checks) == 0 {
		return "the project does not say which checks main must pass"
	}
	if why := checksUnread(f.Line, c, head); why != "" {
		return why
	}
	where := ""
	if head != "" {
		where = " on the last commit of its pull request"
	}
	for _, name := range f.Checks {
		if state := checkState(c.Checks, name); state != "" {
			return name + " " + state + where
		}
	}
	return ""
}

// checksUnread says why the stored checks of a commit do not tell how it stands,
// "" when they do.
func checksUnread(l *model.Line, c *model.Commit, head string) string {
	switch {
	case !c.ChecksRead:
		return "the checks are not read from GitHub yet"
	case c.ChecksOf != head && head != "":
		return "the checks of its pull request are not read from GitHub yet"
	case c.ChecksOf != head:
		return "its own checks are not read from GitHub yet"
	case l.CheckedSince(c), l.NotesLostSince(c):
		return "a check may have finished again, its result is not read from GitHub yet"
	case l.RequiredSince(c):
		return "a check became required, its result is not read from GitHub yet"
	}
	return ""
}

const statusCompleted = "completed"

// What checkState says of a check that failed and of one that runs.
const (
	stateFailed = "failed"
	stateRuns   = "has not finished"
)

const conclusionSuccess = "success"

// notAFailure are conclusions that say nothing about the code.
var notAFailure = []string{"cancelled", "skipped", "neutral", "stale"}

// checkState is "" when the check succeeded. One commit can have several runs of
// a name: one that failed or still runs is not outvoted by another that passed.
func checkState(have []model.Check, name string) string {
	state := "did not run"
	passed, running := false, false
	for i := range have {
		c := &have[i]
		switch {
		case c.Name != name:
		case c.Status != statusCompleted:
			running = true
		case c.Conclusion == conclusionSuccess:
			passed = true
		case slices.Contains(notAFailure, c.Conclusion):
			state = "was " + c.Conclusion
		default:
			return stateFailed
		}
	}
	switch {
	case running:
		return stateRuns
	case passed:
		return ""
	}
	return state
}
