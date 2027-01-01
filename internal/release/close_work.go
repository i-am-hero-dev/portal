package release

import (
	"slices"
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/taskkey"
)

// foreign: the commit is the work of others that only mentions the task, so its review
// is no matter of this task. One that the hand-over names is the task's own word for it.
// The mark alone does not tell: a commit recorded before there was one never gets it.
func (f *CloseFacts) foreign(c *deliverymodel.Commit) bool {
	return (c.Mention || f.titledForOthers(c)) && !(f.handOverNamesCommits() &&
		slices.ContainsFunc(f.HandOver.Report.Commits, func(r taskmodel.CommitRef) bool { return sameCommit(c.SHA, r.SHA) }))
}

// titledForOthers: the title gives the commit to other tasks and not to this one, with a
// key at its end, in its scope or at its start, see taskkey.OfTitle. That does not count for the last commit of the task's own
// branch or pull request, and not for a commit that brought in a pull request on record:
// its title only repeats what people wrote.
func (f *CloseFacts) titledForOthers(c *deliverymodel.Commit) bool {
	project, _, _ := strings.Cut(f.Task.Key, "-")
	keys := taskkey.OfTitle(c.Title, project)
	return len(keys) > 0 && !slices.Contains(keys, strings.ToUpper(f.Task.Key)) &&
		!f.Delivery.Brought(c) && !f.Delivery.IsOwnEnd(c.SHA)
}

// headOf is the last commit of the pull request whose merge made c, else of the task's
// newest one that c brought from another branch, "" for none; work is the last one of
// the task in it when it is the pull request of another task.
func (f *CloseFacts) headOf(c *deliverymodel.Commit) (head, work string) {
	var landed deliverymodel.PR
	for i := range f.Delivery.PRs {
		pr := &f.Delivery.PRs[i]
		switch {
		case pr.State != deliverymodel.PRMerged || pr.Repo != c.Repo:
		case pr.MergeSHA == c.SHA:
			return pr.HeadSHA, pr.Work
		case pr.LandedSHA == c.SHA && !pr.At.Before(landed.At):
			landed = *pr
		}
	}
	return landed.HeadSHA, landed.Work
}
