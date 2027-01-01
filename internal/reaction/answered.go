package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Comments lists what was said on a task, the oldest first.
type Comments interface {
	FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
}

// answered reports whether the ok of another review took the place of the record,
// which is over without one: whoever asked for that review, and also when the setting
// that asked for this one is off by now, so that no plan replaces it. A security review
// looks for something else than the others, so none of them answers it.
func (g *Gate) answered(ctx context.Context, taskID bson.ObjectID, r *Record) (bool, error) {
	if g.Said == nil || r.State == StateRequested || r.State == StateOK || r.Review == tasktier.ReviewSecurity {
		return false, nil
	}
	comments, err := g.Said.FindByTaskID(ctx, taskID)
	if err != nil {
		return false, fmt.Errorf("load the verdicts: %w", err)
	}
	rec, err := g.Plan.Deliveries.Find(ctx, taskID)
	if err != nil && !errors.Is(err, delivery.ErrNotFound) {
		return false, fmt.Errorf("load the delivery record: %w", err)
	}
	ended := &taskmodel.EndedReview{
		SHA: r.SHA, Started: r.CreatedAt, Ended: r.ended(), NoVerdict: r.State != StateBack && r.anyModel(), CodexOnly: r.Review == tasktier.ReviewCodex && !r.AnyModel,
		Beside: func(sha string) bool { return rec != nil && standsBeside(rec, r, sha) },
	}
	var own []taskmodel.Line
	if rec != nil {
		own = delivery.Lines(rec)
	}
	ended.Needs = taskmodel.MergedNeeds(own, r.SHA) // nil keeps a later commit standing for it
	if taskmodel.OKAnswers(comments, ended) != nil {
		return true, nil
	}
	all, lines, err := g.withElsewhere(ctx, taskID, comments, rec, r.SHA, ended.CodexOnly)
	if err != nil {
		return false, err
	}
	ended.Needs = unmet(comments, ended, taskmodel.Needs(lines, r.SHA))
	return taskmodel.OKAnswers(all, ended) != nil, nil
}

// unmet leaves the needs that the task's own verdicts do not meet: what is borrowed for one
// reopens no other. All of them when every one is met alone, so that the others' still count.
func unmet(own []*taskmodel.Comment, ended *taskmodel.EndedReview, needs []taskmodel.Need) []taskmodel.Need {
	left := slices.DeleteFunc(slices.Clone(needs), func(n taskmodel.Need) bool {
		one := *ended
		one.Needs = []taskmodel.Need{n}
		return taskmodel.OKAnswers(own, &one) != nil
	})
	if len(left) == 0 {
		return needs
	}
	return left
}

// LacksCodex: something waits for the review of the commit that only Codex can give, and
// nobody gave it. The ok of another model does not answer it, and neither does one of Codex
// from before ended, when that review was given up. Like for the merge, a record that newer
// work replaced counts again when its commit is the head of an open pull request: a push
// took the branch back to it. rec is the delivery record of the task, nil without one.
func LacksCodex(rs []Record, rec *deliverymodel.Delivery, sha string) (ended time.Time, lacks bool) {
	var heads []Head
	if rec != nil {
		heads = openHeads(rec, nil)
	}
	for i := range rs {
		r := &rs[i]
		if r.Review != tasktier.ReviewCodex || r.AnyModel || r.State != StateFailed && r.State != StateExpired || !SameCommit(r.SHA, sha) {
			continue
		}
		waits := r.Holds != tasktier.HoldsNone
		if r.Stale {
			waits = (r.Holds == tasktier.HoldsMerge || r.Holds == tasktier.HoldsBoth) &&
				slices.ContainsFunc(heads, func(h Head) bool { return SameCommit(h.SHA, r.SHA) && strings.EqualFold(h.Repo, r.Repo) })
		}
		if waits {
			lacks = true
			if at := r.ended(); at.After(ended) {
				ended = at
			}
		}
	}
	return ended, lacks
}

// standsBeside: the commit of the record is still the end of work of its own next to
// sha: the head of an open pull request, or work in another repo.
func standsBeside(rec *deliverymodel.Delivery, r *Record, sha string) bool {
	if slices.ContainsFunc(openHeads(rec, nil), func(h Head) bool { return SameCommit(h.SHA, r.SHA) }) {
		return true
	}
	for i := range rec.Commits {
		if c := &rec.Commits[i]; SameCommit(c.SHA, sha) {
			return !strings.EqualFold(c.Repo, r.Repo)
		}
	}
	for i := range rec.PRs {
		if pr := &rec.PRs[i]; SameCommit(pr.HeadSHA, sha) || SameCommit(pr.MergeSHA, sha) {
			return !strings.EqualFold(pr.Repo, r.Repo)
		}
	}
	return false
}
