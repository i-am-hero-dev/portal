package model

import (
	"slices"
	"strings"
	"time"
)

// WorkHistory is what tells the order of the work beside the comments of the task.
type WorkHistory struct {
	Gone   []*Comment           // the deleted reports and reviews
	Repos  map[string]string    // the known repos of commits
	Starts map[string]time.Time // when the first review of a commit was started
}

// replacedWork: the commit of ok was the current work, and a report after that handed over
// another one of the same repo. A report that names it again makes it the last work
// again, unless it brings a commit that came after it. A repo nobody knows may be the same.
// comments are the ones before ok. A deleted report tells when the
// commit was handed over, and replaces nothing.
func replacedWork(ok *Comment, comments []*Comment, h *WorkHistory) bool {
	sha := ok.Review.SHA
	all := slices.Clone(comments)
	deleted := map[*Comment]bool{}
	for _, c := range h.Gone {
		if !c.CreatedAt.After(ok.CreatedAt) {
			all, deleted[c] = append(all, c), true
		}
	}
	slices.SortStableFunc(all, func(a, b *Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	since := currentSince(ok, all, h.Starts)
	repo := repoOf(all, &CommitRef{SHA: sha}, h.Repos)
	var before []string // the commits that sha itself replaced, or came with
	named, replaced := false, false
	var at time.Time // of the report that replaced it
	for _, c := range all {
		if c.Report == nil || c.MergedFrom != "" {
			continue
		}
		var others []string
		for i := range c.Report.Commits {
			ref := &c.Report.Commits[i]
			if hasCommit([]string{sha}, ref.SHA) {
				continue
			}
			if its := repoOf(all, ref, h.Repos); repo == "" || its == "" || strings.EqualFold(repo, its) {
				others = append(others, ref.SHA)
			}
		}
		names := c.Report.names(sha)
		switch {
		case names && !named && !replaced:
			before, named = append(before, others...), true
		case !names && (since.IsZero() || c.CreatedAt.Before(since)):
			before = append(before, others...)
		case deleted[c]:
		case names:
			named = true
			replaced = replaced && c.CreatedAt.Equal(at) || slices.ContainsFunc(others, func(s string) bool { return !hasCommit(before, s) })
		case len(others) > 0:
			replaced, at = true, c.CreatedAt
		}
	}
	return replaced
}

// currentSince is the first time that something says the commit of ok was the work: a
// report that names it, or a review of it that was started or gave its verdict, this one
// too. Zero for nothing.
func currentSince(ok *Comment, all []*Comment, starts map[string]time.Time) time.Time {
	first := ok.Review.StartedAt
	earlier := func(at time.Time) {
		if !at.IsZero() && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	for sha, at := range starts {
		if hasCommit([]string{sha}, ok.Review.SHA) {
			earlier(at)
		}
	}
	for _, c := range all {
		switch {
		case c.MergedFrom != "":
		case c.Report != nil && c.Report.names(ok.Review.SHA):
			earlier(c.CreatedAt)
		case c.Review != nil && hasCommit([]string{c.Review.SHA}, ok.Review.SHA):
			earlier(c.CreatedAt)
			earlier(c.Review.StartedAt)
		}
	}
	return first
}

// RepoOfCommit is repoOf for a commit that has no link of its own.
func RepoOfCommit(all []*Comment, sha string, repos map[string]string) string {
	return repoOf(all, &CommitRef{SHA: sha}, repos)
}

// repoOf is the repo of a commit: as the record of the task knows it, by its own link, or
// by the links of all to it. "" when nobody knows, or when they name more than one.
func repoOf(all []*Comment, ref *CommitRef, repos map[string]string) string {
	var known []string
	for full, repo := range repos {
		if hasCommit([]string{full}, ref.SHA) {
			known = append(known, strings.ToLower(repo))
		}
	}
	if len(known) > 0 {
		return only(known)
	}
	if repo := ref.repo(); repo != "" {
		return repo
	}
	for _, c := range all {
		if c.Report == nil || c.MergedFrom != "" {
			continue
		}
		for i := range c.Report.Commits {
			if other := &c.Report.Commits[i]; hasCommit([]string{ref.SHA}, other.SHA) && other.repo() != "" {
				known = append(known, other.repo())
			}
		}
	}
	return only(known)
}

// only is the one value that all names are, "" for none or several.
func only(names []string) string {
	if len(names) == 0 || slices.ContainsFunc(names, func(s string) bool { return s != names[0] }) {
		return ""
	}
	return names[0]
}

// repo is owner/name in the link to the commit on GitHub, "" without one.
func (c *CommitRef) repo() string {
	path, ok := strings.CutPrefix(strings.ToLower(c.URL), "https://github.com/")
	repo, _, found := strings.Cut(path, "/commit/")
	if !ok || !found || strings.Count(repo, "/") != 1 {
		return ""
	}
	return repo
}
