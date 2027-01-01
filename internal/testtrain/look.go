package testtrain

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// What a look at a train touches.
type (
	// Results are the jobs of a train as a look uses them.
	Results interface {
		Add(ctx context.Context, j *Job) (*Job, error)
		Of(ctx context.Context, tenantID, repo, sha string) ([]Job, error)
		Silent(ctx context.Context, tr *Train, now time.Time) error
		GiveUp(ctx context.Context, j *Job, why string, now time.Time) error
		Get(ctx context.Context, tenantID string, id bson.ObjectID) (*Job, error)
		Leave(ctx context.Context, p *Plan) error
	}
	// Trains are the plans as a look uses them.
	Trains interface {
		Train(ctx context.Context, tenantID string, id bson.ObjectID) (*Train, *Plan, error)
		Decide(ctx context.Context, tr *Train, n *Note) (bool, error)
		Told(ctx context.Context, tenantID string, taskID, id bson.ObjectID) error
	}
	// Tasks is the task that waits.
	Tasks interface {
		Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
		// CommentTests writes the comment with that id; one that is there stays.
		CommentTests(ctx context.Context, taskID, id bson.ObjectID, body string) error
		// MoveStatusWhile moves the task unless somebody moved it since it was read as
		// seen, or still says no. still is asked after the task was read, and the write
		// holds only for the task as it was read: see Plans.Ask.
		MoveStatusWhile(ctx context.Context, seen *taskmodel.Task, to string, still func(ctx context.Context) (bool, error)) (moved bool, err error)
	}
)

// Looker tells the task how its tests went and does what follows.
type Looker struct {
	// On is the switch of the train: without it the results say and move nothing.
	On     bool
	Trains Trains
	Jobs   Results
	Tasks  Tasks
	// NoTaker says why no machine of the person will run a waiting job, "" when one may.
	NoTaker func(ctx context.Context, person string) (string, error)
	// Review starts the reviews of the commit that wait for its tests.
	Review func(ctx context.Context, tr *Train) error
	// HandOver is the id of the task's last hand-over, zero without one.
	HandOver func(ctx context.Context, taskID bson.ObjectID) (bson.ObjectID, error)
	// Tell sends text to the session that worked on the task last, when it is open. A second
	// call with the same id sends nothing.
	Tell func(ctx context.Context, person string, t *taskmodel.Task, id bson.ObjectID, text string)
	// Link is the address of the output of a job.
	Link func(j *Job) string
}

// Outcome of a look.
const (
	Over    = "over"
	Working = "working"
	// Settling: every job ended, and the task was handed over again since. The plan of
	// that hand-over says what counts now.
	Settling = "settling"
)

// Look reads the train, its jobs and the task, and does what the results ask for. Before
// each act it reads again whether the train still counts, see counts.
func (l *Looker) Look(ctx context.Context, tenantID string, id bson.ObjectID) (string, error) {
	tr, plan, err := l.Trains.Train(ctx, tenantID, id)
	if errors.Is(err, ErrNoTrain) {
		return Over, nil
	}
	if err != nil {
		return "", err
	}
	if !l.On { // what waited for the tests waits no more
		if tr.Stale {
			return Over, nil
		}
		return Over, l.Review(ctx, tr)
	}
	if err = l.say(ctx, plan); err != nil {
		return "", err
	}
	if tr.Stale { // a look that was replaced may have stopped after it added a job
		return Over, l.Jobs.Leave(ctx, plan)
	}
	js, err := l.jobs(ctx, tr, plan.Gen)
	if err != nil {
		return "", err
	}
	t, err := l.Tasks.Get(ctx, tr.TaskID)
	var gone *errx.Error
	if errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
		return Over, nil
	}
	if err != nil {
		return "", fmt.Errorf("load the task: %w", err)
	}
	names := tr.names()
	if ok, derr := l.decide(ctx, tr, plan, js); derr != nil || !ok {
		return Working, derr
	}
	if js.all(names, Passed) {
		if ok, cerr := l.counts(ctx, tr); cerr != nil || !ok {
			return Working, cerr
		}
		if err = l.Review(ctx, tr); err != nil {
			return "", fmt.Errorf("start the review of %s: %w", tr.SHA, err)
		}
		return Over, nil
	}
	left, err := l.back(ctx, tr, js, t)
	switch {
	case err != nil:
		return "", err
	case js.ended(names):
		return left, nil
	case js.missing(names) && tr.forgotten(utc.Now()):
		return Over, nil
	}
	return Working, nil
}

