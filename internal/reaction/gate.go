package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// ByTask lists a task's records, the newest first.
type ByTask interface {
	ByTask(ctx context.Context, taskID bson.ObjectID) ([]Record, error)
}

// Gate says what a review holds. A person passes it: they merge on GitHub and
// close in the browser.
type Gate struct {
	Records ByTask
	Plan    *Planner
	// Said has the verdicts of all reviews; nil: no other review answers a record or
	// stands for a missing one.
	Said Comments
	// Filed has the verdicts of other tasks, whose ok covers a commit too; nil: they do not.
	Filed delivery.Filed
	// Ask has a head without a review planned; nil in the hub, which merges nothing.
	Ask func(ctx context.Context, t *taskmodel.Task, h Head) error
	// Again has the last hand-over planned once more, because a record holds less
	// than it has to; nil: the next hand-over does it.
	Again func(ctx context.Context, taskID bson.ObjectID) error
}

// Hold is the answer about a merge. Why is empty when nothing holds it. Settled:
// waiting does not help, a new commit or a person has to act.
type Hold struct {
	Why     string
	Settled bool
	// HeadOK: a review said ok to the head itself; Why, when there is one, is then about
	// the reviews that the tier asks for.
	HeadOK bool
}

// MergeHold says whether the PR head sha of repo may be merged as far as the
// reviews that iamhero asks for go. A head nobody asked a review for yet is asked
// about here. ok is the review that accepts the head, nil without one: it answers
// a review that ended before it without an ok.
func (g *Gate) MergeHold(ctx context.Context, t *taskmodel.Task, repo, sha string, ok *Accepted) (Hold, error) {
	wanted, gates, err := g.Plan.wanted(ctx, t)
	pending := errors.Is(err, ErrTierPending)
	if err != nil && !pending {
		return Hold{}, err
	}
	pending = pending && gates // with the gates off no tier holds a merge
	all, err := g.Records.ByTask(ctx, t.ID)
	if err != nil {
		return Hold{}, err
	}
	all = counted(all)
	var hold Hold
	asked, weak := map[string]bool{}, false // weak: a record holds less than it has to now
	for i := range all {
		r := &all[i]
		if r.SHA != sha || !strings.EqualFold(r.Repo, repo) {
			continue
		}
		live := now(r, wanted, all)
		asked[r.Review] = true
		// The head itself counts, whatever a later report made stale.
		live.Stale = false
		lost := r.Stale && r.State == StateRequested // the head is back at a commit whose review was stopped
		weak = weak || (live.HoldsMerge() && (lost || live.Holds != r.Holds))
		if !hold.Settled && (live.HoldsMerge() && !ok.answers(r) || ok.refused(r)) {
			hold = Hold{Why: fmt.Sprintf("the %s review of %s %s", r.Review, r.ShortSHA(), r.Says()), Settled: r.State != StateRequested}
		}
	}
	missing := slices.ContainsFunc(wanted, func(w want) bool {
		return !asked[w.Review] && (w.Review != tasktier.ReviewCheck || !asked[tasktier.ReviewCodex]) && (w.Holds == tasktier.HoldsMerge || w.Holds == tasktier.HoldsBoth)
	})
	if missing || weak { // planned again, the record gets its hold; a review that runs goes on
		if err = g.Ask(ctx, t, Head{Repo: repo, SHA: sha}); err != nil {
			return Hold{}, err
		}
	}
	if hold.Why == "" && (missing || pending) {
		hold.Why = "the review of " + sha[:min(8, len(sha))] + " has not started yet"
	}
	return hold, nil
}

// now is the record with the hold it has to have at this moment: the setting or
// the tier may ask for more than when it was made. An ok stays an ok.
func now(r *Record, wanted []want, all []Record) Record {
	live := *r
	for _, w := range wanted {
		if w.isFor(r, all) {
			live.Holds = Strictest(live.Holds, w.Holds)
		}
	}
	return live
}

