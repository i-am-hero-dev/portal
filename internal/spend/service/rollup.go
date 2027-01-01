package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/llmprice"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	kindSessions = "sessions"
	kindRuns     = "runs"
	// overlap is read again each time: a write is stamped a moment before it
	// is stored, so one that was still under way is not missed.
	overlap = 2 * time.Minute
	// markEvery is how many sources are done between two stored marks, so a
	// first pass that is cut goes on instead of starting over.
	markEvery = 50
	// rowsVersion goes up when the rows get new fields or are counted anew: the mark then differs
	// and every row is made again, as with other prices.
	rowsVersion = "+models+switch"
)

// Rollup keeps the spend of every task by hour. Each pass takes the sessions
// and runs written since the last one and makes all their rows again, so a
// repeated pass never counts anything twice. The first pass reads everything:
// it is the back-fill.
type Rollup struct {
	store    spend.HourStore
	runs     spend.ChangedRuns
	sessions spend.ChangedSessions
	announce spend.Announcer
	prices   string
	log      *zap.Logger
	now      func() time.Time
}

// NewRollup creates the roll-up.
func NewRollup(store spend.HourStore, runs spend.ChangedRuns, sessions spend.ChangedSessions, announce spend.Announcer, log *zap.Logger) *Rollup {
	return &Rollup{store: store, runs: runs, sessions: sessions, announce: announce, prices: llmprice.CheckedOn, log: log, now: utc.Now}
}

// WithPrices sets the date of the price table (tests).
func (r *Rollup) WithPrices(date string) *Rollup {
	r.prices = date
	return r
}

// WithNow sets the clock (tests).
func (r *Rollup) WithNow(now func() time.Time) *Rollup {
	r.now = now
	return r
}

// source is one changed session or run.
type source struct {
	tenant, name string
	at           time.Time
	rows         func(ctx context.Context) ([]model.HourSpend, error)
}

// lister lists the sources written between two moments; a zero until is "up to now".
type lister func(ctx context.Context, from, until time.Time) ([]source, error)

// projectOf names a project and its tenant.
type projectOf struct {
	tenant  string
	project bson.ObjectID
}

// Run makes one pass; beat is called after every source. A kind that fails
// does not stop the other one, and one source that fails stops nothing: it is
// tried again on later passes.
func (r *Rollup) Run(ctx context.Context, beat func()) error {
	return errors.Join(
		r.pass(ctx, kindSessions, r.changedSessions, beat),
		r.pass(ctx, kindRuns, r.changedRuns, beat),
	)
}

func (r *Rollup) pass(ctx context.Context, kind string, list lister, beat func()) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("spend by hour, %s: %w", kind, err)
		}
	}()
	mark, err := r.store.Mark(ctx, kind)
	if err != nil {
		return err
	}
	if made := r.prices + rowsVersion; mark.Prices != made {
		mark = model.Mark{Prices: made} // other prices or rows: everything again
	}
	since := mark.At
	if !since.IsZero() {
		since = since.Add(-overlap)
	}
	todo, err := list(ctx, since, time.Time{})
	if err != nil {
		return err
	}
	again, gone := r.failedBefore(ctx, list, &mark, since, beat)
	if gone {
		if err := r.store.SetMark(ctx, kind, mark); err != nil {
			return err
		}
	}
	todo = slices.DeleteFunc(todo, func(s source) bool { return r.waits(&mark, s) })
	todo = append(todo, again...)
	slices.SortFunc(todo, func(a, b source) int { return a.at.Compare(b.at) })

	changed := map[projectOf]bool{}
	defer func() { r.tell(ctx, changed) }() // also when the pass is cut: the next one finds these rows unchanged
	for i, s := range todo {
		failed := r.replace(ctx, s, changed)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !r.note(ctx, &mark, kind, s, failed) {
			return errors.Join(fmt.Errorf("%d sources failed, the pass stops here", maxFailed), r.store.SetMark(ctx, kind, mark))
		}
		if s.at.After(mark.At) {
			mark.At = s.at
		}
		// A failure is stored at once. When the database is the reason, that
		// fails too, and the next pass starts from the last stored mark.
		if failed != nil || (i+1)%markEvery == 0 || i == len(todo)-1 {
			r.tell(ctx, changed)
			if err := r.store.SetMark(ctx, kind, mark); err != nil {
				return err
			}
		}
		beat()
	}
	return nil
}

// tell announces the changed projects and empties the set.
func (r *Rollup) tell(ctx context.Context, changed map[projectOf]bool) {
	for p := range changed {
		r.announce.SpendChanged(context.WithoutCancel(ctx), p.tenant, p.project)
	}
	clear(changed)
}

func (r *Rollup) replace(ctx context.Context, s source, changed map[projectOf]bool) error {
	if s.tenant == "" {
		return errors.New("the source has no tenant")
	}
	ctx = tenant.Set(ctx, s.tenant)
	rows, err := s.rows(ctx)
	if err != nil {
		return err
	}
	ids := make([]bson.ObjectID, 0, len(rows))
	for i := range rows {
		if !slices.Contains(ids, rows[i].TaskID) {
			ids = append(ids, rows[i].TaskID)
		}
	}
	projects, err := r.store.Projects(ctx, ids)
	if err != nil {
		return err
	}
	known := rows[:0]
	for _, row := range rows {
		if p, ok := projects[row.TaskID]; ok {
			row.ProjectID = p
			known = append(known, row)
		}
	}
	touched, err := r.store.Replace(ctx, s.name, known)
	for _, p := range touched {
		changed[projectOf{s.tenant, p}] = true
	}
	return err
}
