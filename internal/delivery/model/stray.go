package model

import (
	"slices"
	"strings"
	"time"
)

// StrayPR reports whether p is no pull request of this task: it comes from another
// branch than the task's, no commit in it is the work of this one, and only its title mentioned
// it. One whose branch is not known stays with the task.
func (d *Delivery) StrayPR(p *PR) bool {
	return d.TaskKey != "" && p.Branch != "" && p.Work == "" && !p.OfTask(d.TaskKey)
}

// TieWork records src, the pull request of another task's branch, for this task: work is
// the last commit of this task in it. The commits of a
// merged src tell what went in. It reports whether the record changed.
func (d *Delivery) TieWork(src *PR, work string) bool {
	have := d.FindPR(src.Repo, src.Number)
	same := have != nil && have.State == src.State && have.HeadSHA == src.HeadSHA && have.Base == src.Base &&
		(have.MergeSHA != "" || src.MergeSHA == "")
	if same && have.Work == work && (len(have.Commits) > 0 || len(src.Commits) == 0) {
		return false
	}
	if !same {
		p := *src
		p.HeadChanges, p.HeadTold, p.Looks, p.Looked, p.HeadAt = 0, 0, 0, 0, time.Time{} // they count for the record of the branch's task
		if p.State == PRMerged {
			d.MergePR(&p)
		} else {
			d.SetPR(&p)
		}
	}
	p := d.FindPR(src.Repo, src.Number)
	if p.Work = work; len(p.Commits) == 0 {
		p.Commits = src.Commits
	}
	return true
}

// Leave is the first step of taking pull requests out of the record. Those that are gone
// count as closed from now on, a merged one too: the task waits for none of them, and
// none of them makes it ready to close. The commits that their merges made are only
// mentions, whatever their titles say, so the task needs no review of them. They stay
// until Drop, for the look that the task needs then may have to be asked for again.
// changed: the record has to be saved; left: there is one.
func (d *Delivery) Leave(gone func(*PR) bool) (changed, left bool) {
	d.PRs, d.Commits = slices.Clone(d.PRs), slices.Clone(d.Commits)
	for i := range d.PRs {
		p := &d.PRs[i]
		if !gone(p) {
			continue
		}
		left = true
		if p.State != PRClosed || p.Work != "" {
			p.State, p.Work, changed = PRClosed, "", true
		}
		for j := range d.Commits {
			c := &d.Commits[j]
			if !c.Mention && c.SHA == p.MergeSHA && strings.EqualFold(c.Repo, p.Repo) {
				c.Mention, changed = true, true
			}
		}
	}
	return changed, left
}

// Drop takes the pull requests that are gone out of the record, with what auto-merge
// said of them, and reports whether there was one.
func (d *Delivery) Drop(gone func(*PR) bool) bool {
	var prs, out []PR
	for i := range d.PRs {
		if gone(&d.PRs[i]) {
			out = append(out, d.PRs[i])
		} else {
			prs = append(prs, d.PRs[i])
		}
	}
	if len(out) == 0 {
		return false
	}
	var looks []AutoMerge
	for i := range d.AutoMerges {
		a := &d.AutoMerges[i]
		if !slices.ContainsFunc(out, func(p PR) bool { return p.Number == a.Number && strings.EqualFold(p.Repo, a.Repo) }) { //nolint:gocritic // a few
			looks = append(looks, *a)
		}
	}
	d.PRs, d.AutoMerges = prs, looks
	return true
}