// HoldsClose says why an agent may not close the task; "" = it may.
func (g *Gate) HoldsClose(ctx context.Context, t *taskmodel.Task) (string, error) {
	all, err := g.Records.ByTask(ctx, t.ID)
	if err != nil {
		return "", err
	}
	all = counted(all)
	wanted, gates, err := g.Plan.wanted(ctx, t)
	pending := errors.Is(err, ErrTierPending)
	if err != nil && !pending {
		return "", err
	}
	for i := range all {
		if r := now(&all[i], wanted, all); r.HoldsClose() {
			foreign, ferr := g.ofOthers(ctx, t, r.SHA)
			if ferr != nil {
				return "", ferr
			}
			if foreign {
				continue // asked for, or sent back, before iamhero knew whose commit it is
			}
			done, aerr := g.answered(ctx, t.ID, &r)
			if aerr != nil {
				return "", aerr
			}
			if done {
				continue
			}
			if r.Holds != all[i].Holds && g.Again != nil {
				if err = g.Again(ctx, t.ID); err != nil {
					return "", err
				}
			}
			return fmt.Sprintf("the %s review of %s %s", r.Review, r.ShortSHA(), r.Says()), nil
		}
	}
	for _, w := range wanted {
		if w.Holds != tasktier.HoldsClose && w.Holds != tasktier.HoldsBoth {
			continue
		}
		work, werr := g.unreviewed(ctx, t, all, w.Review)
		if werr != nil {
			return "", werr
		}
		if work != "" {
			return "it needs a " + w.Review + " review, and " + work + " has none yet (hand the task over with report_progress to get one)", nil
		}
	}
	if pending && gates {
		return "the reviews it needs are not known yet: its diff is still being read", nil
	}
	return "", nil
}

// unreviewed names work of the task that no current record of the kind is about, for
// a check also none of a codex review, and that no ok on the task accepts either:
// a commit of the last hand-over, or the head of an open PR.
func (g *Gate) unreviewed(ctx context.Context, t *taskmodel.Task, all []Record, kind string) (string, error) {
	of := slices.DeleteFunc(slices.Clone(all), func(r Record) bool {
		return r.Review != kind && (kind != tasktier.ReviewCheck || r.Review != tasktier.ReviewCodex)
	})
	covered := func(sha string) bool {
		return replaced(of, sha) || slices.ContainsFunc(of, func(r Record) bool { return !r.Stale && r.names(sha) })
	}
	report, err := g.Plan.Reports.LastHandOver(ctx, t.ID)
	if err != nil {
		return "", err
	}
	rec, err := g.Plan.delivered(ctx, t)
	if err != nil {
		return "", err
	}
	lacks := g.lacksOK(ctx, t.ID, rec, kind)
	repos, err := g.Plan.Settings.Repos(ctx, t.ProjectID)
	if err != nil {
		return "", fmt.Errorf("list the project's repos: %w", err)
	}
	reported := false
	if report != nil && report.Report != nil {
		for i := range report.Report.Commits {
			reported = true
			sha := report.Report.Commits[i].SHA
			if covered(sha) || leftOut(of, rec, sha) || skipped(of, rec, report, repos, &report.Report.Commits[i]) {
				continue
			}
			if work, lerr := lacks("commit "+sha[:min(8, len(sha))], sha); lerr != nil || work != "" {
				return work, lerr
			}
		}
	}
	for _, h := range openHeads(rec, nil, reportedIn(report)...) {
		if !slices.Contains(repos, h.Repo) || covered(h.SHA) {
			continue
		}
		if work, lerr := lacks("the PR head "+h.SHA[:min(8, len(h.SHA))], h.SHA); lerr != nil || work != "" {
			return work, lerr
		}
	}
	if !reported && len(of) == 0 && (len(rec.PRs) > 0 || len(rec.Commits) > 0) {
		all, rerr := g.reported(ctx, t)
		if rerr != nil {
			return "", rerr
		}
		for _, sha := range allWork(rec, all) {
			if lack, lerr := lacks("its work", sha); lerr != nil || lack != "" {
				return lack, lerr
			}
		}
	}
	return "", nil
}

// replaced: the commit had a review, and a later one of its repo has it now.
func replaced(all []Record, sha string) bool {
	for i := range all {
		old := &all[i]
		if old.Stale && old.names(sha) {
			return slices.ContainsFunc(all, func(r Record) bool { return !r.Stale && r.Repo == old.Repo })
		}
	}
	return false
}
