package reaction

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// noReview says on the task why something of its hand-over has no review, once per hand-over. It is
// planned again after a push, by a sweep or after a verdict: then all of it may have had
// a review since, or somebody is at it.
func (k *Worker) noReview(ctx context.Context, t *taskmodel.Task, in *PlanInput, did *result) error {
	p := k.Planner
	if len(did.skipped) == 0 || did.idle || did.waits || p.Said == nil || in.Head != nil || in.OnlyFixes || t.WorkStatus() != taskmodel.StatusReview {
		return nil
	}
	reports, err := p.Said.HandOvers(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("load the hand-overs: %w", err)
	}
	of := strconv.Itoa(t.Round())
	if len(reports) > 0 {
		of += "-" + newest(reports).ID.Hex()
	}
	ends, err := p.ends(ctx, t, reports)
	if err != nil {
		return err
	}
	read, err := p.readSince(ctx, t, handedOverAt(t, reports))
	if err != nil {
		return err
	}
	if len(ends) == 0 && len(did.records) > 0 { // a pushed fix is what was handed over
		return nil
	}
	what := "a commit"
	if len(ends) > 0 {
		ends = slices.DeleteFunc(ends, func(e end) bool {
			return slices.ContainsFunc(e.shas, func(sha string) bool { return did.covers(sha) || read(sha) })
		})
		if len(ends) == 0 {
			return nil
		}
		names := make([]string, len(ends))
		for i := range ends {
			names[i] = ends[i].name()
		}
		what = strings.Join(names, ", ")
	}
	return k.Effects.NoReview(ctx, t.ID, of, what, strings.Join(did.skipped, "; "))
}

// readSince tells of a commit whether a review of it was asked for or gave its verdict
// after the time, goes on now, or said ok at any time. What is about another commit does not count.
func (p *Planner) readSince(ctx context.Context, t *taskmodel.Task, at time.Time) (func(sha string) bool, error) {
	said, err := p.Said.Verdicts(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return nil, fmt.Errorf("load the verdicts: %w", err)
	}
	all, err := p.Store.ByTask(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	counted, _ := lastSaid(slices.Clone(said))
	return func(sha string) bool {
		of := slices.DeleteFunc(slices.Clone(counted), func(c *taskmodel.Comment) bool { return !SameCommit(c.Review.SHA, sha) })
		if len(of) > 0 && newest(of).Review.Verdict == taskmodel.ReviewOK {
			return true
		}
		return t.ReviewHold.ActiveAt(utc.Now()) && !t.ReviewHold.CommitOnly && SameCommit(t.ReviewHold.SHA, sha) ||
			slices.ContainsFunc(said, func(c *taskmodel.Comment) bool {
				return c.CreatedAt.After(at) && c.Review != nil && SameCommit(c.Review.SHA, sha)
			}) ||
			slices.ContainsFunc(all, func(r Record) bool { return r.CreatedAt.After(at) && !r.setAside() && r.names(sha) }) //nolint:gocritic // a few
	}, nil
}

func newest(cs []*taskmodel.Comment) *taskmodel.Comment {
	return slices.MaxFunc(cs, func(a, b *taskmodel.Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
}

// handedOverAt is the time of the last hand-over: a report, or a move to review.
func handedOverAt(t *taskmodel.Task, reports []*taskmodel.Comment) (at time.Time) {
	if len(reports) > 0 {
		at = newest(reports).CreatedAt
	}
	for i := range t.StatusHistory {
		if c := &t.StatusHistory[i]; !c.Auto && c.To == t.Status && c.ChangedAt.After(at) {
			at = c.ChangedAt
		}
	}
	return at
}
