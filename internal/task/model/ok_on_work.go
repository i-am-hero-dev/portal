package model

import (
	"cmp"
	"slices"
	"strings"
)

// Line is work that one review reads: a pull request, or a commit of the default branch.
type Line struct {
	Repo string
	// Ends are its last commit and the one that its merge made. An ok there accepts
	// Commits too, the ones below.
	Ends, Commits []string
	// Old are commits that it had before a forced push. What took their place is the end:
	// an ok there answers a back on one, and accepts one once the line is merged.
	Old []string
	// Work is the task's last commit in a pull request made for it: a back on it counts,
	// an ok does not.
	Work string
	// Number is that of the pull request, 0 for a line that is none.
	Number int
	// Landed is the commit of the default branch that brought the line there through another
	// branch. An ok there accepts it alone, not the commits of the line.
	Landed string
	// Merged: all of it is in use, so an ok on a commit below the end is not enough.
	Merged bool
	// Unread: it may have more commits than the ones named here.
	Unread bool
}

func (l *Line) has(sha string) bool {
	return hasCommit(l.Ends, sha) || hasCommit(l.Commits, sha) || l.landedAs(sha)
}

func (l *Line) landedAs(sha string) bool {
	return l.Landed != "" && hasCommit([]string{l.Landed}, sha)
}

// okAt are the commits of the line where an ok accepts sha.
func (l *Line) okAt(sha string) []string {
	if l.landedAs(sha) {
		return append(slices.Clone(l.Ends), l.Landed)
	}
	return l.Ends
}

// HasOK reports whether the verdicts accept the commit sha, whoever asked for the
// review. The newest one about it has to be an ok that counts, on the commit or on the
// end of a line that has it. Once it is merged, each merged line that has or had it needs
// an ok on its own end instead; one that may have it needs that besides. A back takes the
// ok away when it came later and names the commit, another one of its line, or none. One
// about other work holds too until an ok answers it: back is its commit then, see
// unansweredBack. codexOnly: only a Codex session can give an ok. comments are oldest first.
func HasOK(comments []*Comment, sha string, lines []Line, codexOnly bool) (ok bool, back string) {
	for _, n := range Needs(lines, sha) {
		if !newestIsOK(comments, n.Ends, n.Work, codexOnly) {
			return false, ""
		}
	}
	back = unansweredBack(comments, lines, codexOnly)
	return back == "", back
}

func newestIsOK(comments []*Comment, at, part []string, codexOnly bool) bool {
	for _, c := range slices.Backward(comments) {
		switch about, back := c.sentBackAt(); {
		case back && (about == "" || hasCommit(part, about)):
			return false
		case !back && c.okCounts(codexOnly) && hasCommit(at, c.Review.SHA):
			return true
		}
	}
	return false
}

// unansweredBack is the commit of a back that no ok since answers, "" for none. An ok does
// on the same commit, on the end of a line that has or had it, or on work that was handed
// over and first named after it, when both are known to be in one repo.
func unansweredBack(comments []*Comment, lines []Line, codexOnly bool) string {
	for i, c := range comments {
		about, back := c.sentBackAt()
		if !back || about == "" {
			continue
		}
		if !answeredLater(comments, i, about, lines, codexOnly) {
			return about
		}
	}
	return ""
}

// answeredLater: an ok after the back about, the comment at i, answers it.
func answeredLater(comments []*Comment, i int, about string, lines []Line, codexOnly bool) bool {
	return slices.ContainsFunc(comments[i+1:], func(later *Comment) bool {
		if !later.okCounts(codexOnly) {
			return false
		}
		sha := later.Review.SHA
		return hasCommit([]string{about}, sha) ||
			inOneRepo(lines, about, sha) && handedOverAfter(comments, sha, about) ||
			slices.ContainsFunc(lines, func(l Line) bool {
				return hasCommit(l.Ends, sha) && (hasCommit(l.all(), about) || hasCommit(l.Old, about))
			}) //nolint:gocritic // a few
	})
}

// reposOf lists the repos that are known to have the commit, or to have had it.
func reposOf(lines []Line, sha string) (out []string) {
	for i := range lines {
		if l := &lines[i]; l.has(sha) || hasCommit(l.Old, sha) {
			out = append(out, strings.ToLower(l.Repo))
		}
	}
	return out
}

func inOneRepo(lines []Line, a, b string) bool {
	of := reposOf(lines, a)
	return slices.ContainsFunc(reposOf(lines, b), func(r string) bool { return slices.Contains(of, r) })
}

// inOtherRepo: the commit is known, and not in repo.
func inOtherRepo(lines []Line, repo, sha string) bool {
	of := reposOf(lines, sha)
	return len(of) > 0 && !slices.Contains(of, strings.ToLower(repo))
}

// sentBackAt is the commit that a back is about, "" when it names none. A late one is no
// back: it decides nothing.
func (c *Comment) sentBackAt() (sha string, back bool) {
	if c.Review == nil || c.Review.Late || c.Review.ofReport() || c.Review.Verdict != ReviewBack {
		return "", false
	}
	return cmp.Or(c.Review.SHA, c.Review.TakesBack), true
}

func (c *Comment) okCounts(codexOnly bool) bool {
	return c.Review != nil && c.Review.Accepts() && c.Review.countsAtCommit() && (!codexOnly || strings.Contains(c.AuthorID, "#codex-"))
}

// handedOverAfter: a report hands the commit sha over, and nothing named it before the first
// comment that names the commit before, nor in that one.
func handedOverAfter(comments []*Comment, sha, before string) bool {
	first := func(sha string) int {
		return slices.IndexFunc(comments, func(c *Comment) bool {
			return c.Review != nil && hasCommit([]string{sha}, cmp.Or(c.Review.SHA, c.Review.TakesBack)) || c.reports(sha)
		})
	}
	return first(sha) > first(before) && slices.ContainsFunc(comments, func(c *Comment) bool {
		return c.reports(sha) && c.Report.State == ReportReadyForReview
	})
}

func (c *Comment) reports(sha string) bool {
	return c.Report != nil && slices.ContainsFunc(c.Report.Commits, func(ref CommitRef) bool { return hasCommit([]string{sha}, ref.SHA) })
}
