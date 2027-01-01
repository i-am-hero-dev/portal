package model

import (
	"slices"
	"time"
)

// SetDeploy records the latest release to an environment (one entry per env), which
// has the commits shas, and reports whether anything changed. The same sha again (a
// repeated marker run) keeps the first time, so "live since" does not drift; only
// MarkedAt moves then, which is no change to tell of but has to be saved.
func (d *Delivery) SetDeploy(dep Deploy, shas map[string]bool) bool {
	changed := false
	for i := range d.Commits {
		if c := &d.Commits[i]; dep.Env == EnvProduction && c.OnDefault && shas[c.SHA] {
			if c.ReleasedAt.IsZero() {
				c.ReleasedAt, changed = dep.At, true
			}
			c.MarkedAt = dep.At
		}
	}
	dep.MarkedAt = dep.At
	i := slices.IndexFunc(d.Deploys, func(x Deploy) bool { return x.Env == dep.Env })
	switch {
	case i < 0:
		d.Deploys = append(d.Deploys, dep)
	case d.Deploys[i].SHA == dep.SHA:
		d.Deploys[i].MarkedAt = dep.At
		return changed
	default:
		d.Deploys[i] = dep
	}
	return true
}

// DropDeploy forgets the release to env, which took the commits shas away at the time
// at, and reports whether there was one: env went back to a release without the task's
// latest work. What a marker after at said stays, and is live since that one.
func (d *Delivery) DropDeploy(env string, shas map[string]bool, at time.Time) bool {
	changed := false
	drop := func(since *time.Time, marked time.Time) {
		if since.IsZero() || since.After(at) {
			return
		}
		*since, changed = time.Time{}, true
		if marked.After(at) {
			*since = marked
		}
	}
	for i := range d.Deploys {
		if x := &d.Deploys[i]; x.Env == env {
			drop(&x.At, x.MarkedAt)
		}
	}
	d.Deploys = slices.DeleteFunc(d.Deploys, func(x Deploy) bool { return x.Env == env && x.At.IsZero() })
	for i := range d.Commits {
		if c := &d.Commits[i]; env == EnvProduction && shas[c.SHA] {
			drop(&c.ReleasedAt, c.MarkedAt)
		}
	}
	return changed
}

// MergesLive tells of a task with a merged pull request whether production has the
// commits of all its merges, and since when. While another one is open it has not.
func (d *Delivery) MergesLive() (since time.Time, live bool) {
	merged, all := d.AllMerged()
	if !all {
		return time.Time{}, false
	}
	for _, p := range merged {
		if d.Deployed != nil && !slices.Contains(d.Deployed, p.Repo) && d.mergeReleased(p).IsZero() {
			continue // a library: no release ever brings it, and none is waited for
		}
		at := d.mergeReleased(p)
		if at.IsZero() {
			return time.Time{}, false
		}
		if at.After(since) {
			since = at
		}
	}
	return since, true
}

// Unmarked is how long after the last merge a deploy marker of it is expected.
const Unmarked = 24 * time.Hour

// NotLive are the merged pull requests whose merge is not on production.
func (d *Delivery) NotLive() []*PR {
	merged, _ := d.AllMerged()
	return slices.DeleteFunc(merged, func(p *PR) bool { return !d.mergeReleased(p).IsZero() })
}

// NotLiveRepos are their repos, each once.
func (d *Delivery) NotLiveRepos() []string {
	var out []string
	for _, p := range d.NotLive() {
		if !slices.Contains(out, p.Repo) {
			out = append(out, p.Repo)
		}
	}
	return out
}

// ToDeploy are those of NotLive that a deploy is waited for: deployed are the repos that
// came to production before. No marker would ever name a merge of another one.
func (d *Delivery) ToDeploy(deployed []string) []*PR {
	return slices.DeleteFunc(d.NotLive(), func(p *PR) bool { return !slices.Contains(deployed, p.Repo) })
}

// CheckedFrom is the earliest time of a production check that says something about
// the merged pull requests: when production got the last of them. deployed is false
// while a merge has no release that is known: then no check counts, however late it
// ran, because it may have looked at the release before. A zero time that is deployed:
// the task has no merged pull request to wait for, any check counts.
func (d *Delivery) CheckedFrom() (since time.Time, deployed bool) {
	if since, deployed = d.MergesLive(); deployed {
		return since, true
	}
	return time.Time{}, d.MarkerDue().IsZero()
}

// MarkerDue is when somebody should be told that no deploy marker has the merges of
// the task, zero when none is waited for. It says nothing about what is live.
func (d *Delivery) MarkerDue() time.Time {
	var last time.Time
	if !d.AwaitsDeploy() {
		return last
	}
	for i := range d.PRs { // also one that went into another branch and no further
		p := &d.PRs[i]
		if p.State != PRMerged || p.Fork {
			continue
		}
		at := p.At
		if c := d.MergeCommit(p); p.LandedSHA != "" && c != nil {
			at = c.reachedDefault() // days after it was merged, maybe
		}
		if at.After(last) {
			last = at
		}
	}
	if last.IsZero() {
		return last
	}
	return last.Add(Unmarked)
}

// mergeReleased is when the commit that merged p came to production, zero when it
// did not.
func (d *Delivery) mergeReleased(p *PR) time.Time {
	c := d.MergeCommit(p)
	if c == nil {
		return time.Time{}
	}
	return d.released(c)
}

// released is when the commit c came to production, zero when it did not. A record that
// was released before ReleasedAt was kept goes by the time.
func (d *Delivery) released(c *Commit) time.Time {
	switch {
	case !c.ReleasedAt.IsZero():
		return c.ReleasedAt
	case slices.ContainsFunc(d.Commits, func(c Commit) bool { return !c.ReleasedAt.IsZero() }) || !d.releasedSince(c):
		return time.Time{}
	}
	return d.Deploys[slices.IndexFunc(d.Deploys, func(x Deploy) bool { return x.Env == EnvProduction })].At
}

// AwaitsDeploy: a pull request of the task is open, or its merge is not on
// production yet.
func (d *Delivery) AwaitsDeploy() bool {
	if len(d.OpenPRs()) > 0 {
		return true
	}
	merged, _ := d.AllMerged()
	if len(merged) == 0 && slices.ContainsFunc(d.Commits, func(c Commit) bool { return c.OnDefault }) {
		return false // its work went straight to the default branch, next to a backport
	}
	_, live := d.MergesLive()
	return !live && slices.ContainsFunc(d.PRs, func(p PR) bool { return p.State == PRMerged && !p.Fork })
}

// AllMerged returns the pull requests whose merge is on the default branch, and
// whether nothing more comes: there is one, and none is open. One that was closed
// without a merge counts for nothing, and neither does one that went into another
// branch and did not come to the default one with it, such as a backport.
func (d *Delivery) AllMerged() (merged []*PR, all bool) {
	for i := range d.PRs {
		if p := &d.PRs[i]; p.State == PRMerged && !p.Fork && (p.Base == "" || d.MergeCommit(p) != nil) {
			merged = append(merged, p)
		}
	}
	return merged, len(merged) > 0 && len(d.OpenPRs()) == 0
}

// SetDeployed tells the record which repos of its merges the project deploys, as
// delivery.DeployedRepos found them: a merge in another one, such as a library, then waits
// for no release. Never nil once set, also when none is deployed: nil means not read, and
// then every merge waits. It is a fact of the project, never stored with the task.
func (d *Delivery) SetDeployed(repos []string) {
	d.Deployed = append([]string{}, repos...)
}
