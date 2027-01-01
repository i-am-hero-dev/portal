package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Fix is work that answers a back and that nobody handed over: a commit of the
// default branch, or the last commit of the task's own pull request PR. It gets a
// review of its own, whatever the last report names.
type Fix struct {
	Repo string `json:"repo"`
	SHA  string `json:"sha"`
	PR   int    `json:"pr,omitempty"`
	// Commits are what the review reads, the oldest first, SHA the last.
	Commits []string `json:"commits,omitempty"`
}

// sameLine: a newer fix of the same line takes the place of the older one.
func (f *Fix) sameLine(o *Fix) bool { return f.Repo == o.Repo && f.PR == o.PR }

// PlanFixes creates the records of the fixes and nothing else: neither the last
// report nor another pull request says anything about them. A fix that a review of a
// newer commit reads, asked for meanwhile, gets none. A fix is read also when neither
// the project nor the tier asks for a review: a review sent the task back, and that
// back has to be answered. The errors are those of Plan.
func (p *Planner) PlanFixes(ctx context.Context, t *taskmodel.Task, person string, fixes []Fix) ([]*Record, error) {
	a, pending, err := p.asking(ctx, t, person, true)
	if err != nil || len(a.wanted) == 0 {
		return nil, err
	}
	repos, err := p.Settings.Repos(ctx, t.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("list the project's repos: %w", err)
	}
	rec, err := p.delivered(ctx, t)
	if err != nil {
		return nil, err
	}
	reported, err := p.Reports.Reported(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("load the reported commits: %w", err)
	}
	var open []*Record
	var planned []Fix
	for i := range fixes {
		f := &fixes[i]
		if !slices.Contains(repos, f.Repo) {
			continue
		}
		read, rerr := p.readByNewer(ctx, t, f, rec, a.all)
		if rerr != nil {
			return nil, rerr
		}
		if read {
			continue
		}
		c, ferr := p.Commits.Find(ctx, t.TenantID, f.Repo, f.SHA)
		if ferr != nil {
			return nil, fmt.Errorf("find %s in %s: %w", f.SHA, f.Repo, ferr)
		}
		of, own := *a, ofTask(rec, c.SHA, reported)
		if !own {
			of.wanted = forRelease(a.wanted)
		}
		got, over, _, rerr := p.request(ctx, &of, &work{repo: f.Repo}, &piece{sha: c.SHA, at: c.madeAt(), commits: f.Commits, pushed: f.PR == 0, pr: f.PR, forRelease: !own})
		if errors.Is(rerr, errFinishing) {
			pending, rerr = errors.Join(pending, rerr), nil
		}
		if rerr != nil {
			return nil, rerr
		}
		open = append(append(open, got...), over...)
		if own {
			planned = append(planned, *f)
		}
	}
	err = p.retireBefore(ctx, t, rec, a.all, planned)
	if errors.Is(err, errNotStopped) { // none of these may start yet
		return nil, err
	}
	return open, errors.Join(err, pending)
}

// forRelease is what is asked of a commit on main that no report names: the release reads
// the verdict, and nothing of the task waits for it or is answered by it.
func forRelease(wanted []want) []want {
	out := slices.Clone(wanted)
	for i := range out {
		out[i].Holds = tasktier.HoldsNone
	}
	return out
}

// readByNewer: a review of a newer commit that waits, or said ok, reads the fix too.
// The review of a pull request reads only what its branch adds.
func (p *Planner) readByNewer(ctx context.Context, t *taskmodel.Task, f *Fix, rec *deliverymodel.Delivery, all []Record) (bool, error) {
	for i := range all {
		r := &all[i]
		if r.Stale || !r.takesSeat() || r.Repo != f.Repo || SameCommit(r.SHA, f.SHA) || (r.State != StateRequested && r.State != StateOK) {
			continue
		}
		if r.names(f.SHA) {
			return true, nil
		}
		if f.PR != 0 || headOfPR(rec, r.SHA) {
			continue
		}
		if in, err := p.contains(ctx, t, f.Repo, r.SHA, f.SHA); err != nil || in {
			return in, err
		}
	}
	return false, nil
}

