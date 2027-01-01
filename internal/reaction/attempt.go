package reaction

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// ErrAuthorUnknown: nothing tells yet which model did the work. The usage of a
// session arrives when its turn ends, so the caller asks again for a while.
var ErrAuthorUnknown = errors.New("the model that did the work is not known")

// ErrPaused: the reviewer waits for the reset of a usage limit and goes on by
// itself. The wait does not count as its time.
var ErrPaused = errors.New("the reviewer waits for the reset of a usage limit")

// What an attempt needs.
type (
	// Records is the store as the attempts use it.
	Records interface {
		Get(ctx context.Context, id bson.ObjectID) (*Record, error)
		AddAttempt(ctx context.Context, id bson.ObjectID, n int, a *Attempt) (bool, error)
		EndAttempt(ctx context.Context, id, runID bson.ObjectID, problem string) (bool, error)
		GiveUp(ctx context.Context, id, seen bson.ObjectID, state, reason string) (bool, error)
		// Beside stores a back that is only a record beside the ok of another review.
		Beside(ctx context.Context, id bson.ObjectID, v *taskmodel.Review) error
		// Finished: see Record.Finished.
		Finished(ctx context.Context, id bson.ObjectID) error
		// Published: the verdict of the run has its comment, see Record.SaidRun.
		Published(ctx context.Context, id, runID bson.ObjectID) error
	}
	// AuthorsOf tells which models did the task's work; ErrAuthorUnknown = not known.
	AuthorsOf interface {
		Authors(ctx context.Context, r *Record) (Authors, error)
	}
	// Runs starts, watches and stops the run of an attempt.
	Runs interface {
		// Start queues the attempt's run under its RunID; a run that is there stays.
		Start(ctx context.Context, r *Record, a *Attempt) error
		// Ended says why the run is over; "" = it still works. ErrPaused = it is not
		// over and cannot work now.
		Ended(ctx context.Context, tenantID string, runID bson.ObjectID) (why string, err error)
		Stop(ctx context.Context, tenantID string, runID bson.ObjectID, reason string) error
	}
)

// Refusal is a start that no retry can help: no allowance, the repo left the
// project. It ends the attempt with its text.
type Refusal struct{ Why string }

func (r *Refusal) Error() string { return r.Why }

// NotNow is the error of a start that is refused for some hours: the day budget
// of the reviews is used up, or the task was sent back too often today. The review waits, and the wait costs it no time.
type NotNow struct {
	Why string
	Err error // the refusal itself, so a caller that asked by hand sees its kind
}

func (n *NotNow) Error() string { return n.Why }

func (n *NotNow) Unwrap() error { return n.Err }

// Steps of a review, each safe to repeat.
type Reviewer struct {
	Records Records
	Authors AuthorsOf
	Runs    Runs
	Seats   *Seats
}

// Outcomes of Begin and Look.
const (
	Working = "working" // the reviewer is at it
	Over    = "over"    // the record is settled or replaced
	Dead    = "dead"    // the attempt gave no verdict; Why says it
	Nobody  = "nobody"  // no suitable model is left
	Unknown = "unknown" // the author's model is not known yet
	Paused  = "paused"  // the reviewer waits for a usage limit, its time stands still
	Later   = "later"   // no review of the task may start now, one may later
	Renewed = "renewed" // the review was asked for anew since the workflow was launched
)

// Step is what Begin and Look found.
type Step struct {
	Outcome string `json:"outcome"`
	Why     string `json:"why,omitempty"`
	// In is after how long Later is, 0 = as usual.
	In time.Duration `json:"in,omitempty"`
	// Renewals is that of the record, when the outcome is Renewed.
	Renewals int `json:"renewals,omitempty"`
}

