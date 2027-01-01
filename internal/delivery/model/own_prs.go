package model

import (
	"cmp"
	"slices"
	"strings"

	"iamhero.dev/pkg/taskkey"
)

// OwnPRs are the open pull requests of the task's own branch: what is reviewed
// as the task and merged by iamhero. One that only names the task is not,
// nor is one from a fork, where anybody can give a branch this name.
func (d *Delivery) OwnPRs() []*PR {
	return slices.DeleteFunc(d.unmerged(), func(p *PR) bool { return p.State != PROpen })
}

// MergedOwnPRs are the merged pull requests of the task's own branch.
func (d *Delivery) MergedOwnPRs() []*PR {
	var out []*PR
	for i := range d.PRs {
		if p := &d.PRs[i]; p.State == PRMerged && !p.Fork && p.HeadSHA != "" && p.Branch == taskkey.Branch(d.TaskKey) {
			out = append(out, p)
		}
	}
	return out
}

// OpenPRs are all open pull requests of the task, also those of a branch that
// only names it. One from a fork is not of the task: anybody can open it.
func (d *Delivery) OpenPRs() []*PR {
	var out []*PR
	for i := range d.PRs {
		if p := &d.PRs[i]; p.State == PROpen && !p.Fork {
			out = append(out, p)
		}
	}
	return out
}

// InRepair: the newest verdict on p, whichever head it was about, is a conflict or a
// failed check. A push alone does not end that: its checks have to pass first.
func (d *Delivery) InRepair(p *PR) bool {
	var last *AutoMerge
	for i := range d.AutoMerges {
		if a := &d.AutoMerges[i]; a.Number == p.Number && strings.EqualFold(a.Repo, p.Repo) && (last == nil || !a.At.Before(last.At)) {
			last = a
		}
	}
	return last != nil && (last.Outcome == AutoMergeConflict || last.Outcome == AutoMergeCheckFailed)
}

// Unmerged are the pull requests of the task's own branch that are open or closed.
func (d *Delivery) Unmerged() []*PR { return d.unmerged() }

func (d *Delivery) unmerged() []*PR {
	var out []*PR
	for i := range d.PRs {
		if p := &d.PRs[i]; p.State != PRMerged && !p.Fork && p.HeadSHA != "" && p.Branch == taskkey.Branch(d.TaskKey) {
			out = append(out, p)
		}
	}
	return out
}

// ClosedPRsOf returns the closed pull requests of the task that the commit sha can be
// of when PRForReview names none: GitHub may have one of them open. None for a commit
// of the main branch.
func (d *Delivery) ClosedPRsOf(sha string) []*PR {
	is := func(s string) bool { return strings.HasPrefix(s, sha) }
	of := func(repo string) bool {
		return slices.ContainsFunc(d.Commits, func(c Commit) bool { return is(c.SHA) && strings.EqualFold(c.Repo, repo) }) ||
			slices.ContainsFunc(d.Branches, func(b Branch) bool {
				return is(b.LastSHA) && b.Name == taskkey.Branch(d.TaskKey) && strings.EqualFold(b.Repo, repo)
			})
	}
	if slices.ContainsFunc(d.Commits, func(c Commit) bool { return c.OnDefault && is(c.SHA) }) {
		return nil
	}
	return slices.DeleteFunc(d.unmerged(), func(p *PR) bool {
		return p.State == PROpen || !is(p.HeadSHA) && !slices.ContainsFunc(p.OldHeads, is) && !of(p.Repo)
	})
}

// PRForReview finds what a review of the commit sha (7 digits or more) is about.
// pr: the open pull request of the task whose last commit it is. passed: the one
// that has moved on from it, so a review of it would accept nothing. One into the
// default branch comes first, whichever was opened first. Both nil: a
// commit of the main branch, of another branch, or one nobody has told of.
func (d *Delivery) PRForReview(sha string) (pr, passed *PR) {
	own := d.OwnPRs()
	slices.SortStableFunc(own, func(a, b *PR) int { return cmp.Compare(min(len(a.Base), 1), min(len(b.Base), 1)) })
	for _, p := range own {
		if strings.HasPrefix(p.HeadSHA, sha) {
			return p, nil
		}
	}
	if slices.ContainsFunc(d.Commits, func(c Commit) bool { return c.OnDefault && strings.HasPrefix(c.SHA, sha) }) {
		return nil, nil // it is on main, whatever branch it was on before
	}
	// was finds the pull request that had the commit as its head before. A forced
	// push may have left it out of the commits.
	was := func(of func(p *PR) bool) *PR {
		for _, p := range own {
			if of(p) && slices.ContainsFunc(p.OldHeads, func(old string) bool { return strings.HasPrefix(old, sha) }) {
				return p
			}
		}
		return nil
	}
	for i := range d.Branches {
		b := &d.Branches[i]
		if !strings.HasPrefix(b.LastSHA, sha) {
			continue
		}
		// GitHub can tell of the new head before the push: the branch is behind then.
		return nil, was(func(p *PR) bool { return strings.EqualFold(p.Repo, b.Repo) && p.Branch == b.Name })
	}
	if p := was(func(*PR) bool { return true }); p != nil {
		return nil, p
	}
	for i := range d.Commits {
		c := &d.Commits[i]
		if c.OnDefault || !strings.HasPrefix(c.SHA, sha) {
			continue
		}
		for _, p := range own {
			if strings.EqualFold(p.Repo, c.Repo) {
				return nil, p
			}
		}
	}
	return nil, nil
}

// Trail lists the commits of p, the last one first, from what the pushes told.
// ok: they are all of them, back to where the branch began.
func (d *Delivery) Trail(p *PR) (shas []string, ok bool) {
	for sha := p.HeadSHA; sha != "" && !slices.Contains(shas, sha); {
		i := slices.IndexFunc(d.Commits, func(c Commit) bool { return c.SHA == sha && strings.EqualFold(c.Repo, p.Repo) })
		if i < 0 {
			return shas, false
		}
		shas = append(shas, sha)
		if d.Commits[i].Start {
			return shas, true
		}
		sha = d.Commits[i].Prev
	}
	return shas, false
}

// OpenPR is the first open pull request of the task, nil without one. A task
// can have one next to work that is merged or live.
func (d *Delivery) OpenPR() *PR {
	if d == nil {
		return nil
	}
	for i := range d.PRs {
		if d.PRs[i].State == PROpen {
			return &d.PRs[i]
		}
	}
	return nil
}
