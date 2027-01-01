package model

import (
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/gitsha"
)

// StepTag is the name of the step in which iamhero tags a commit for its deploy.
const StepTag = "release-tag"

// StepTests is the name of the step in which iamhero started the tests of a
// commit whose own run was thrown out of the queue.
const StepTests = "release-tests"

// NotConfirmed is the conclusion of a StepTests whose answer from GitHub was
// lost: it neither failed nor worked.
const NotConfirmed = "not_confirmed"

// StepDeploy is the name of the job that puts a commit on production.
const StepDeploy = "deploy"

// StepMacosRunner is the name of the check that deploy.yml puts on a deployed commit:
// it fails while the macOS runner waits for the machine that can sign it.
const StepMacosRunner = "macos-runner"

// WaitsForPerson: the macOS runner of a deployed commit is due. Nothing failed, and the
// orchestrator has nothing to do: the project manager signs and publishes it.
func (s *Step) WaitsForPerson() bool {
	return s.Name == StepMacosRunner && s.Conclusion == "action_required"
}

// StepDeployCheck is the name of the job before it, which asks whether the commit
// still is the candidate.
const StepDeployCheck = "deploy-check"

// TagRuns are the jobs that only a tag starts: one that ended at a commit shows
// that the commit had its tag by then.
func TagRuns() []string { return []string{StepDeployCheck, StepDeploy} }

// RunsBack are the steps that can run for an earlier commit after a later one: those of a
// tag, the start of the tests, and what is built or published for a chosen commit.
func RunsBack() []string {
	return append(TagRuns(), StepTests, "release-build", "publish", StepMacosRunner)
}

// LibraryCheck is the name of the job that checks a commit of a library before it is
// published. It runs at the head of this repo's branch and says nothing about it.
const LibraryCheck = "library-check"

// StepsKept is how long a step is kept.
const StepsKept = 90 * 24 * time.Hour

// Step is how one check, build or deploy of a commit of the default branch
// ended, as GitHub told, or how iamhero tagged it. One document per (tenant, project, commit, name).
type Step struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	ProjectID bson.ObjectID `bson:"projectID"`
	SHA       string        `bson:"sha"`
	Name      string        `bson:"name"`
	Failed    bool          `bson:"failed"`
	// Before: an earlier attempt failed at SeenAt and how this one ended is not
	// known yet. The orchestrator is still told of that failure, once.
	Before bool `bson:"failedBefore,omitempty"`
	// TagGone: the tag of this start of the tests was removed, for a later commit
	// had its tests started. How the start ended stays in Conclusion.
	TagGone bool `bson:"tagGone,omitempty"`
	// Conclusion is GitHub's word: success, failure, timed_out, ...
	Conclusion string `bson:"conclusion"`
	// URL is the page with the log, "" when GitHub sent none.
	URL string `bson:"url,omitempty"`
	// Keys are the tasks of the project that have the commit.
	Keys []string `bson:"keys,omitempty"`
	// Log says whether the log of a failed job was read, Failures what failed in it,
	// and More how many failures it had beyond those.
	Log      LogState  `bson:"log,omitempty"`
	Failures []Failure `bson:"failures,omitempty"`
	More     int       `bson:"moreFailures,omitempty"`
	// At is when it ended, SeenAt when iamhero was told. While the log of a failure is
	// read, SeenAt lies ahead: the orchestrator is told then, or once the log is read.
	At     time.Time `bson:"at"`
	SeenAt time.Time `bson:"seenAt"`
}

// saysNothing are conclusions of a run that tell nothing about the commit: most
// were stopped for a newer push.
var saysNothing = []string{"", "cancelled", "skipped", "neutral", "stale"}

// Ended reports whether a conclusion says that the step worked or failed.
func Ended(conclusion string) bool { return !slices.Contains(saysNothing, conclusion) }

// AboutCommit splits the name of a check that is about another commit than the
// one it ran at: "release-build <full sha>". A build started by hand runs at the head
// of the branch, whichever commit it builds.
func AboutCommit(check, ranAt string) (name, sha string) {
	if at := strings.LastIndexByte(check, ' '); at > 0 && gitsha.Full(check[at+1:]) {
		return check[:at], check[at+1:]
	}
	return check, ranAt
}