// Begin starts attempt n (from 0) of the record.
func (v *Reviewer) Begin(ctx context.Context, id bson.ObjectID, n int) (Step, error) {
	r, err := asLaunched(ctx, v.Records, id)
	if err != nil {
		return Step{}, stopPutAside(ctx, err, v.stopRun(ctx))
	}
	if r.State != StateRequested || r.Stale {
		return Step{Outcome: Over}, nil
	}
	if free, ferr := v.Seats.Free(ctx, r); ferr != nil || free.Outcome != Working {
		return free, ferr
	}
	if n >= len(r.Attempts) {
		authors, aerr := v.Authors.Authors(ctx, r)
		if errors.Is(aerr, ErrAuthorUnknown) {
			return Step{Outcome: Unknown}, nil
		}
		if aerr != nil {
			return Step{}, aerr
		}
		tried := make([]string, len(r.Attempts))
		for i := range r.Attempts {
			tried[i] = r.Attempts[i].Model
		}
		m := NextReviewer(authors, tried)
		if m == "" {
			return Step{Outcome: Nobody}, nil
		}
		// The run's id is stored first: a repeated Begin starts the same run.
		a := &Attempt{RunID: bson.NewObjectID(), Model: m, StartedAt: utc.Now()}
		if r.Review == tasktier.ReviewCheck { // a hosted session, which posts its verdict itself
			a.Session = runnermodel.ClaudeReviewer(a.RunID)
		}
		if _, err = v.Records.AddAttempt(ctx, id, n, a); err != nil {
			return Step{}, err
		}
		if r, err = asLaunched(ctx, v.Records, id); err != nil {
			return Step{}, stopPutAside(ctx, err, v.stopRun(ctx))
		}
		if n >= len(r.Attempts) {
			return Step{Outcome: Over}, nil // it was settled or replaced meanwhile
		}
	}
	if why := r.Attempts[n].Problem; why != "" { // somebody ended it since the last try
		return Step{Outcome: Dead, Why: why}, nil
	}
	if sat, serr := v.Seats.Sit(ctx, r, &r.Attempts[n]); serr != nil || sat.Outcome != Working {
		return sat, serr
	}
	var no *Refusal
	err = v.Runs.Start(ctx, r, &r.Attempts[n])
	if errors.As(err, &no) {
		return Step{Outcome: Dead, Why: no.Why}, nil
	}
	var later *NotNow
	if errors.As(err, &later) {
		return Step{Outcome: Later, Why: later.Why}, v.Seats.Leave(ctx, r, &r.Attempts[n]) // nobody reads yet
	}
	if err != nil {
		return Step{}, fmt.Errorf("start the review run: %w", err)
	}
	if r, err = asLaunched(ctx, v.Records, id); err != nil {
		return Step{}, stopPutAside(ctx, err, v.stopRun(ctx))
	}
	if r.stoppedEarly() {
		return Step{Outcome: Over}, v.over(ctx, r)
	}
	return Step{Outcome: Working}, nil
}

// Look says how attempt n is doing.
func (v *Reviewer) Look(ctx context.Context, id bson.ObjectID, n int) (Step, error) {
	r, err := asLaunched(ctx, v.Records, id)
	if err != nil {
		return Step{}, err
	}
	if r.State != StateRequested || r.Stale || n >= len(r.Attempts) {
		return Step{Outcome: Over}, nil
	}
	if why := r.Attempts[n].Problem; why != "" { // ended by hand: End stops what still runs
		return Step{Outcome: Dead, Why: why}, nil
	}
	why, err := v.Runs.Ended(ctx, r.TenantID, r.Attempts[n].RunID)
	if errors.Is(err, ErrPaused) {
		return Step{Outcome: Paused}, nil
	}
	if err != nil {
		return Step{}, fmt.Errorf("look at the review run: %w", err)
	}
	if why != "" {
		return Step{Outcome: Dead, Why: why}, nil
	}
	return Step{Outcome: Working}, nil
}

// End closes attempt n and stops its run. A verdict that came first stays, and
// its run ends by itself.
func (v *Reviewer) End(ctx context.Context, id bson.ObjectID, n int, problem string) error {
	r, err := asLaunched(ctx, v.Records, id)
	if err != nil {
		return err
	}
	if n >= len(r.Attempts) || r.State != StateRequested {
		return nil
	}
	if r.Stale { // the run first: once the attempt is ended nobody else stops it
		return v.over(ctx, r)
	}
	a := &r.Attempts[n]
	if a.Problem == "" {
		ended, eerr := v.Records.EndAttempt(ctx, id, a.RunID, problem)
		if eerr != nil || !ended {
			return eerr // not ended: the verdict came just now
		}
	}
	if err = v.Runs.Stop(ctx, r.TenantID, a.RunID, problem); err != nil {
		return fmt.Errorf("stop the review run: %w", err)
	}
	return v.Seats.Leave(ctx, r, a)
}

// Limits of a review.
const (
	// MaxAttempts: one reviewer, and one more when the first gave no verdict.
	MaxAttempts = 2
	// AttemptTime is how long one reviewer may take, the wait for a machine
	// included.
	AttemptTime = runnermodel.ReviewTime
	// AuthorTime is how long to wait for the usage that names the author's model.
	// It comes when the turn ends, and a session often goes on with other work
	// after the hand-over.
	AuthorTime = 2 * time.Hour
)
