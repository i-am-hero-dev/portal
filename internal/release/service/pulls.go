package service

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// pulls adds the pull requests of the tasks that have a commit on the line: the
// ones that made a commit of it, and the ones that are not merged. A task without
// a commit there has nothing on main that a review of it could hold. It returns
// the tasks of the line.
func (s *Service) pulls(ctx context.Context, f *release.Facts) ([]*taskmodel.Task, error) {
	recs, err := s.cfg.Deliveries.PullsWithCommits(ctx, f.Line.SHAs())
	if err != nil {
		return nil, err
	}
	addPulls(f, recs)
	tasks, err := s.tasksOf(ctx, f)
	if err != nil {
		return nil, err
	}
	// The line names a task whose record lacks the commit when its push was lost or
	// is not read yet.
	var missing []bson.ObjectID
	for _, t := range tasks {
		if !slices.ContainsFunc(recs, func(d deliverymodel.Delivery) bool { return d.TaskID == t.ID }) {
			missing = append(missing, t.ID)
		}
	}
	if recs, err = s.cfg.Deliveries.PullsByTasks(ctx, missing); err != nil {
		return nil, err
	}
	addPulls(f, recs)
	return tasks, nil
}

// PullHeads is release.PullHeads for the commits of l, whose project is one of ctx's
// tenant.
func (s *Service) PullHeads(ctx context.Context, l *model.Line) (map[string]string, error) {
	f := &release.Facts{Line: l}
	if _, err := s.pulls(ctx, f); err != nil {
		return nil, err
	}
	return release.PullHeads(l, f.Merges), nil
}

func addPulls(f *release.Facts, recs []deliverymodel.Delivery) {
	l, pos := f.Line, f.Line.Positions()
	for i := range recs {
		d := &recs[i]
		if d.ProjectID != l.ProjectID {
			continue
		}
		for j := range d.PRs {
			pr := &d.PRs[j]
			if !strings.EqualFold(pr.Repo, l.Repo) {
				continue
			}
			if pr.State != deliverymodel.PRMerged || pr.MergeSHA == "" { // a merge whose event is missing
				if landed(l, pr.Number) || (pr.State == deliverymodel.PRClosed && unreadMerge(d, l.Repo, pos)) {
					continue
				}
				f.Unmerged = append(f.Unmerged, release.Unmerged{TaskKey: d.TaskKey, Commits: append(pr.Others(), pr.HeadSHA)})
			} else if _, have := pos[pr.MergeSHA]; have {
				f.Merges = append(f.Merges, release.Merge{TaskKey: d.TaskKey, SHA: pr.MergeSHA, Head: pr.HeadSHA, Commits: pr.Others(), Own: pr.OfTask(d.TaskKey)})
			}
		}
	}
}

// landed reports whether a commit on the line says that it merged the pull
// request, as GitHub titles one. The record can miss the event of the merge.
func landed(l *model.Line, number int) bool {
	n := "#" + strconv.Itoa(number)
	return slices.ContainsFunc(l.Commits, func(c model.Commit) bool {
		return strings.HasSuffix(strings.TrimSpace(c.Title), "("+n+")") || strings.HasPrefix(c.Title, "Merge pull request "+n+" ")
	})
}

// unreadMerge reports whether the task has a merged pull request on the line whose
// commits are not known. The work of a closed one can be among them.
func unreadMerge(d *deliverymodel.Delivery, repo string, pos map[string]int) bool {
	return slices.ContainsFunc(d.PRs, func(p deliverymodel.PR) bool {
		_, have := pos[p.MergeSHA]
		return have && p.State == deliverymodel.PRMerged && strings.EqualFold(p.Repo, repo) && len(p.Commits) == 0
	})
}