// retireBefore makes the reviews stale that the fixes answer. What stays is the
// review of another open pull request, and of a pushed commit that is on the default
// branch and in none of the fixes.
func (p *Planner) retireBefore(ctx context.Context, t *taskmodel.Task, rec *deliverymodel.Delivery, all []Record, fixes []Fix) error {
	keep := map[string][]string{}
	var unread error // of pull requests: their reviews stay
	for i := range fixes {
		keep[fixes[i].Repo] = append(keep[fixes[i].Repo], fixes[i].SHA)
	}
	for i := range all {
		r := &all[i]
		if _, touched := keep[r.Repo]; !touched || r.Stale || slices.Contains(keep[r.Repo], r.SHA) {
			continue
		}
		stays, serr := p.staysBeside(ctx, t, r, rec, fixes)
		if serr != nil && !stays {
			return serr
		}
		unread = errors.Join(unread, serr)
		if stays {
			keep[r.Repo] = append(keep[r.Repo], r.SHA)
		}
	}
	for repo, shas := range keep {
		if err := p.retire(ctx, t.ID, repo, shas); err != nil {
			return err
		}
	}
	return unread
}

// staysBeside asks about the open pull requests first: a fix on the default branch that was
// made on the end of one does not move it. With an error the review stays.
func (p *Planner) staysBeside(ctx context.Context, t *taskmodel.Task, r *Record, rec *deliverymodel.Delivery, fixes []Fix) (bool, error) {
	at := slices.DeleteFunc(slices.Clone(openAt(rec, r.Repo)[r.SHA]), func(number int) bool {
		return slices.ContainsFunc(fixes, func(f Fix) bool { return f.PR == number && f.Repo == r.Repo })
	})
	if stays, err := p.apart(ctx, t, &work{repo: r.Repo, prs: map[string][]int{r.SHA: at}}, r.SHA); stays {
		return true, err
	}
	for i := range fixes {
		if f := &fixes[i]; f.PR == 0 && f.Repo == r.Repo {
			if in, err := p.contains(ctx, t, r.Repo, f.SHA, r.SHA); err != nil || in {
				return false, err
			}
		}
	}
	if !r.Pushed {
		return false, nil
	}
	return p.contains(ctx, t, r.Repo, "", r.SHA)
}

func (p *Planner) contains(ctx context.Context, t *taskmodel.Task, repo, head, sha string) (bool, error) {
	in, err := p.Commits.Contains(ctx, t.TenantID, repo, head, sha)
	if err != nil {
		return false, fmt.Errorf("look for %s in %s: %w", sha, repo, err)
	}
	return in, nil
}

// besidePushed adds the pushed commits whose review still counts to the pieces of a
// hand-over in repo. GitHub says which of two commits is in the other: the times of
// commits do not, after a rebase or from another machine.
func (p *Planner) besidePushed(ctx context.Context, t *taskmodel.Task, w *work, all []Record) ([]piece, error) {
	pieces := w.reviewed()
	last := pieces[len(pieces)-1]
	pieces = pieces[:len(pieces)-1]
	branch, spoken := slices.Contains(w.heads, last.sha), false
	for i := range all {
		r := &all[i]
		if !r.Pushed || r.Stale || r.Repo != w.repo || r.SHA == last.sha || slices.ContainsFunc(pieces, func(o piece) bool { return o.sha == r.SHA }) {
			continue
		}
		if !branch { // the review of a pull request reads only what its branch adds
			in, err := p.contains(ctx, t, w.repo, last.sha, r.SHA)
			if err != nil {
				return nil, err
			}
			if in {
				if r.State == StateRequested { // nobody has read them yet
					last.commits = slices.Concat(slices.DeleteFunc(slices.Clone(r.Commits), func(c string) bool { return slices.Contains(last.commits, c) }), last.commits)
				}
				continue
			}
		}
		there, err := p.contains(ctx, t, w.repo, "", r.SHA)
		if err != nil {
			return nil, err
		}
		if !there {
			continue
		}
		if !branch && !spoken {
			if spoken, err = p.contains(ctx, t, w.repo, r.SHA, last.sha); err != nil {
				return nil, err
			}
		}
		pieces = append(pieces, piece{sha: r.SHA, at: r.CommittedAt, commits: r.Commits, newest: true, pushed: true})
	}
	if !spoken { // else the review of the pushed commit speaks for what was reported
		pieces = append(pieces, last)
	}
	return pieces, nil
}
