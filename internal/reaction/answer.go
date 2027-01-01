package reaction

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// TaskVerdicts reads the verdicts of tasks.
type TaskVerdicts interface {
	Verdicts(ctx context.Context, taskIDs []bson.ObjectID) ([]*taskmodel.Comment, error)
}

// History reads the verdicts of tasks, and when a task was handed over.
type History interface {
	TaskVerdicts
	// HandOvers are all reports that handed the task over, also those that name no commit.
	HandOvers(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
}

// lastSaid leaves out the verdicts that decide nothing. last is the newest one, nil
// without any.
func lastSaid(said []*taskmodel.Comment) (counted []*taskmodel.Comment, last *taskmodel.Comment) {
	counted = slices.DeleteFunc(said, func(c *taskmodel.Comment) bool { return !counts(c.Review) })
	if len(counted) == 0 {
		return nil, nil
	}
	return counted, newest(counted)
}

// answered returns what was said of the task when its last hand-over answers a review
// that sent it back, else nil. Such work is read whatever the project and the tier ask
// for, like a Fix, and nobody has to wait for a hand-over any more.
func (p *Planner) answered(ctx context.Context, t *taskmodel.Task) (*reviewed, error) {
	if p.Said == nil {
		return nil, nil //nolint:nilnil // nobody knows
	}
	said, err := p.Said.Verdicts(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return nil, fmt.Errorf("load the verdicts: %w", err)
	}
	said, last := lastSaid(said)
	if last == nil || last.Review.Verdict != taskmodel.ReviewBack {
		return nil, nil //nolint:nilnil // it answers none
	}
	reports, err := p.Said.HandOvers(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("load the hand-overs: %w", err)
	}
	reported := slices.ContainsFunc(reports, func(c *taskmodel.Comment) bool { return c.CreatedAt.After(last.CreatedAt) })
	if !reported && !movedToReviewAfter(t, last.CreatedAt) {
		return nil, nil //nolint:nilnil // the answer is still to come
	}
	return &reviewed{said: said}, nil
}

// movedToReviewAfter: a hand-over may name no commit, or be only a move of the task. A move
// that iamhero made (Auto) is none.
func movedToReviewAfter(t *taskmodel.Task, back time.Time) bool {
	return t.WorkStatus() == taskmodel.StatusReview && slices.ContainsFunc(t.StatusHistory, func(c taskmodel.StatusChange) bool {
		return !c.Auto && c.To == t.Status && c.ChangedAt.After(back)
	})
}

// result is what a plan did.
type result struct {
	made    bool      // a record that was not there before
	waits   bool      // a pushed commit is left out until nothing was pushed for Grace
	idle    bool      // nothing is asked for, and there is nothing to read
	records []*Record // of the commits that were planned, new or from an earlier plan
	spoken  []string  // commits that the review of another one speaks for
	skipped []string  // why a commit has none of these, or the plan no commit
}

// note takes a record that was asked for; made: this plan stored it.
func (s *result) note(r *Record, made bool) {
	s.made = s.made || made
	s.records = append(s.records, r)
}

// covers: a review that the plan made or found reads the commit.
func (s *result) covers(sha string) bool {
	return slices.ContainsFunc(s.spoken, func(o string) bool { return SameCommit(o, sha) }) ||
		slices.ContainsFunc(s.records, func(r *Record) bool { return r.names(sha) })
}

// speaks keeps what of the work is no piece of its own: see besidePushed.
func (s *result) speaks(w *work, pieces []piece) {
	for _, own := range w.reviewed() {
		if !slices.ContainsFunc(pieces, func(o piece) bool { return o.sha == own.sha }) {
			s.spoken = append(append(s.spoken, own.sha), own.commits...)
		}
	}
}

// reasons are why something has no new review.
func (s *result) reasons() string {
	why := slices.Clone(s.skipped)
	for _, r := range s.records {
		why = append(why, "the "+r.Review+" review of "+r.ShortSHA()+" "+r.Says())
	}
	return strings.Join(why, "; ")
}

// logged writes down why a plan made no record.
func (p *Planner) logged(ctx context.Context, t *taskmodel.Task, s *result) {
	if p.Log != nil && !s.made {
		logctx.L(ctx, p.Log).Info("reaction: the plan made no new review", zap.String("task_key", t.Key), zap.String("task_id", t.ID.Hex()), zap.String("why", s.reasons()))
	}
}

// hasWork: there is something that a review could read.
func (p *Planner) hasWork(ctx context.Context, t *taskmodel.Task) (bool, error) {
	report, err := p.Reports.LastHandOver(ctx, t.ID)
	if err != nil {
		return false, err
	}
	rec, err := p.delivered(ctx, t)
	if err != nil {
		return false, err
	}
	return len(openHeads(rec, nil)) > 0 || (report != nil && report.Report != nil && len(report.Report.Commits) > 0), nil
}
