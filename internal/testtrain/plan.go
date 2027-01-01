package testtrain

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/utc"
)

// Head is a commit whose tests a task waits for.
type Head struct {
	Repo, SHA string
	// PR is the pull request whose last commit it is, 0 = none. Commits are the task's
	// own ones in it, SHA too.
	PR      int
	Commits []string
}

// Asked is one plan of the tests of a task.
type Asked struct {
	TenantID  string
	ProjectID bson.ObjectID
	TaskID    bson.ObjectID
	Turn      int64  // of the planner, taken before anything below was read
	Person    string // whose machines run them
	Round     int
	InReview  bool
	HandOver  bson.ObjectID
	Heads     []Head
	// Keep names by repo the commits of the task that count beside the heads. In a repo that
	// it or a head names nothing else counts.
	Keep map[string][]string
}

// Source reads a repo on GitHub.
type Source interface {
	// Kinds are those of the default branch, none without the file; ErrKinds.
	Kinds(ctx context.Context, tenantID, repo string) ([]Kind, error)
	// Files are the paths that the head changes; complete is false when there are more
	// than GitHub lists.
	Files(ctx context.Context, tenantID string, h *Head) (files []string, complete bool, err error)
}

// Queue stores the jobs; Rows stores the trains.
type (
	Queue interface {
		Add(ctx context.Context, j *Job) (*Job, error)
		Of(ctx context.Context, tenantID, repo, sha string) ([]Job, error)
		Leave(ctx context.Context, p *Plan) error
	}
	Rows interface {
		Begin(ctx context.Context, tenantID string, taskID bson.ObjectID) (turn int64, err error)
		Of(ctx context.Context, tenantID string, taskID bson.ObjectID) (*Plan, error)
		Commit(ctx context.Context, tenantID string, taskID bson.ObjectID, turn int64, trains []Train) error
		Settle(ctx context.Context, tenantID string, taskID bson.ObjectID, asked, turn int64) error
	}
)

// Planner queues the tests that a hand-over needs.
type Planner struct {
	Source Source
	Jobs   Queue
	Trains Rows
	// Watch starts the workflow that follows the train, or has it look now.
	Watch func(ctx context.Context, t *Train) error
}

// Named reports whether one of the repos names tests, also in a file that cannot be used.
func Named(ctx context.Context, from Source, tenantID string, repos []string) (bool, error) {
	for _, repo := range repos {
		kinds, err := from.Kinds(ctx, tenantID, repo)
		if len(kinds) > 0 || errors.Is(err, ErrKinds) {
			return true, nil
		}
		if err != nil {
			return false, fmt.Errorf("read the kinds of tests of %s: %w", repo, err)
		}
	}
	return false, nil
}

// Named is Named of the planner's source.
func (p *Planner) Named(ctx context.Context, tenantID string, repos []string) (bool, error) {
	return Named(ctx, p.Source, tenantID, repos)
}

// Begin takes the turn of the task, before its commits are read. See Plans.Begin.
func (p *Planner) Begin(ctx context.Context, tenantID string, taskID bson.ObjectID) (int64, error) {
	return p.Trains.Begin(ctx, tenantID, taskID)
}

// Pending reports whether a commit of the task may be there whose tests nobody planned.
func (p *Planner) Pending(ctx context.Context, tenantID string, taskID bson.ObjectID) (bool, error) {
	plan, err := p.Trains.Of(ctx, tenantID, taskID)
	return err == nil && plan.Pending(), err
}

// Settle ends the wait for what was asked for up to that number, and the turn. See Plans.Ask.
func (p *Planner) Settle(ctx context.Context, tenantID string, taskID bson.ObjectID, asked, turn int64) error {
	return p.Trains.Settle(ctx, tenantID, taskID, asked, turn)
}

// Plan queues the jobs of the heads and returns the heads that wait for none. It is safe
// to repeat. The new trains take the place of those of older commits in one write, and
// ErrReplaced says that a newer planner does it. A repo with an error stays as it was.
func (p *Planner) Plan(ctx context.Context, a *Asked) (ready []Head, err error) {
	plan, err := p.Trains.Of(ctx, a.TenantID, a.TaskID)
	if err != nil {
		return nil, err
	}
	if len(a.Heads) == 0 && len(plan.Trains) == 0 {
		return nil, nil // nothing of it was ever tested
	}
	trains, heads, bad := slices.Clone(plan.Trains), []Head{}, map[string]bool{}
	for i := range a.Heads {
		h := &a.Heads[i]
		tr, herr := p.head(ctx, a, h, plan.Trains)
		switch {
		case herr != nil:
			err, bad[h.Repo] = errors.Join(err, herr), true
		case tr == nil:
			ready = append(ready, *h) // its repo names no tests
		default:
			trains, heads = put(trains, tr), append(heads, *h)
		}
	}
	for i := range trains {
		if t := &trains[i]; a.replaces(t) && !bad[t.Repo] {
			t.Stale = true
		}
	}
	trains = recent(trains)
	if cerr := p.Trains.Commit(ctx, a.TenantID, a.TaskID, a.Turn, trains); cerr != nil {
		return nil, errors.Join(err, cerr)
	}
	for i := range heads {
		h := &heads[i]
		n := slices.IndexFunc(trains, func(t Train) bool { return t.Repo == h.Repo && t.SHA == h.SHA })
		green, qerr := p.queue(ctx, &trains[n], a.Turn)
		if qerr != nil {
			return ready, errors.Join(err, qerr)
		}
		if green {
			ready = append(ready, *h)
		}
	}
	return ready, errors.Join(err, p.leave(ctx, a.TenantID, a.TaskID))
}

// leave drops the waiting jobs that the task does not need. It goes by the plan that is
// stored now: a newer planner may have stored its own while this one queued.
func (p *Planner) leave(ctx context.Context, tenantID string, taskID bson.ObjectID) error {
	now, err := p.Trains.Of(ctx, tenantID, taskID)
	if err != nil {
		return err
	}
	return p.Jobs.Leave(ctx, now)
}

// replaces reports whether the commit of t does not count any more.
func (a *Asked) replaces(t *Train) bool {
	of := func(h Head) bool { return h.Repo == t.Repo }
	this := func(h Head) bool { return h.Repo == t.Repo && h.SHA == t.SHA }
	return (slices.ContainsFunc(a.Heads, of) || len(a.Keep[t.Repo]) > 0) && !slices.ContainsFunc(a.Heads, this) && !slices.Contains(a.Keep[t.Repo], t.SHA)
}

// queue adds the jobs of a stored train and reports whether all of them passed.
func (p *Planner) queue(ctx context.Context, tr *Train, gen int64) (bool, error) {
	for i := range tr.Kinds {
		if _, err := p.Jobs.Add(ctx, tr.job(&tr.Kinds[i], gen, utc.Now())); err != nil {
			return false, err
		}
	}
	// Read after the train and its jobs are stored: whoever ends the last job after this
	// read finds the train, and its look starts the review.
	runs, err := p.Jobs.Of(ctx, tr.TenantID, tr.Repo, tr.SHA)
	if err != nil {
		return false, err
	}
	if len(tr.Kinds) > 0 {
		if err = p.Watch(ctx, tr); err != nil {
			return false, fmt.Errorf("follow the tests of %s: %w", tr.SHA, err)
		}
	}
	return jobsOf(tr, runs).all(tr.names(), Passed), nil
}
