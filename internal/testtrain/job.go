// Package testtrain keeps the test jobs of a project: one command for one commit
// and one kind of tests. The machines of the owner take them in order, and a
// machine does one job of a kind at a time, so two of them never meet over the same
// databases or the same test hub. Jobs of different kinds run side by side.
//
// A job is not an agent run: it has no model, no token and no place among the runs
// a machine may do at once.
package testtrain

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

// States of a job.
const (
	Waiting = proto.TestWaiting
	Running = proto.TestRunning
	Passed  = proto.TestPassed
	Failed  = proto.TestFailed
	Broken  = proto.TestBroken
)

const (
	// Silence: see proto.TestSilence.
	Silence = proto.TestSilence
	// MaxTries is how often a job is given out.
	MaxTries = 3

	kept       = 30 * 24 * time.Hour // how long an ended job is stored
	maxReason  = 300
	maxCommand = 500
)

// Errors of the domain.
var (
	ErrNoJob = errx.NotFound("no test job")
	// ErrNotYours: the job ended, or it was given to a machine again since.
	ErrNotYours = errx.NotFound("this test job is not yours any more")
)

// Job is one run of the tests of a kind for a commit.
type Job struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	OwnerID  string        `bson:"ownerID"` // whose machines may do it
	// TaskIDs are the tasks that wait for it: a commit may name several.
	TaskIDs []bson.ObjectID `bson:"taskIDs"`
	// Gen is the plan that wants the job for TaskIDs, see Plan.Gen. The store keeps the
	// newest per task, so an older plan cannot take the task off the job.
	Gen     int64         `bson:"-"`
	Repo    string        `bson:"repo"` // owner/name, lower case
	SHA     string        `bson:"sha"`
	Kind    string        `bson:"kind"` // the project's name for these tests
	Command string        `bson:"command"`
	Limit   time.Duration `bson:"limit"`

	State      string         `bson:"state"`
	RunnerID   *bson.ObjectID `bson:"runnerID,omitempty"`
	RunnerName string         `bson:"runnerName,omitempty"`
	// Lease is the number of the grant: a machine that comes back after its job was
	// given out again cannot report on it.
	Lease int64 `bson:"lease"`
	Tries int   `bson:"tries"`
	// Run numbers the jobs of one commit and kind: a repeat is a job of its own, so what
	// an ended one said stays as it was.
	Run      int    `bson:"run"`
	ExitCode *int   `bson:"exitCode,omitempty"`
	Reason   string `bson:"reason,omitempty"`
	Log      string `bson:"log,omitempty"` // the end of the output

	CreatedAt time.Time  `bson:"createdAt"`
	StartedAt *time.Time `bson:"startedAt,omitempty"`
	BeatAt    *time.Time `bson:"beatAt,omitempty"`
	EndedAt   *time.Time `bson:"endedAt,omitempty"`
}

var (
	kindRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	repoRe = regexp.MustCompile(`^[a-z0-9_.-]+/[a-z0-9_.-]+$`)
)

func (j *Job) validate() error {
	switch {
	case !repoRe.MatchString(j.Repo):
		return errx.Validation("a test job needs a repo as owner/name, lower case")
	case !gitsha.Full(j.SHA):
		return errx.Validation("a test job needs a full commit hash")
	case !kindRe.MatchString(j.Kind):
		return errx.Validation("the kind of a test job is a short lower case word")
	case strings.TrimSpace(j.Command) == "" || len(j.Command) > maxCommand:
		return errx.Validation("a test job needs a command of at most 500 bytes")
	case j.Limit < time.Second || j.Limit > proto.MaxTestTime || j.Limit%time.Second != 0: // a machine gets it in seconds
		return errx.Validation("the time limit of a test job is in whole seconds, 1 second to 2 hours")
	case len(j.TaskIDs) == 0 || j.OwnerID == "":
		return errx.Validation("a test job needs a task and an owner")
	}
	return nil
}

// Report is what a machine says about its job. Running is a sign of life, Waiting
// gives the job back.
type Report struct {
	Lease    int64
	State    string
	ExitCode *int
	Reason   string
	Log      string
}

func (r *Report) validate() error {
	switch r.State {
	case Running, Waiting, Broken:
	case Passed, Failed:
		if r.ExitCode == nil || (*r.ExitCode == 0) != (r.State == Passed) {
			return errx.Validation("the exit code does not fit the state")
		}
	default:
		return errx.Validation("unknown state of a test job")
	}
	return nil
}

// end is the last n bytes of s as valid text.
func end(s string, n int) string {
	s = s[max(0, len(s)-n):]
	for s != "" && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return strings.ToValidUTF8(s, "?")
}
