package testtrain

import (
	"crypto/sha256"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// Train is what the tests of one commit mean for one task. The jobs belong to the
// commit and may be shared; the train says which of them the task waits for.
type Train struct {
	ID       bson.ObjectID `bson:"id"`
	TenantID string        `bson:"tenantID"`
	OwnerID  string        `bson:"ownerID"` // whose machines do the jobs
	TaskID   bson.ObjectID `bson:"taskID"`
	Repo     string        `bson:"repo"`
	SHA      string        `bson:"sha"`
	Kinds    []Kind        `bson:"kinds"`   // none: the change needs no tests
	Stale    bool          `bson:"stale"`   // a newer commit took its place
	AskedAt  time.Time     `bson:"askedAt"` // of the hand-over that it answers

	// Round is Task.Round when the commit was handed over: a failure moves only a task
	// that nobody moved since. HandOver is the report that handed it over; another one
	// runs again what did not pass.
	Round    int           `bson:"round"`
	HandOver bson.ObjectID `bson:"handOver"`
}

// storing is how long after its train a job may still be on its way to the store. One that
// is missing later was deleted: an ended job is kept for 30 days.
const storing = time.Hour

func (t *Train) forgotten(now time.Time) bool { return now.Sub(t.AskedAt) > storing }

func (t *Train) names() []string {
	out := make([]string, len(t.Kinds))
	for i := range t.Kinds {
		out[i] = t.Kinds[i].Name
	}
	return out
}

// job is the one that does the kind for the train; gen is the plan that wants it.
func (t *Train) job(k *Kind, gen int64, now time.Time) *Job {
	return &Job{
		TenantID: t.TenantID, OwnerID: t.OwnerID, TaskIDs: []bson.ObjectID{t.TaskID}, Repo: t.Repo, SHA: t.SHA,
		Kind: k.Name, Command: k.Command, Limit: k.Limit, Run: k.Run, Gen: gen, CreatedAt: now,
	}
}

// same: other answers the same hand-over in the same way.
func (t *Train) same(other *Train) bool {
	return t.HandOver == other.HandOver && t.Round == other.Round && t.AskedAt.Equal(other.AskedAt)
}

// maxStale is how many replaced trains a task keeps, the newest: one counts again when
// its commit is handed over again.
const maxStale = 20

// Plan is everything about the tests of one task. It is one document, so the commits that
// count change together.
type Plan struct {
	TaskID   bson.ObjectID `bson:"_id"`
	TenantID string        `bson:"tenantID"`
	// Asked counts what may have brought new commits: hand-overs and pushes. Done is the
	// newest of them whose tests are known.
	Asked   int64     `bson:"asked"`
	AskedAt time.Time `bson:"askedAt"`
	Done    int64     `bson:"done"`
	Wants   []Want    `bson:"wants,omitempty"` // what was asked for and is not planned
	// Turn is the number of the planner that began last. Only that one may change Trains.
	// Ended is the newest whose plan is over, Gen the one that stored Trains.
	Turn   int64   `bson:"turn"`
	Ended  int64   `bson:"ended"`
	Gen    int64   `bson:"gen"`
	Trains []Train `bson:"trains"`
	Say    []Note  `bson:"say,omitempty"`
	// At is when somebody asked or a planner began, the last of both.
	At time.Time `bson:"at"`
}

// Want is something asked for: Input is what its plan needs, for whoever starts it again.
type Want struct {
	N     int64  `bson:"n"`
	Input string `bson:"input"`
}

// Pending: a newer commit may be there whose tests are not known yet. Only a plan that went
// through ends that, however long it takes.
func (p *Plan) Pending() bool { return p.Asked > p.Done || p.Turn > p.Ended }

// counts: the results of tr are those the task waits for. No newer commit took its place or
// was asked for, and it was not handed over again.
func (p *Plan) counts(tr *Train) bool {
	return !p.Pending() && slices.ContainsFunc(p.Trains, func(t Train) bool { return t.ID == tr.ID && !t.Stale && t.same(tr) })
}

// Errors of the plans.
var (
	// ErrNoTrain: no task has one with this id.
	ErrNoTrain = errx.NotFound("no test train")
	// ErrReplaced: a newer planner of the task began; what this one read may be old.
	ErrReplaced = errx.Conflict("a newer plan of the tests of this task began")
)

// put is all with t in the place of the train of its commit.
func put(all []Train, t *Train) []Train {
	if i := slices.IndexFunc(all, func(o Train) bool { return o.Repo == t.Repo && o.SHA == t.SHA }); i >= 0 {
		all[i] = *t
		return all
	}
	return append(all, *t)
}

// onceID is the id of what is said to a task about a job, so the database lets it in once,
// however often a step that stopped halfway is repeated.
func onceID(taskID, jobID bson.ObjectID) bson.ObjectID {
	sum := sha256.Sum256(append(taskID[:], jobID[:]...))
	id := jobID // its first bytes are a time, as in an id made by the database
	copy(id[4:], sum[:])
	return id
}

// recent drops the oldest replaced trains.
func recent(all []Train) []Train {
	stale := 0
	for i := range all {
		if all[i].Stale {
			stale++
		}
	}
	return slices.DeleteFunc(all, func(t Train) bool {
		if !t.Stale || stale <= maxStale {
			return false
		}
		stale--
		return true
	})
}

// jobs maps kind to job.
type jobs map[string]*Job

func (js jobs) all(kinds []string, state string) bool {
	return !slices.ContainsFunc(kinds, func(k string) bool { return js[k] == nil || js[k].State != state })
}

func (js jobs) ended(kinds []string) bool {
	return !slices.ContainsFunc(kinds, func(k string) bool { return js[k] == nil || js[k].EndedAt == nil })
}

func (js jobs) missing(kinds []string) bool {
	return slices.ContainsFunc(kinds, func(k string) bool { return js[k] == nil })
}

// jobsOf are those of all runs of the commit that the train waits for.
func jobsOf(t *Train, runs []Job) jobs {
	out := jobs{}
	for i := range t.Kinds {
		k := &t.Kinds[i]
		if n := slices.IndexFunc(runs, func(j Job) bool { return j.Repo == t.Repo && j.SHA == t.SHA && j.Kind == k.Name && j.Run == k.Run }); n >= 0 {
			out[k.Name] = &runs[n]
		}
	}
	return out
}

// latest is the last run of the kind, nil without one.
func latest(runs []Job, kind string) *Job {
	var out *Job
	for i := range runs {
		if j := &runs[i]; j.Kind == kind && (out == nil || j.Run > out.Run) {
			out = j
		}
	}
	return out
}
