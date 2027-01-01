package reaction

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// Settler stores a verdict once.
type Settler interface {
	Get(ctx context.Context, id bson.ObjectID) (*Record, error)
	Settle(ctx context.Context, id, runID bson.ObjectID, v *taskmodel.Review, round int, file bool, at time.Time) (bool, error)
}

// Verdicts takes the verdict a runner posts in the hub. What follows from it is
// the workflow's, in the waiter.
type Verdicts struct {
	Store Settler
	// Wake signals the record's workflow; without it the workflow looks within
	// a minute.
	Wake    func(ctx context.Context, id bson.ObjectID) error
	Log     *zap.Logger
	Decides Decides // nil: every back counts
	// Round is the number that a back on the record's commit would have among the backs
	// in a row of its task; nil: the first.
	Round func(ctx context.Context, r *Record) (int, error)
	Turns Turns // nil: see InTurn
}

// OKStands is asked about a verdict that a runner posts: when a back came and the commit has an ok of
// another reviewer that it does not take away, it changes the back into a record beside
// it, its points filed as follow-ups. A verdict at a commit that is not work of the
// task, also an ok, it sets aside (Review.SetAside).
type OKStands func(ctx context.Context, r *Record, rv *taskmodel.Review) error

// Decides is OKStands without its side effect: it changes rv as OKStands does but files
// no follow-ups, and says whether a verdict that was set aside has follow-ups to file.
// Only the verdict that won the record may file them: the workflow does, after it was
// stored (Effects.post), so an attempt that loses to another files nothing.
type Decides func(ctx context.Context, r *Record, rv *taskmodel.Review) (file bool, err error)

// Settle stores the verdict of the run on its record. A run whose time is over,
// or whose commit was replaced, is refused with ErrNotWaiting.
// round is the one of the task before anybody could read the verdict: see Record.Round.
func (v *Verdicts) Settle(ctx context.Context, id, runID bson.ObjectID, rv *taskmodel.Review, round int) error {
	r, err := v.Store.Get(ctx, id)
	if err != nil {
		return err
	}
	a := r.Last()
	if a == nil || a.RunID != runID {
		return ErrNotWaiting
	}
	if a.Session == "" && !r.Taken && r.Verdict != nil && r.Verdict.Summary == summaryOf(rv) {
		v.wake(ctx, id) // the run posts again after a lost answer: it is stored
		return nil
	}
	if !waits(r, a) {
		return ErrNotWaiting // before its points are filed anywhere
	}
	if a.Session != "" { // review_task counted it, in its turn
		return v.store(ctx, r, a, rv, round)
	}
	return InTurn(ctx, v.Turns, r.TaskID, func(ctx context.Context) error { return v.store(ctx, r, a, rv, round) })
}

// store judges the verdict of the attempt a of r and writes it.
func (v *Verdicts) store(ctx context.Context, r *Record, a *Attempt, rv *taskmodel.Review, round int) error {
	id, runID := r.ID, a.RunID
	var err error
	said := *rv
	// What was read and by whom comes from the record, not from the runner.
	said.SHA, said.Repo, said.ReviewerUnknown = r.SHA, r.Repo, false
	if a.Session == "" { // a session posts a comment of its own, which has its name
		said.StartedAt = a.StartedAt
		said.Summary = summaryOf(rv)
		said.Checked = append([]string{fmt.Sprintf("%s review of %s in %s by %s", r.Review, r.ShortSHA(), r.Repo, strings.TrimSpace(a.Model))}, rv.Checked...)
		if v.Round != nil { // that of a session was counted by review_task
			if said.Round, err = v.Round(ctx, r); err != nil {
				return err
			}
		}
	}
	if err = said.Normalize(); err != nil { // refused here, or it could never become a comment
		return errx.Validation(err.Error())
	}
	file := false
	if a.Session == "" && v.Decides != nil { // review_task looked at the one of a session
		if file, err = v.Decides(ctx, r, &said); err != nil {
			return err
		}
	}
	now := utc.Now()
	if a.Session == "" {
		said.DecidedAt = now // its comment comes later, the history is ordered by this
	}
	ok, err := v.Store.Settle(ctx, id, runID, &said, round, file, now)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotWaiting
	}
	v.wake(ctx, id)
	return nil
}

func (v *Verdicts) wake(ctx context.Context, id bson.ObjectID) {
	if err := v.Wake(ctx, id); err != nil {
		logctx.L(ctx, v.Log).Warn("wake the review workflow", zap.String("reaction", id.Hex()), zap.Error(err))
	}
}

// summaryOf keeps the verdict of a run whose summary is missing or too long: nobody is
// there to write it again, and the findings are what counts.
func summaryOf(rv *taskmodel.Review) string {
	s := strings.TrimSpace(rv.Summary)
	if s == "" && len(rv.Points) > 0 {
		s = rv.Points[0].What
	}
	if s == "" {
		s = "No findings."
	}
	if r := []rune(s); len(r) > taskmodel.MaxReviewSummary {
		return strings.TrimSpace(string(r[:taskmodel.MaxReviewSummary-1])) + "…"
	}
	return s
}

// Waker signals a record's workflow.
func Waker(tc client.Client) func(ctx context.Context, id bson.ObjectID) error {
	return func(ctx context.Context, id bson.ObjectID) error {
		return tc.SignalWorkflow(ctx, WorkflowID(id), "", VerdictSignal, nil)
	}
}
