package model

import (
	"slices"
	"strings"
)

// CommitLive reports whether the commit is on production, and whether the
// record knows it at all. sha may be shortened. A commit of a pull request
// goes live with the commit that the merge of that pull request made.
func (d *Delivery) CommitLive(sha string) (live, known bool) {
	if d == nil || sha == "" {
		return false, false
	}
	is := func(full string) bool {
		return strings.HasPrefix(full, sha) || full != "" && strings.HasPrefix(sha, full)
	}
	for i := range d.Commits {
		if c := &d.Commits[i]; is(c.SHA) {
			known = true
			live = live || c.OnDefault && d.releasedSince(c) || d.liveByMerge(c)
		}
	}
	for i := range d.PRs {
		p := &d.PRs[i]
		if !is(p.HeadSHA) && !is(p.MergeSHA) {
			continue
		}
		known = true
		live = live || d.mergeLive(p.MergeSHA) || d.mergeLive(p.LandedSHA)
	}
	return live, known
}

// liveByMerge: a pull request that c went in with is on production.
func (d *Delivery) liveByMerge(c *Commit) bool {
	for i := range d.PRs {
		if p := &d.PRs[i]; (d.mergeLive(p.MergeSHA) || d.mergeLive(p.LandedSHA)) && d.wentIn(c, p) {
			return true
		}
	}
	return false
}

// InPR reports whether c is part of the pull request p, open or merged, or the
// commit that its merge made: the diff of p has what c changed. A commit that a
// forced push took out of p is not told from one that was never in it.
func (d *Delivery) InPR(c *Commit, p *PR) bool {
	return d.wentIn(c, p) || p.MergeSHA != "" && c.SHA == p.MergeSHA && strings.EqualFold(c.Repo, p.Repo)
}

// wentIn reports whether c is part of the pull request p: GitHub lists it there
// (a merged one), or it is on the trail back from the last commit of p. The order
// in which GitHub told the pushes and the merge does not matter then. The trail
// ends at a forced push and at a commit that is not the task's: what is before
// that is live only when it is in the list.
func (d *Delivery) wentIn(c *Commit, p *PR) bool {
	if !strings.EqualFold(c.Repo, p.Repo) {
		return false
	}
	if slices.Contains(p.Commits, c.SHA) {
		return true
	}
	seen := map[string]bool{}
	for sha := p.HeadSHA; sha != "" && !seen[sha]; {
		if sha == c.SHA {
			return true
		}
		seen[sha] = true
		i := slices.IndexFunc(d.Commits, func(x Commit) bool { return x.SHA == sha && strings.EqualFold(x.Repo, p.Repo) })
		if i < 0 {
			return false
		}
		sha = d.Commits[i].Prev
	}
	return false
}

// mergeLive: the commit that a merge made is on production; "" is no merge.
func (d *Delivery) mergeLive(sha string) bool {
	for i := range d.Commits {
		if c := &d.Commits[i]; sha != "" && c.SHA == sha && c.OnDefault && d.releasedSince(c) {
			return true
		}
	}
	return false
}

// releasedSince: a production deploy of the task's work came after c.
func (d *Delivery) releasedSince(c *Commit) bool {
	for i := range d.Deploys {
		if d.Deploys[i].Env == EnvProduction && !d.Deploys[i].At.Before(c.reachedDefault()) {
			return true
		}
	}
	return false
}

// LiveIn reports whether env has the task's latest merged work: a deploy to
// env, and no commit reached the default branch after it. A task merged
// again after its last deploy is not live until the next deploy: an
// older deploy does not make a newer, undeployed merge look live.
func (d *Delivery) LiveIn(env string) bool {
	if d == nil {
		return false
	}
	for i := range d.Deploys {
		if d.Deploys[i].Env == env && !d.mergedAfter(d.Deploys[i].At) {
			return true
		}
	}
	return false
}
