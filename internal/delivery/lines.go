package delivery

import (
	"cmp"
	"slices"
	"strings"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Lines lists the task's pull requests with the commits that are known of each, and
// every other commit by itself. The merge brings what the last commit had, so an ok on
// that one accepts it too.
func Lines(rec *model.Delivery) []taskmodel.Line {
	var out []taskmodel.Line
	for i := range rec.PRs {
		pr := &rec.PRs[i]
		ends := slices.DeleteFunc([]string{pr.HeadSHA, pr.MergeSHA}, func(sha string) bool { return sha == "" })
		if len(ends) == 0 {
			continue
		}
		below, whole := rec.Trail(pr)
		l := taskmodel.Line{
			Repo: pr.Repo, Ends: ends, Commits: slices.Concat(pr.Commits, below), Old: ReplacedIn(rec, pr),
			Work: pr.Work, Number: pr.Number, Landed: pr.LandedSHA, Merged: pr.State == model.PRMerged, Unread: len(pr.Commits) == 0 && !whole,
		}

		out = append(out, l)
	}
	for i := range rec.Commits {
		out = append(out, taskmodel.Line{Repo: rec.Commits[i].Repo, Ends: []string{rec.Commits[i].SHA}})
	}
	for i := range rec.Branches { // they only say which repo a commit is in
		b := &rec.Branches[i]
		out = append(out, taskmodel.Line{Repo: b.Repo, Old: append(slices.Clone(b.Old), b.LastSHA)})
	}
	return out
}

// joined gives the lines of one pull request, one of them merged, what each of them knows:
// two records may each have only a part of it. The same head says that both are current.
func joined(lines []taskmodel.Line) []taskmodel.Line {
	for i := range lines {
		for j := i + 1; j < len(lines); j++ {
			a, b := &lines[i], &lines[j]
			if !a.Merged && !b.Merged || a.Number == 0 || a.Number != b.Number || !strings.EqualFold(a.Repo, b.Repo) ||
				!slices.ContainsFunc(a.Ends, func(sha string) bool { return slices.Contains(b.Ends, sha) }) {
				continue
			}
			ends, commits := addNew(slices.Clone(a.Ends), b.Ends), addNew(slices.Clone(a.Commits), b.Commits)
			old := addNew(slices.Clone(a.Old), b.Old)
			work, landed, unread := cmp.Or(a.Work, b.Work), cmp.Or(a.Landed, b.Landed), a.Unread && b.Unread
			for _, l := range []*taskmodel.Line{a, b} {
				l.Ends, l.Commits, l.Old, l.Work, l.Landed, l.Unread, l.Merged = ends, commits, old, work, landed, unread, true
			}

		}
	}
	return lines
}

// ReplacedIn lists the earlier heads of a pull request with what was below them.
func ReplacedIn(rec *model.Delivery, pr *model.PR) []string {
	var out []string
	for _, old := range pr.OldHeads {
		below, _ := rec.Trail(&model.PR{Repo: pr.Repo, HeadSHA: old})
		out = append(append(out, old), below...)
	}
	return out
}
