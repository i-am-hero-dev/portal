package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Target says whether the commit of a record is still the one to review. A
// hand-over names its commit, so only work that nobody handed over can lose it.
type Target interface {
	There(ctx context.Context, t *taskmodel.Task, r *Record) (bool, error)
}

var _ Target = (*Pushed)(nil)

// There implements Target.
func (p *Pushed) There(ctx context.Context, t *taskmodel.Task, r *Record) (bool, error) {
	if !r.Pushed && r.PR == 0 {
		return true, nil
	}
	return p.inPlace(ctx, t, &Fix{Repo: r.Repo, SHA: r.SHA, PR: r.PR, Commits: r.Commits})
}

// inPlace asks GitHub whether the fix is still where it was pushed: in the default
// branch, with no newer work of the task on it, or the last commit of its open pull
// request. What took its place gets a wait of its own.
func (p *Pushed) inPlace(ctx context.Context, t *taskmodel.Task, f *Fix) (bool, error) {
	if f.PR != 0 {
		live, err := p.GitHub.Head(ctx, t.TenantID, f.Repo, f.PR)
		if err != nil {
			return false, fmt.Errorf("read the last commit of PR #%d: %w", f.PR, err)
		}
		if live.State == deliverymodel.PROpen && live.SHA == f.SHA {
			return true, nil
		}
		if err = p.Heads.Read(ctx, t.ID, f.Repo); err != nil {
			return false, fmt.Errorf("have PR #%d read: %w", f.PR, err)
		}
		return false, nil
	}
	in, err := p.Commits.Contains(ctx, t.TenantID, f.Repo, "", f.SHA)
	if err != nil {
		return false, fmt.Errorf("look for %s on the default branch of %s: %w", f.SHA, f.Repo, err)
	}
	if !in {
		return false, nil
	}
	newer, err := p.newerWork(ctx, t, f)
	if err != nil || newer == "" {
		return err == nil, err
	}
	if err = p.Again(ctx, t.ID, delivery.PushedWorkOf{Repo: f.Repo, SHAs: []string{newer}}); err != nil {
		return false, fmt.Errorf("have %s wait for its hand-over: %w", newer, err)
	}
	return false, nil
}

// newerWork is the newest commit of the task on the default branch that was made on
// top of the fix, "" for none. The commits of other tasks do not matter, and
// unfinished ones ask for no review.
func (p *Pushed) newerWork(ctx context.Context, t *taskmodel.Task, f *Fix) (string, error) {
	rec, err := p.Deliveries.Find(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load the delivery record: %w", err)
	}
	// GitHub says what is newer, for each of them: neither the order of the record nor
	// what the fix counts as its own does. A push can be told of late.
	line := ownOnMain(rec, f.Repo)
	for _, sha := range slices.Backward(line) {
		if sha == f.SHA || unfinished(rec, sha) {
			continue
		}
		on, err := p.Commits.Contains(ctx, t.TenantID, f.Repo, sha, f.SHA)
		if err != nil {
			return "", fmt.Errorf("look for %s in %s: %w", f.SHA, sha, err)
		}
		if !on {
			continue
		}
		// A force push may have taken the newer one away again.
		if on, err = p.Commits.Contains(ctx, t.TenantID, f.Repo, "", sha); err != nil {
			return "", fmt.Errorf("look for %s on the default branch of %s: %w", sha, f.Repo, err)
		}
		if on {
			return sha, nil
		}
	}
	return "", nil
}

func unfinished(rec *deliverymodel.Delivery, sha string) bool {
	return slices.ContainsFunc(rec.Commits, func(c deliverymodel.Commit) bool { return c.SHA == sha && deliverymodel.Unfinished(c.Title) })
}

// Still leaves out the fixes that are not there any more.
func (p *Pushed) Still(ctx context.Context, t *taskmodel.Task, fixes []Fix) ([]Fix, error) {
	var out []Fix
	for i := range fixes {
		there, err := p.inPlace(ctx, t, &fixes[i])
		if err != nil {
			return nil, err
		}
		if there {
			out = append(out, fixes[i])
		}
	}
	return out, nil
}

// ofPush reports whether one of the pushes was to the pull request.
func ofPush(pushes []Push, pr *deliverymodel.PR) bool {
	return slices.ContainsFunc(pushes, func(x Push) bool {
		return x.PR == pr.Number && strings.EqualFold(x.Repo, pr.Repo)
	})
}
