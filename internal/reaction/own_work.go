package reaction

import (
	"slices"
	"strings"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Head is the head of a PR that is about to be merged.
type Head struct {
	Repo string `json:"repo"`
	SHA  string `json:"sha"`
	// Quiet: nothing was pushed after it for Grace, so its review starts now.
	Quiet bool `json:"quiet,omitempty"`
	// PR and Changes (PR.HeadChanges) say what was looked at: Quiet lapses when that changed.
	PR      int `json:"pr,omitempty"`
	Changes int `json:"changes,omitempty"`
}

// is reports whether both are the same commit of one repo.
func (h *Head) is(o *Head) bool { return strings.EqualFold(h.Repo, o.Repo) && SameCommit(h.SHA, o.SHA) }

// openHeads are the last commits of the open pull requests of the task, and head. One that
// is not the task's own is left out, or a review of this task would read the work of
// another: only its title names this one. Of another task's pull request that carries a
// commit of this task, that last commit of its own (Work) stands in for the head. reported
// are commits that the hand-over names.
func openHeads(rec *deliverymodel.Delivery, head *Head, reported ...string) []Head {
	var out []Head
	for i := range rec.PRs {
		pr := &rec.PRs[i]
		if pr.State != deliverymodel.PROpen {
			continue
		}
		switch {
		case pr.HeadSHA != "" && ofTask(rec, pr.HeadSHA, reported):
			out = append(out, Head{Repo: strings.ToLower(pr.Repo), SHA: pr.HeadSHA})
		case pr.Work != "": // another task's pull request: the task's own last commit in it
			if !slices.ContainsFunc(out, func(h Head) bool { return strings.EqualFold(h.SHA, pr.Work) }) {
				out = append(out, Head{Repo: strings.ToLower(pr.Repo), SHA: strings.ToLower(pr.Work)})
			}
		}
	}
	if head != nil && ofTask(rec, head.SHA, reported) && !slices.ContainsFunc(out, func(h Head) bool { return h.SHA == head.SHA }) {
		out = append(out, Head{Repo: strings.ToLower(head.Repo), SHA: head.SHA})
	}
	return out
}

// ofTask: the commit is work of the task, see delivery.Belongs.
func ofTask(rec *deliverymodel.Delivery, sha string, reported []string) bool {
	return delivery.Reported(reported, sha) || rec.IsOwnHead(sha)
}

// elsewhere: the record has the commit only on the branch of others.
func elsewhere(rec *deliverymodel.Delivery, sha string) bool {
	_, found := rec.Elsewhere(sha)
	return found
}

// reportedIn are the commits that a report names, nil without one.
func reportedIn(report *taskmodel.Comment) []string {
	if report == nil {
		return nil
	}
	return taskmodel.ReportedCommits([]*taskmodel.Comment{report})
}
