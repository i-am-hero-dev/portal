package testtrain

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// PlanReader reads the plan of a task's tests (Plans).
type PlanReader interface {
	Of(ctx context.Context, tenantID string, taskID bson.ObjectID) (*Plan, error)
}

// HandOvers reads the last report that handed a task over, nil when none did.
type HandOvers interface {
	LastHandOver(ctx context.Context, taskID bson.ObjectID) (*taskmodel.Comment, error)
}

// HandedOverAt is Board.HandedOver over the reports.
func HandedOverAt(reports HandOvers) func(context.Context, bson.ObjectID) (time.Time, error) {
	return func(ctx context.Context, taskID bson.ObjectID) (time.Time, error) {
		c, err := reports.LastHandOver(ctx, taskID)
		if err != nil || c == nil {
			return time.Time{}, err
		}
		return c.CreatedAt, nil
	}
}

// Board reads how the tests of a task stand.
type Board struct {
	// On is the switch of the train: without it no task has tests or waits for them.
	On     bool
	Trains PlanReader
	Jobs   *Store
	// HandedOver is when the task was last reported as ready, zero = never.
	HandedOver func(ctx context.Context, taskID bson.ObjectID) (time.Time, error)
	// Named reports whether a repo of the project names tests, as Planner.Named.
	Named func(ctx context.Context, tenantID string, projectID bson.ObjectID) (bool, error)
	// Ask has the task's last hand-over planned, nil where this process asks for none. What
	// waits for tests is the same either way, so that every process gives one answer.
	Ask func(ctx context.Context, taskID bson.ObjectID) error
}

// Standing is one kind of tests of a commit that counts for the task. Job is nil in the
// moment before it is stored; its output is not loaded.
type Standing struct {
	Repo, SHA, Kind string
	Job             *Job
}

// State is that of the job.
func (s *Standing) State() string {
	if s.Job == nil {
		return Waiting
	}
	return s.Job.State
}

// Open: a machine still has to run it, or runs it.
func (s *Standing) Open() bool { return s.State() == Waiting || s.State() == Running }

// OfTask lists the tests of the task's current commits, the newest commit first.
func (b *Board) OfTask(ctx context.Context, taskID bson.ObjectID) ([]Standing, error) {
	if !b.On {
		return nil, nil
	}
	tid := tenant.MustGet(ctx)
	plan, err := b.Trains.Of(ctx, tid, taskID)
	if err != nil {
		return nil, err
	}
	all := plan.Trains
	var commits bson.A
	for i := range all {
		if t := &all[i]; !t.Stale && len(t.Kinds) > 0 {
			commits = append(commits, bson.D{{Key: "repo", Value: t.Repo}, {Key: "sha", Value: t.SHA}})
		}
	}
	if len(commits) == 0 {
		return nil, nil
	}
	cur, err := b.Jobs.col.Find(ctx, bson.D{{Key: "tenantID", Value: tid}, {Key: "$or", Value: commits}}, options.Find().SetProjection(bson.D{{Key: "log", Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("list the tests of a task: %w", err)
	}
	var rows []Job
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("read the tests of a task: %w", err)
	}
	var out []Standing
	for i := len(all) - 1; i >= 0; i-- {
		t := &all[i]
		if t.Stale {
			continue
		}
		js := jobsOf(t, rows)
		for _, k := range t.names() {
			s := Standing{Repo: t.Repo, SHA: t.SHA, Kind: k, Job: js[k]}
			if s.Job == nil && t.forgotten(utc.Now()) {
				continue // its job was deleted
			}
			out = append(out, s)
		}
	}
	return out, nil
}

// noting is how long a hand-over may take to be noted as asked for, see Plans.Ask. The note
// of an older one was lost, or it comes from before there were tests.
const noting = 3 * time.Minute

// Unplanned reports whether the task may have a commit whose tests nobody knows yet: it was
// handed over, or its pull request was pushed to, and that is not planned. No time ends it.
// A project whose repos name no tests is never unplanned.
func (b *Board) Unplanned(ctx context.Context, t *taskmodel.Task) (bool, error) {
	if !b.On {
		return false, nil
	}
	tid := tenant.MustGet(ctx)
	plan, err := b.Trains.Of(ctx, tid, t.ID)
	if err != nil {
		return false, err
	}
	var since time.Duration
	if !plan.Pending() {
		noted, ago, nerr := b.noted(ctx, t, plan)
		if nerr != nil || noted {
			return false, nerr
		}
		since = ago
	}
	if len(plan.Trains) == 0 {
		if named, nerr := b.Named(ctx, tid, t.ProjectID); nerr != nil || !named {
			return false, nerr
		}
	}
	if since > noting && b.Ask != nil {
		if err = b.Ask(ctx, t.ID); err != nil {
			return true, fmt.Errorf("ask for the tests of a hand-over: %w", err)
		}
	}
	return true, nil
}

// noted: the last hand-over is among what was asked for; ago is how old it is.
func (b *Board) noted(ctx context.Context, t *taskmodel.Task, plan *Plan) (ok bool, ago time.Duration, err error) {
	if t.WorkStatus() != taskmodel.StatusReview {
		return true, 0, nil
	}
	last, err := b.HandedOver(ctx, t.ID) // also a second time, without a move
	if err != nil {
		return false, 0, fmt.Errorf("read the last hand-over: %w", err)
	}
	if n := len(t.StatusHistory); n > 0 && t.StatusHistory[n-1].ChangedAt.After(last) {
		last = t.StatusHistory[n-1].ChangedAt
	}
	return !plan.AskedAt.Before(last.Truncate(time.Millisecond)), utc.Now().Sub(last), nil
}

// Job loads one with its output.
func (b *Board) Job(ctx context.Context, id string) (*Job, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNoJob
	}
	return b.Jobs.Get(ctx, tenant.MustGet(ctx), oid)
}

// OpenKinds names the kinds that still have to end at the full commit id sha.
func OpenKinds(all []Standing, sha string) string { return kindsAt(all, sha, (*Standing).Open) }

// FailedKinds names those that failed there.
func FailedKinds(all []Standing, sha string) string {
	return kindsAt(all, sha, func(s *Standing) bool { return s.State() == Failed })
}

func kindsAt(all []Standing, sha string, is func(*Standing) bool) string {
	var out []string
	for i := range all {
		if s := &all[i]; is(s) && strings.EqualFold(s.SHA, strings.TrimSpace(sha)) {
			out = append(out, s.Kind)
		}
	}
	return strings.Join(out, ", ")
}
