package model

import (
	"reflect"
	"slices"
	"strings"
	"time"
)

// AddCommit records a commit once per (repo, sha); a later sighting on the
// default branch upgrades OnDefault, as of c.LandedAt. The oldest commits drop past MaxCommits,
// but never one that merged a pull request of the task: it tells whether that is live.
// It reports whether the record changed.
func (d *Delivery) AddCommit(c *Commit) (changed bool) {
	for i := range d.Commits {
		if strings.EqualFold(d.Commits[i].Repo, c.Repo) && d.Commits[i].SHA == c.SHA {
			if c.OnDefault && !d.Commits[i].OnDefault {
				d.Commits[i].OnDefault, d.Commits[i].LandedAt = true, c.LandedAt
				changed = true
			}
			if d.Commits[i].Mention && !c.Mention {
				d.Commits[i].Mention, changed = false, true
			}
			if d.Commits[i].Prev == "" && c.Prev != "" {
				d.Commits[i].Prev, changed = c.Prev, true
			}
			if d.Commits[i].ByMessage && !c.ByMessage { // seen as more than a message once: it stays the task's work
				d.Commits[i].ByMessage, changed = false, true
			}
			return changed
		}
	}
	d.Commits = append(d.Commits, *c)
	d.Commits[len(d.Commits)-1].LandedAt = time.Time{} // it was never on a branch only
	for len(d.Commits) > MaxCommits {
		i := slices.IndexFunc(d.Commits[:len(d.Commits)-1], func(c Commit) bool { return !d.Brought(&c) }) //nolint:gocritic // at most MaxCommits
		if i < 0 {
			break
		}
		d.Commits = slices.Delete(d.Commits, i, i+1)
	}
	return true
}

// Brought: c is what the merge of a pull request of the record made, or what brought it
// to the default branch.
func (d *Delivery) Brought(c *Commit) bool {
	return slices.ContainsFunc(d.PRs, func(p PR) bool { //nolint:gocritic // a few
		return (p.MergeSHA == c.SHA || p.LandedSHA == c.SHA) && strings.EqualFold(p.Repo, c.Repo)
	})
}

// Unfinished reports whether the title of a commit says that nobody should review it yet.
func Unfinished(title string) bool { return strings.Contains(strings.ToLower(title), "[wip]") }

const maxOld = 50

func (b *Branch) keepOld(sha string) {
	if sha == "" || sha == b.LastSHA || slices.Contains(b.Old, sha) {
		return
	}
	b.Old = append(slices.Clone(b.Old), sha)
	b.Old = b.Old[max(0, len(b.Old)-maxOld):]
}

// SetBranch records or moves a branch head. It reports whether the record changed: the
// same head once more is nothing new, and keeps its time.
func (d *Delivery) SetBranch(b Branch) bool {
	for i := range d.Branches {
		if d.Branches[i].Repo == b.Repo && d.Branches[i].Name == b.Name {
			if d.Branches[i].LastSHA == b.LastSHA {
				return false
			}
			b.Old = d.Branches[i].Old
			b.keepOld(d.Branches[i].LastSHA)
			d.Branches[i] = b
			return true
		}
	}
	d.Branches = append(d.Branches, b)
	return true
}

// FindPR returns the pull request (repo, number), or nil.
func (d *Delivery) FindPR(repo string, number int) *PR {
	for i := range d.PRs {
		if p := &d.PRs[i]; p.Number == number && strings.EqualFold(p.Repo, repo) {
			return p
		}
	}
	return nil
}

// SetPR records or updates a pull request by (repo, number). A merge is final:
// an event that was sent before it and comes after it changes only the title. One
// whose commit is not known yet gets it from a later event, and keeps its time.
// It reports whether anything but the time changed; the time alone is not written.
func (d *Delivery) SetPR(p *PR) bool {
	have := d.FindPR(p.Repo, p.Number)
	if have == nil {
		d.PRs = append(d.PRs, *p)
		return true
	}
	was := *have
	switch {
	case have.State == PRMerged && (have.MergeSHA != "" || p.State != PRMerged):
		have.Title = p.Title
	default:
		*have = *p
		have.follow(&was)
		if was.State == PRMerged {
			have.At = was.At
		}
	}
	at := have.At
	have.At = was.At
	if reflect.DeepEqual(was, *have) {
		return false
	}
	have.At = at
	return true
}

// MergePR records that p was merged as p.MergeSHA; "" when that is not known.
// Which commits went in with it is read from the record (wentIn), so a push that
// is told after the merge finds its place. It reports whether the record changed.
func (d *Delivery) MergePR(p *PR) bool {
	changed := d.SetPR(p)
	if p.MergeSHA == "" {
		return changed
	}
	// The merge commit is what a deploy marker sends; it is recorded so the task
	// is marked live even when the title of the commit has no key.
	return d.AddCommit(&Commit{Repo: p.Repo, SHA: p.MergeSHA, Title: p.Title, URL: p.URL, OnDefault: p.Base == "", At: p.At}) || changed
}

// Land marks the record's commits of repo that are among shas as being on the
// default branch, and reports whether any was not marked before.
func (d *Delivery) Land(repo string, shas map[string]bool, at time.Time) bool {
	changed := false
	for i := range d.Commits {
		if c := &d.Commits[i]; !c.OnDefault && shas[c.SHA] && strings.EqualFold(c.Repo, repo) {
			c.OnDefault, c.LandedAt, changed = true, at, true
		}
	}
	return changed
}

// LandedIn reports whether one of shas is a commit of the task on the default
// branch. A commit that is only on a branch does not make the task released.
func (d *Delivery) LandedIn(shas map[string]bool) bool {
	return slices.ContainsFunc(d.Commits, func(c Commit) bool { return c.OnDefault && shas[c.SHA] })
}

// HasCommit reports whether the record holds a commit whose sha starts with
// sha (deploy markers may send short shas).
func (d *Delivery) HasCommit(sha string) bool {
	for i := range d.Commits {
		if sha != "" && len(sha) <= len(d.Commits[i].SHA) && d.Commits[i].SHA[:len(sha)] == sha {
			return true
		}
	}
	return false
}
