package model

import (
	"slices"
	"strings"

	"iamhero.dev/pkg/taskkey"
)

// IsOwnHead: the commit is now the last one of a pull request whose branch names the
// task. Nothing else in the record proves that a commit is work of the task: a title or
// a message can name any task, and an earlier head was replaced.
func (d *Delivery) IsOwnHead(sha string) bool {
	return sha != "" && slices.ContainsFunc(d.PRs, func(p PR) bool { //nolint:gocritic // a few
		return !p.Fork && d.names(p.Branch) && strings.EqualFold(p.HeadSHA, sha)
	})
}

// IsOwnEnd: the commit is now the last one of a pull request or of a branch that names
// the task.
func (d *Delivery) IsOwnEnd(sha string) bool {
	return d.IsOwnHead(sha) || sha != "" && slices.ContainsFunc(d.Branches, func(b Branch) bool {
		return d.names(b.Name) && strings.EqualFold(b.LastSHA, sha)
	})
}

// OnMain: the record has the commit on the main branch, because its message names the
// task, alone or beside others.
func (d *Delivery) OnMain(sha string) bool {
	return slices.ContainsFunc(d.Commits, func(c Commit) bool { return c.OnDefault && strings.EqualFold(c.SHA, sha) })
}

// Elsewhere: the record has the commit on a branch that does not name this task, and
// never had it on one that does, or on main. Only a title tied the two. key is the task
// whose agents push that branch, "" for a branch of another name.
func (d *Delivery) Elsewhere(sha string) (key string, found bool) {
	if d.TaskKey == "" || sha == "" || d.OnMain(sha) || d.WasOwn(sha) {
		return "", false
	}
	for i := range d.PRs {
		if p := &d.PRs[i]; p.Branch != "" && p.has(sha) {
			return p.agentKey(), true
		}
	}
	for i := range d.Branches {
		if b := &d.Branches[i]; b.has(sha) {
			return (&PR{Branch: b.Name}).agentKey(), true
		}
	}
	return "", false
}

// WasOwn: the commit is or was on a branch that names the task. It tells whose commit it
// is when another task asks; it is no leave to review it, see IsOwnHead.
func (d *Delivery) WasOwn(sha string) bool {
	return slices.ContainsFunc(d.PRs, func(p PR) bool { //nolint:gocritic // a few
		return !p.Fork && d.names(p.Branch) && (p.has(sha) || d.below(p.Repo, append([]string{p.HeadSHA}, p.OldHeads...), sha))
	}) || slices.ContainsFunc(d.Branches, func(b Branch) bool {
		return d.names(b.Name) && (b.has(sha) || d.below(b.Repo, append([]string{b.LastSHA}, b.Old...), sha))
	})
}

// below: the pushes told that the commit is under one of the heads.
func (d *Delivery) below(repo string, heads []string, sha string) bool {
	return slices.ContainsFunc(heads, func(head string) bool {
		trail, _ := d.Trail(&PR{Repo: repo, HeadSHA: head})
		return hasSHA(trail, sha)
	})
}

// names: the branch has the key of the task in its name, so what is pushed to it counts
// for the task.
func (d *Delivery) names(branch string) bool {
	project, _, _ := strings.Cut(d.TaskKey, "-")
	return slices.Contains(taskkey.Find(branch, project), d.TaskKey)
}

// agentKey is AgentTask with an empty key for a branch of another name.
func (p *PR) agentKey() string {
	if key, ok := p.AgentTask(); ok && !p.Fork {
		return key
	}
	return ""
}

// has: the commit is or was the last one of the pull request, or is known to be in it.
func (p *PR) has(sha string) bool {
	return hasSHA(p.OldHeads, sha) || hasSHA(p.Commits, sha) || hasSHA([]string{p.HeadSHA, p.MergeSHA}, sha)
}

func (b *Branch) has(sha string) bool {
	return strings.EqualFold(b.LastSHA, sha) || hasSHA(b.Old, sha)
}

func hasSHA(shas []string, sha string) bool {
	return slices.ContainsFunc(shas, func(s string) bool { return strings.EqualFold(s, sha) })
}
