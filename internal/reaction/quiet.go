package reaction

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// Grace is how long pushed work waits for another push or its hand-over, from the last push.
const Grace = 3 * time.Minute

// waitLeft is how long the last commit of the pull request still waits.
func waitLeft(pr *deliverymodel.PR, now time.Time) time.Duration {
	if pr.HeadAt.IsZero() { // recorded before the time was, or never pushed to
		return 0
	}
	return max(0, pr.HeadAt.Add(Grace).Sub(now))
}

// clock reads now, nil = the real time.
func clock(now func() time.Time) time.Time {
	if now == nil {
		return utc.Now()
	}
	return now()
}

// lapsed: h is a quiet head, and its pull request was closed, merged or pushed to since.
func (h *Head) lapsed(rec *deliverymodel.Delivery) bool {
	return h.Quiet && !slices.ContainsFunc(rec.PRs, func(pr deliverymodel.PR) bool {
		return pr.State == deliverymodel.PROpen && h.quietFor(&pr)
	})
}

// quietFor: the wait of this very head of pr is over.
func (h *Head) quietFor(pr *deliverymodel.PR) bool {
	return h.Quiet && h.PR == pr.Number && h.Changes == pr.HeadChanges && h.is(&Head{Repo: pr.Repo, SHA: pr.HeadSHA})
}

// waiting are the pull requests whose last commit gets no review yet, whoever asks. Only
// those of the task's own branch: they have a PushedWorkflow that asks at the end of the wait.
type waiting []*deliverymodel.PR

// waitingHeads finds them. A hand-over ends the wait of what was pushed before it, and head
// says of one that its wait is over. report is the last one that names commits.
// alone are all whose last commit nobody handed over, also after the wait.
func (p *Planner) waitingHeads(ctx context.Context, t *taskmodel.Task, rec *deliverymodel.Delivery, report *taskmodel.Comment, head *Head) (waits, alone waiting, err error) {
	pushed := waiting(slices.DeleteFunc(rec.OwnPRs(), func(pr *deliverymodel.PR) bool { return pr.HeadAt.IsZero() }))
	if len(pushed) == 0 {
		return nil, nil, nil
	}
	at := movedToReviewAt(t)
	if report != nil && report.CreatedAt.After(at) {
		at = report.CreatedAt
	}
	if p.Said != nil { // the newest one may name no commit
		reports, err := p.Said.HandOvers(ctx, t.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("load the hand-overs: %w", err)
		}
		if len(reports) > 0 && newest(reports).CreatedAt.After(at) {
			at = newest(reports).CreatedAt
		}
	}
	alone = slices.DeleteFunc(pushed, func(pr *deliverymodel.PR) bool {
		return !at.Before(pr.HeadAt) || namedFirst(pr, report)
	})
	now := clock(p.Now)
	waits = slices.DeleteFunc(slices.Clone(alone), func(pr *deliverymodel.PR) bool {
		return head != nil && head.quietFor(pr) || waitLeft(pr, now) == 0
	})
	return waits, alone, nil
}

// namedFirst: the report names the commit, and GitHub's word about its push came later. An
// old report that names a commit which came back does not count.
func namedFirst(pr *deliverymodel.PR, report *taskmodel.Comment) bool {
	return delivery.Reported(reportedIn(report), pr.HeadSHA) && !slices.Contains(pr.OldHeads, pr.HeadSHA)
}

// movedToReviewAt is when somebody moved the task to review last, zero when it is not there.
func movedToReviewAt(t *taskmodel.Task) (at time.Time) {
	if t.WorkStatus() != taskmodel.StatusReview {
		return at
	}
	for i := range t.StatusHistory {
		if c := &t.StatusHistory[i]; !c.Auto && c.To == taskmodel.StatusReview && c.ChangedAt.After(at) {
			at = c.ChangedAt
		}
	}
	return at
}

func (w waiting) has(h *Head) bool {
	return slices.ContainsFunc(w, func(pr *deliverymodel.PR) bool { return h.is(&Head{Repo: pr.Repo, SHA: pr.HeadSHA}) })
}

func (w waiting) in(repo string) bool {
	return slices.ContainsFunc(w, func(pr *deliverymodel.PR) bool { return strings.EqualFold(pr.Repo, repo) })
}