// counts reads again whether the results of tr are still those the task waits for.
func (l *Looker) counts(ctx context.Context, tr *Train) (bool, error) {
	_, plan, err := l.Trains.Train(ctx, tr.TenantID, tr.ID)
	if errors.Is(err, ErrNoTrain) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return plan.counts(tr), nil
}

// back takes the task out of review when a job of its last hand-over failed, and tells
// the author. Settling: the failure is of an earlier hand-over.
func (l *Looker) back(ctx context.Context, tr *Train, js jobs, t *taskmodel.Task) (string, error) {
	var red []*Job
	for _, k := range tr.names() {
		if j := js[k]; j != nil && j.State == Failed {
			red = append(red, j)
		}
	}
	if len(red) == 0 || taskmodel.IsClosed(t.Status) {
		return Over, nil
	}
	if t.WorkStatus() == taskmodel.StatusReview {
		if t.Round() != tr.Round {
			return Settling, nil
		}
		// A report that was stored a moment ago is not among the plans yet.
		still := func(ctx context.Context) (bool, error) {
			last, err := l.HandOver(ctx, tr.TaskID)
			if err != nil {
				return false, fmt.Errorf("read the last hand-over: %w", err)
			}
			if last != tr.HandOver {
				return false, nil
			}
			return l.counts(ctx, tr)
		}
		moved, err := l.Tasks.MoveStatusWhile(ctx, t, taskmodel.StatusInProgress, still)
		if err != nil {
			return "", fmt.Errorf("move %s back: %w", t.Key, err)
		}
		if !moved {
			return Settling, nil
		}
	} else if ok, err := l.counts(ctx, tr); err != nil || !ok {
		return Settling, err
	}
	for _, j := range red {
		l.Tell(ctx, tr.OwnerID, t, onceID(tr.TaskID, j.ID), fmt.Sprintf("%s: the %s tests of %s failed, the task is not in review any more. Its newest comment of type tests names them. Claim the task before you fix it, then hand it over again.", t.Key, j.Kind, tr.SHA[:min(8, len(tr.SHA))]))
	}
	return Over, nil
}

// jobs loads the jobs of the train after the ones that nobody runs any more, or can run,
// were ended. One that is missing is added: its plan stopped before it.
func (l *Looker) jobs(ctx context.Context, tr *Train, gen int64) (jobs, error) {
	if err := l.Jobs.Silent(ctx, tr, utc.Now()); err != nil {
		return nil, err
	}
	js, err := l.load(ctx, tr)
	if err != nil {
		return nil, err
	}
	added := false
	waits, now := map[string][]*Job{}, utc.Now() // by the person whose machines do them
	for i := range tr.Kinds {
		k := &tr.Kinds[i]
		j := js[k.Name]
		if (j == nil || !slices.Contains(j.TaskIDs, tr.TaskID)) && !tr.forgotten(now) {
			if j, err = l.Jobs.Add(ctx, tr.job(k, gen, now)); err != nil {
				return nil, err
			}
			added = true
			js[k.Name] = j
		}
		if j != nil && j.State == Waiting {
			waits[j.OwnerID] = append(waits[j.OwnerID], j)
		}
	}
	if added { // the commit may be replaced since it was read
		if _, plan, perr := l.Trains.Train(ctx, tr.TenantID, tr.ID); perr != nil {
			return nil, perr
		} else if err = l.Jobs.Leave(ctx, plan); err != nil {
			return nil, err
		}
	}
	gaveUp := false
	for person, all := range waits {
		why, terr := l.NoTaker(ctx, person)
		if terr != nil {
			return nil, fmt.Errorf("look for a machine that takes test jobs: %w", terr)
		}
		if why == "" {
			continue
		}
		for _, j := range all {
			if err = l.Jobs.GiveUp(ctx, j, why, now); err != nil {
				return nil, err
			}
			gaveUp = true
		}
	}
	if !gaveUp {
		return js, nil
	}
	return l.load(ctx, tr)
}

func (l *Looker) load(ctx context.Context, tr *Train) (jobs, error) {
	runs, err := l.Jobs.Of(ctx, tr.TenantID, tr.Repo, tr.SHA)
	if err != nil {
		return nil, err
	}
	return jobsOf(tr, runs), nil
}
