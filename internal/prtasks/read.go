package prtasks

import (
	"context"
	"fmt"
	"slices"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/pkg/utc"
)

// settle records in every record of the pull request that it is closed or merged. That is
// certain whatever its commits are, and the event that says so may never have come. The
// task of the branch is looked at; for that of a commit the list is read first.
func (a *Activity) settle(ctx context.Context, in *Input, live *model.LivePull) error {
	recs, err := a.records(ctx, in)
	if err != nil {
		return err
	}
	for i := range recs {
		d, _, err := delivery.Change(ctx, a.Records, &recs[i], func(d *model.Delivery) bool {
			at := utc.Now()
			if !d.SettlePR(in.PR.Repo, in.PR.Number, live.Live, live.Merge, at) {
				return false
			}
			d.UpdatedAt = at
			return true
		})
		if err != nil {
			return err
		}
		// Somebody else may have taken it out since the records were read.
		if p := d.FindPR(in.PR.Repo, in.PR.Number); p != nil && p.OfTask(d.TaskKey) {
			if err = a.look(ctx, d); err != nil {
				return err
			}
		}
	}
	return nil
}

// look asks for the look at a task that nothing open holds. It is asked for in every run,
// also when nothing changed: it may have failed after the save.
func (a *Activity) look(ctx context.Context, d *model.Delivery) error {
	if _, all := d.AllMerged(); !all {
		return nil
	}
	if err := a.Merged.Look(ctx, d.TaskID); err != nil {
		return fmt.Errorf("ask for a look at %s: %w", d.TaskKey, err)
	}
	return nil
}

// lookUnproven looks at the tasks of commits that do not wait for the pull request any
// more, when nobody can tell whether their commits went in: no later read will.
func (a *Activity) lookUnproven(ctx context.Context, in *Input) error {
	recs, err := a.records(ctx, in)
	if err != nil {
		return err
	}
	for i := range recs {
		if p := recs[i].FindPR(in.PR.Repo, in.PR.Number); p.Work != "" && p.State == model.PRClosed {
			if err = a.look(ctx, &recs[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// wentIn records the commits of the merge for the task of the branch, when nothing else
// did: the read that its event asks for never began if the event was lost.
func (a *Activity) wentIn(ctx context.Context, in *Input, d *model.Delivery, src *model.PR) error {
	if len(src.Commits) == 0 || !d.FindPR(in.PR.Repo, in.PR.Number).OfTask(d.TaskKey) {
		return nil
	}
	_, _, err := delivery.Change(ctx, a.Records, d, func(d *model.Delivery) bool {
		p := d.FindPR(in.PR.Repo, in.PR.Number)
		if p == nil || p.State != model.PRMerged || p.HeadSHA != src.HeadSHA || len(p.Commits) > 0 {
			return false
		}
		p.Commits, d.UpdatedAt = src.Commits, utc.Now()
		return true
	})
	return err
}

// between is a GitHub that compares two commits. Their difference is the pull request
// at the moment both were read, and it stays the same however the branches move later,
// also when the base moves away and back between two reads of the pull request.
type between interface {
	Between(ctx context.Context, tenantID, repo, base, head string) ([]prcommits.Commit, int, error)
}

// list returns the commits of the pull request that are proven to be under its head. all:
// they are all of them. None and all: GitHub's list is of another head, its pages are of
// two, or the pull request changed meanwhile, so it has to be read again. Not all: GitHub
// does not list the others, so nothing is untied on it.
func (a *Activity) list(ctx context.Context, in *Input, live *model.LivePull) (list []prcommits.Commit, all bool, err error) {
	if b, ok := a.GitHub.(between); ok && live.BaseSHA != "" && live.SHA != "" {
		list, total, err := b.Between(ctx, in.TenantID, in.PR.Repo, live.BaseSHA, live.SHA)
		if err != nil {
			return nil, false, fmt.Errorf("compare the base and the head of PR #%d: %w", in.PR.Number, err)
		}
		now, err := a.Pulls.Pull(ctx, in.TenantID, in.PR.Repo, in.PR.Number)
		if err != nil {
			return nil, false, fmt.Errorf("read PR #%d again: %w", in.PR.Number, err)
		}
		switch {
		case total < 0 || now != *live: // nothing to compare, or the pull request changed
			return nil, true, nil
		case len(list) == total && total == live.Commits:
			return list, true, nil
		case len(list) > 0 && len(list) < total && len(list) == live.Commits:
			// GitHub stops at the newest 10,000, here and in its count of the pull request.
			return list, false, nil
		default: // GitHub counts it from another base
			return nil, true, nil
		}
	}
	list, err = a.GitHub.PRCommits(ctx, in.TenantID, in.PR.Repo, in.PR.Number)
	if err != nil {
		return nil, false, fmt.Errorf("list the commits of PR #%d: %w", in.PR.Number, err)
	}
	now, err := a.Pulls.Pull(ctx, in.TenantID, in.PR.Repo, in.PR.Number)
	if err != nil {
		return nil, false, fmt.Errorf("read PR #%d again: %w", in.PR.Number, err)
	}
	if now != *live || twice(list) {
		return nil, true, nil
	}
	if len(list) == live.Commits {
		if len(prcommits.Under(list, live.SHA)) != len(list) {
			return nil, true, nil
		}
		return list, true, nil
	}
	if len(list) < prcommits.MaxListed || live.Commits < len(list) {
		return nil, true, nil
	}
	// Cut off before the head. What the head is made of tells which of them are in it.
	history, err := a.GitHub.History(ctx, in.TenantID, in.PR.Repo, live.SHA)
	if err != nil {
		return nil, false, fmt.Errorf("read the history of the head of PR #%d: %w", in.PR.Number, err)
	}
	under := prcommits.Under(history, live.SHA)
	return slices.DeleteFunc(list, func(c prcommits.Commit) bool { return !slices.Contains(under, c.SHA) }), false, nil
}

// twice: a commit is in the list more than once, so its pages are of two heads.
func twice(list []prcommits.Commit) bool {
	seen := make(map[string]bool, len(list))
	for i := range list {
		if seen[list[i].SHA] {
			return true
		}
		seen[list[i].SHA] = true
	}
	return false
}
