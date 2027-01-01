package model

import (
	"slices"
	"strings"
)

// MergedToDefaultAs reports whether the record has a pull request of repo into the default
// branch that was merged as sha. A merge into another branch is no squash of main.
func (d *Delivery) MergedToDefaultAs(repo, sha string) bool {
	return slices.ContainsFunc(d.PRs, func(p PR) bool { //nolint:gocritic // a few
		return p.Base == "" && p.MergeSHA == sha && strings.EqualFold(p.Repo, repo)
	})
}

// DropSquash takes the commit sha of repo out of the record. The caller knows that a pull
// request into the default branch was merged as sha: the record has it only by a message,
// on the default branch or on a branch that took it from there, unless one of its own pull
// requests was merged or landed as sha. Only a copy that is known to come from a message
// alone (ByMessage) goes; anything else, also of a record older than that field, stays.
// It reports whether it changed.
func (d *Delivery) DropSquash(repo, sha string) bool {
	before := len(d.Commits)
	d.Commits = slices.DeleteFunc(d.Commits, func(c Commit) bool { //nolint:gocritic // at most MaxCommits
		return d.onlyNamed(&c, repo, sha)
	})
	return len(d.Commits) != before
}

// LeaveSquash is the step before DropSquash for a task that has to be looked at after it:
// the commit only mentions the task from now on, so it holds nothing, and it stays until
// the look is asked for. changed: the record has to be saved; left: there is one.
func (d *Delivery) LeaveSquash(repo, sha string) (changed, left bool) {
	d.Commits = slices.Clone(d.Commits)
	for i := range d.Commits {
		c := &d.Commits[i]
		if !d.onlyNamed(c, repo, sha) {
			continue
		}
		changed, left = changed || !c.Mention, true
		c.Mention = true
	}
	return changed, left
}

// onlyNamed: c is the commit sha of repo, and only its message ties it to the task.
func (d *Delivery) onlyNamed(c *Commit, repo, sha string) bool {
	return c.SHA == sha && strings.EqualFold(c.Repo, repo) && c.ByMessage && !d.Brought(c)
}
