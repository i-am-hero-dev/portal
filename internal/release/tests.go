package release

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/errx"
)

// TestRun is one run of the workflow that tests the default branch.
type TestRun struct {
	SHA string
	Ref string // the name of the branch or tag it ran at
	// Dispatched: it was started by hand or by iamhero, not by a push.
	Dispatched bool
	// Nightly: a schedule started it, so every test runs.
	Nightly            bool
	Status, Conclusion string // as of a check
	// EndedAt is when it changed last: once it is completed, not before its end.
	EndedAt time.Time
}

// Tester runs the tests of a commit at GitHub.
type Tester interface {
	// TestRuns returns the runs of the workflow (a file name) at sha, and the
	// newest dispatched ones at any commit.
	TestRuns(ctx context.Context, tenantID string, projectID bson.ObjectID, repo, workflow, sha string) ([]TestRun, error)
	// StartTests puts the tag TestsTag(sha), unless it is there, and starts the
	// workflow at it: a workflow starts only at a branch or a tag. ErrTestsUnsure:
	// the answer was lost, the run may be there.
	StartTests(ctx context.Context, tenantID string, projectID bson.ObjectID, repo, workflow, sha string) error
	// RemoveTestsTag removes that tag; one that is gone is fine.
	RemoveTestsTag(ctx context.Context, tenantID string, projectID bson.ObjectID, repo, sha string) error
}

// ErrTestsUnsure: GitHub did not say whether it took the start of the tests.
var ErrTestsUnsure = errx.Conflict("the start of the tests is not confirmed")

// TestsTag is the tag at which iamhero starts the tests of a commit.
func TestsTag(sha string) string { return "ci/" + sha }

// Untested is the newest commit that waits only for its checks, when one of them
// did not run or was cancelled and none failed or still runs; nil = there is none.
// Those of a pull request are run there, not on the branch.
func Untested(st *State) *model.Commit {
	if st.Line == nil || st.Answer.Checks == nil {
		return nil
	}
	c := st.Answer.Checks.Commit
	if PullHeads(st.Line, st.Merges)[c.SHA] != "" || checksUnread(st.Line, c, "") != "" {
		return nil
	}
	missing := false
	for _, name := range st.Line.Checks {
		switch checkState(c.Checks, name) {
		case stateFailed, stateRuns:
			return nil
		case "":
		default:
			missing = true
		}
	}
	if !missing {
		return nil
	}
	return c
}

// OnlyPart reports whether the runs of c left out a required check: after a push the
// workflow takes results from a cache and skips the check that stands for all tests.
func OnlyPart(st *State, c *model.Commit) bool {
	return slices.ContainsFunc(st.Line.Checks, func(name string) bool {
		return checkState(c.Checks, name) != "" && slices.ContainsFunc(c.Checks, func(k model.Check) bool {
			return k.Name == name && k.Status == statusCompleted && k.Conclusion == "skipped"
		})
	})
}

// MayStartTests reports whether the tests of sha may be started. runs are as of
// Tester.TestRuns. Not while a dispatched run is unfinished: GitHub keeps one waiting
// run per group, so another would throw it out. Not when the commit had a
// dispatched run: one that was cancelled or failed is for a person or an agent.
// And only when its other runs all ended without a result.
func MayStartTests(runs []TestRun, sha string) bool {
	return !slices.ContainsFunc(runs, func(r TestRun) bool {
		if r.Status != statusCompleted {
			return r.Dispatched || r.SHA == sha
		}
		return r.SHA == sha && (r.Dispatched || !slices.Contains(notAFailure, r.Conclusion))
	})
}

// MayStartAllTests is MayStartTests for a commit whose runs left a required check out,
// as of OnlyPart. How the run of a push ends says nothing more then. One of the night
// or one that was dispatched may bring the check: while it works, and after its end
// until the checks were asked for again, at checksAt. When they still lack it, that run
// was a part too, such as one test by hand. A dispatched one that failed or was cancelled
// is for a person or an agent.
func MayStartAllTests(runs []TestRun, sha string, checksAt time.Time) bool {
	return !slices.ContainsFunc(runs, func(r TestRun) bool {
		switch {
		case r.Status != statusCompleted:
			return r.Dispatched || r.SHA == sha && r.Nightly
		case r.SHA != sha || !r.Dispatched && !r.Nightly:
			return false
		}
		return r.Dispatched && r.Conclusion != conclusionSuccess || !checksAt.After(r.EndedAt)
	})
}

// TestsBegan reports whether one of the runs is the one iamhero started for sha.
func TestsBegan(runs []TestRun, sha string) bool {
	return slices.ContainsFunc(runs, func(r TestRun) bool { return r.Dispatched && r.SHA == sha && r.Ref == TestsTag(sha) })
}
