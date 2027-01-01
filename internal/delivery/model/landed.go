package model

import (
	"cmp"
	"slices"
	"strings"
)

// MergeCommit is the commit that brought the pull request to the default branch, nil
// when it is not known to be there.
func (d *Delivery) MergeCommit(p *PR) *Commit {
	i := slices.IndexFunc(d.Commits, func(c Commit) bool { //nolint:gocritic // at most MaxCommits
		return c.OnDefault && c.SHA != "" && (c.SHA == p.MergeSHA || c.SHA == p.LandedSHA) && strings.EqualFold(c.Repo, p.Repo)
	})
	if i < 0 {
		return nil
	}
	return &d.Commits[i]
}

// LandWith records that a pull request which went into another branch came to the default
// one with via, the commit that the merge of that branch made. It reports whether
// anything changed: one that is on the default branch already stays as it is.
func (d *Delivery) LandWith(repo string, number int, via *Commit) bool {
	p := d.FindPR(repo, number)
	if p == nil || p.State != PRMerged || d.MergeCommit(p) != nil {
		return false
	}
	p.LandedSHA = via.SHA
	at := via.reachedDefault()
	d.AddCommit(&Commit{Repo: p.Repo, SHA: via.SHA, Title: via.Title, URL: via.URL, OnDefault: true, At: at, LandedAt: at})
	return true
}

// TakeReleases gives the commit sha the releases that from, the record it came from,
// knows of it, and reports whether anything changed. Their deploy markers may have come
// before this record had the commit, and they do not come again.
func (d *Delivery) TakeReleases(sha string, from *Delivery) bool {
	is := func(c Commit) bool { return c.SHA == sha && c.OnDefault } //nolint:gocritic // at most MaxCommits
	i, j := slices.IndexFunc(d.Commits, is), slices.IndexFunc(from.Commits, is)
	if i < 0 || j < 0 {
		return false
	}
	mine, theirs, changed := &d.Commits[i], &from.Commits[j], false
	if mine.ReleasedAt.IsZero() && !theirs.ReleasedAt.IsZero() {
		mine.ReleasedAt, mine.MarkedAt, changed = theirs.ReleasedAt, theirs.MarkedAt, true
		d.neverWaited(sha, theirs.ReleasedAt)
	}
	for _, dep := range from.Deploys {
		if dep.At.Before(theirs.reachedDefault()) || dep.Env == EnvProduction && theirs.ReleasedAt.IsZero() {
			continue // a release without the commit
		}
		if dep.Env == EnvProduction && !dep.At.Equal(theirs.ReleasedAt) {
			// The latest one is of another commit of that task, and a rollback of this
			// commit would leave it: what is known of this commit counts.
			dep = Deploy{Env: dep.Env, SHA: sha, At: theirs.ReleasedAt, MarkedAt: theirs.MarkedAt}
		}
		k := slices.IndexFunc(d.Deploys, func(x Deploy) bool { return x.Env == dep.Env })
		switch {
		case k < 0:
			d.Deploys, changed = append(d.Deploys, dep), true
		case d.Deploys[k].At.Before(dep.At):
			d.Deploys[k], changed = dep, true
		}
	}
	return changed
}

// LastLanded is the commit of the repo that reached its default branch last among those
// of the records, "" for none. One that only names a task is not its work. Of two that came
// at the same time it is always the same one, in whatever order the records are.
func LastLanded(all []Delivery, repo string) string {
	var last *Commit
	for i := range all {
		for j := range all[i].Commits {
			c := &all[i].Commits[j]
			if !c.OnDefault || c.Mention || c.SHA == "" || !strings.EqualFold(c.Repo, repo) {
				continue
			}
			if last == nil || cmp.Or(c.reachedDefault().Compare(last.reachedDefault()), strings.Compare(c.SHA, last.SHA)) > 0 {
				last = c
			}
		}
	}
	if last == nil {
		return ""
	}
	return last.SHA
}

// OwnWork are the commits that say who did the work which reached a default branch: the
// head of a pull request instead of its merge, which GitHub made. The SHA is empty when
// the head is not known. One that only names the task is not its work.
func (d *Delivery) OwnWork() []Commit {
	var out []Commit
	for i := range d.Commits {
		c := d.Commits[i]
		if !c.OnDefault || c.Mention {
			continue
		}
		for j := range d.PRs {
			if m := d.MergeCommit(&d.PRs[j]); d.PRs[j].State == PRMerged && m != nil && m.SHA == c.SHA {
				c.SHA = d.PRs[j].HeadSHA
				break
			}
		}
		out = append(out, c)
	}
	return out
}
