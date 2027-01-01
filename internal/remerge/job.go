// Package remerge has a runner show how a merge commit resolved its conflicts, for the
// texts that the hub puts together without a clone.
package remerge

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

// States of a job.
const (
	Waiting = "waiting"
	Running = "running"
	Done    = "done"
)

const (
	// Silence is how long a job stays with a machine before another one may take it.
	Silence = proto.ResolutionTime + time.Minute
	// MaxLeases is how many machines may take a job and say nothing.
	MaxLeases = 3
	// keep is how long a job is stored.
	keep = 30 * 24 * time.Hour
)

var (
	// ErrNoJob: there is nothing for the machine, or no such job.
	ErrNoJob = errx.NotFound("no resolution job")
	// ErrNotYours: the job was given to another machine, or it ended.
	ErrNotYours = errx.NotFound("the resolution job is not this machine's")
)

// Job is the patch of one merge commit; a commit never gets another one.
type Job struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	OwnerID  string        `bson:"ownerID"` // whose machines may do it
	// TaskID is a task that wants it: the token that reads the repo is of that task.
	TaskID bson.ObjectID `bson:"taskID"`
	Repo   string        `bson:"repo"` // owner/name, lower case
	SHA    string        `bson:"sha"`

	State    string         `bson:"state"`
	RunnerID *bson.ObjectID `bson:"runnerID,omitempty"`
	Lease    int64          `bson:"lease"`
	// Tries counts the leases since the job last began to wait; Lease only grows.
	Tries    int        `bson:"tries"`
	LeasedAt *time.Time `bson:"leasedAt,omitempty"`
	Outcome  string     `bson:"outcome,omitempty"` // see proto.ResolutionPatch
	Patch    string     `bson:"patch,omitempty"`

	CreatedAt time.Time `bson:"createdAt"`
}