// leavesOut: h waits, or a commit that waits took its place.
func (w waiting) leavesOut(rec *deliverymodel.Delivery, h *Head) bool {
	return slices.ContainsFunc(w, func(pr *deliverymodel.PR) bool {
		if h.is(&Head{Repo: pr.Repo, SHA: pr.HeadSHA}) {
			return true
		}
		return strings.EqualFold(pr.Repo, h.Repo) && slices.Contains(pr.OldHeads, h.SHA) && len(openAt(rec, h.Repo)[h.SHA]) == 0
	})
}

// heldBack: the reported commit was replaced by one that waits, or is part of it.
func (p *Planner) heldBack(ctx context.Context, t *taskmodel.Task, w waiting, repo, sha string) (bool, error) {
	for _, pr := range w {
		if !strings.EqualFold(pr.Repo, repo) {
			continue
		}
		if slices.Contains(pr.OldHeads, sha) {
			return true, nil
		}
		if in, err := p.contains(ctx, t, repo, pr.HeadSHA, sha); err != nil || in {
			return in, err
		}
	}
	return false, nil
}

// settling says why the last commit of the pull request is not looked at yet: it waits, or
// GitHub has another one. nil = now.
func (p *Pushed) settling(ctx context.Context, tenantID string, rec *deliverymodel.Delivery, pr *deliverymodel.PR) (*Step, error) {
	if left := waitLeft(pr, clock(p.Now)); left > 0 {
		return &Step{Outcome: Later, Why: "a pull request of the task was pushed to a moment ago", In: left}, nil
	}
	live, err := p.GitHub.Head(ctx, tenantID, pr.Repo, pr.Number)
	if err != nil {
		return nil, fmt.Errorf("read the last commit of PR #%d: %w", pr.Number, err)
	}
	if live == pr.Live() {
		return nil, nil //nolint:nilnil // nothing to wait for
	}
	if err = p.Heads.Read(ctx, rec.TaskID, pr.Repo); err != nil {
		return nil, fmt.Errorf("have PR #%d read: %w", pr.Number, err)
	}
	return &Step{Outcome: Later, Why: "a pull request of the task has just changed"}, nil
}

// conflicts: the newest look at the head of pr found that it conflicts with its base.
func conflicts(rec *deliverymodel.Delivery, pr *deliverymodel.PR) bool {
	e := rec.FindAutoMerge(strings.ToLower(pr.Repo), pr.Number, pr.HeadSHA)
	return e != nil && e.Outcome == deliverymodel.AutoMergeConflict
}

// inReview asks for the review of what was pushed to a pull request while its task was in
// review. What the project and the tier ask for is up to the plan. A commit that a hand-over
// had planned meanwhile, or that has a verdict, is left alone.
func (p *Pushed) inReview(ctx context.Context, tenantID string, t *taskmodel.Task, rec *deliverymodel.Delivery, said []*taskmodel.Comment, pushes []Push) (Step, error) {
	out := Step{Outcome: Over}
	records, err := p.Records.ByTask(ctx, t.ID)
	if err != nil {
		return out, fmt.Errorf("load the reviews: %w", err)
	}
	known := reviewed{said: said, records: slices.DeleteFunc(counted(records), func(r Record) bool { return r.Stale })} //nolint:gocritic // a few
	for _, pr := range rec.OwnPRs() {
		if !ofPush(pushes, pr) {
			continue
		}
		wait, werr := p.settling(ctx, tenantID, rec, pr)
		if werr != nil {
			return out, werr
		}
		if wait != nil {
			out = *wait
			continue
		}
		if t.WorkStatus() != taskmodel.StatusReview && conflicts(rec, pr) {
			continue // a conflict sent the task back and ended the reviews of this head
		}
		// One that came back is planned all the same: its tests are noted as unknown since.
		if known.asked(pr.HeadSHA) && !slices.Contains(pr.OldHeads, pr.HeadSHA) {
			continue
		}
		in := PlanInput{TenantID: tenantID, TaskID: t.ID.Hex(), Person: actor.OwnerOr(ctx, tenantID), Head: &Head{Repo: strings.ToLower(pr.Repo), SHA: pr.HeadSHA, Quiet: true, PR: pr.Number, Changes: pr.HeadChanges}}
		if err = p.Plan(ctx, in); err != nil {
			return out, err
		}
	}
	return out, nil
}
