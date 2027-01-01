package model

import (
	"cmp"
	"slices"
	"strings"
)

// Need is one thing that accepting a commit takes: an ok on one of Ends that no back on
// one of Work came after.
type Need struct{ Ends, Work []string }

// Needs lists what accepting sha takes. Each merged line that has or had it, and each one
// that may have it, needs an ok on its own end. Without a line that has or had it merged,
// one ok on sha or on the end of a line that has it does.
func Needs(lines []Line, sha string) (out []Need) {
	sha, one := wholeSHA(lines, sha)
	if !one {
		return []Need{{}} // nothing meets it: which commit was meant is not known
	}
	alone, merged := Need{Ends: []string{sha}, Work: []string{sha}}, false
	for i := range lines {
		switch l := &lines[i]; {
		case l.Merged && (l.has(sha) || hasCommit(l.Old, sha)):
			merged = true
			out = append(out, Need{Ends: l.okAt(sha), Work: slices.Concat([]string{sha}, l.all())})
		case l.Merged && l.Unread && !inOtherRepo(lines, l.Repo, sha):
			out = append(out, Need{Ends: l.Ends, Work: slices.Concat([]string{sha}, l.all())})
		case l.has(sha):
			alone.Ends, alone.Work = append(alone.Ends, l.okAt(sha)...), append(alone.Work, l.all()...)
		}
	}
	if !merged {
		out = append(out, alone)
	}
	return out
}

// MergedNeeds is Needs when a merged line has, had or may have sha, and nil otherwise: an
// ended review asks it of the task's own verdicts before it looks for a later commit.
func MergedNeeds(lines []Line, sha string) []Need {
	whole, one := wholeSHA(lines, sha)
	merged := slices.ContainsFunc(lines, func(l Line) bool {
		return l.Merged && (l.has(whole) || hasCommit(l.Old, whole) || l.Unread && !inOtherRepo(lines, l.Repo, whole))
	})
	if one && !merged {
		return nil
	}
	return Needs(lines, sha)
}

// BelowMerged: sha is under the head of a merged pull request made for the task, or was
// replaced in one. The release gate takes no direct ok of such a commit: its needs decide.
func BelowMerged(lines []Line, sha string) bool {
	whole, _ := wholeSHA(lines, sha)
	return slices.ContainsFunc(lines, func(l Line) bool {
		below := hasCommit(l.Commits, whole) && !hasCommit(l.Ends, whole) || hasCommit(l.Old, whole)
		return l.Merged && l.Work == "" && below
	})
}

// all are the commits that a back on the line may name. No ok counts on Work.
func (l *Line) all() []string {
	out := slices.Concat(l.Ends, l.Commits)
	for _, sha := range []string{l.Work, l.Landed} {
		if sha != "" {
			out = append(out, sha)
		}
	}
	return out
}

// wholeSHA is the hash that a short one stands for among the commits of the lines, sha
// itself when they have none; false when it fits two of them.
func wholeSHA(lines []Line, sha string) (string, bool) {
	found := ""
	for i := range lines {
		for _, s := range slices.Concat(lines[i].all(), lines[i].Old) {
			if len(sha) >= 40 || len(s) != 40 || !strings.HasPrefix(s, sha) {
				continue
			}
			if found != "" && found != s {
				return "", false
			}
			found = s
		}
	}
	return cmp.Or(found, sha), true
}

// CoveringSHAs are all that can speak for sha: where an ok may count and what a back may
// name. Needs says which of them it takes.
func CoveringSHAs(lines []Line, sha string) (ends, work []string) {
	ends, work = []string{sha}, []string{sha}
	for _, n := range Needs(lines, sha) {
		ends, work = append(ends, n.Ends...), append(work, n.Work...)
	}
	for i := range lines {
		if l := &lines[i]; l.has(sha) || hasCommit(l.Old, sha) || l.Work != "" && hasCommit([]string{l.Work}, sha) {
			ends, work = append(ends, l.Ends...), append(work, l.all()...)
		}
	}
	return ends, work
}

// LinesWith keeps the lines that have or had one of the commits.
func LinesWith(lines []Line, shas []string) []Line {
	return slices.DeleteFunc(lines, func(l Line) bool {
		return !slices.ContainsFunc(shas, func(sha string) bool {
			return l.has(sha) || hasCommit(l.Old, sha) || l.Work != "" && hasCommit([]string{l.Work}, sha)
		})
	})
}

// Named lists the commits that the reports and verdicts name.
func Named(comments []*Comment) []string {
	var out []string
	for _, c := range comments {
		out = append(out, reportedIn(c)...)
		if c.Review != nil {
			out = append(out, strings.ToLower(cmp.Or(c.Review.SHA, c.Review.TakesBack)))
		}
	}
	return out
}

// WithOthers puts the verdicts of other tasks between what was said on the task, oldest
// first. Of a back and an ok of one millisecond the back is the later one.
func WithOthers(said, others []*Comment) []*Comment {
	all := slices.Concat(said, others)
	isBack := func(c *Comment) int {
		if _, back := c.sentBackAt(); back {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(all, func(a, b *Comment) int { return isBack(a) - isBack(b) })
	ByDecision(all)
	return all
}

// Bearing keeps of the verdicts of other tasks those that are about sha, or about a commit
// that an unanswered back of the task's own names: an ok where it may count, a back on any
// commit of these lines or on none.
func Bearing(said, others []*Comment, lines []Line, sha string, codexOnly bool) []*Comment {
	ends, work := CoveringSHAs(lines, sha)
	for i, c := range said {
		if about, back := c.sentBackAt(); back && about != "" && !answeredLater(said, i, about, lines, codexOnly) {
			e, w := CoveringSHAs(lines, about)
			ends, work = append(ends, e...), append(work, w...)
		}
	}
	return slices.DeleteFunc(slices.Clone(others), func(c *Comment) bool {
		if about, back := c.sentBackAt(); back {
			return about != "" && !hasCommit(work, about)
		}
		return c.Review == nil || !hasCommit(ends, c.Review.SHA)
	})
}
