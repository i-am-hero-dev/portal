package views

import (
	"slices"
	"strconv"
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// TaskView is where the commits of one task stand on their way to production:
// the release row of the task page, or the commits a question asks to approve.
type TaskView struct {
	TaskID, TaskKey, ProjectID string
	State                      *release.State
	// Record is the task's delivery record, nil without one.
	Record *deliverymodel.Delivery
	// Pulls are its open pull requests.
	Pulls []release.Pull
	// Question is the id of the question the commits belong to, "" for the row.
	Question string
	// Asked are the commits of the question.
	Asked []string
}

func (v *TaskView) url() string { return "/tasks/" + v.TaskID + "/release" }

// domID is the element that a change or a push swaps.
func (v *TaskView) domID() string {
	if v.Question != "" {
		return "q-release-" + v.TaskID + "-" + v.Question
	}
	return "task-release"
}

// headingID is where the focus goes when the pressed button is gone.
func (v *TaskView) headingID() string { return v.domID() + "-h" }

func (v *TaskView) getURL() string {
	if v.Question != "" {
		return v.url() + "?q=" + v.Question
	}
	return v.url()
}

// place keeps the ids of the row and of each question apart.
func (v *TaskView) place() string { return "t" + v.Question }

// cardURL is the release card of the task's project.
func (v *TaskView) cardURL() string { return CardURL(v.ProjectID) }

// CardURL is the address of a project's release card.
func CardURL(projectID string) string { return "/projects/" + projectID + "#release" }

func (v *TaskView) triggers() string {
	return "fresh-refresh, release-changed-" + v.ProjectID + " from:body, release-changed from:body, task-changed-" + v.TaskID +
		" from:body, task-panel-delivery-" + v.TaskID + " from:body, task-panel-comments-" + v.TaskID + " from:body, gtd-changed from:body delay:2s, poll-offline-5m from:body"
}

func (v *TaskView) skip() string {
	return "release-changed gtd-changed task-changed task-panel-delivery task-panel-comments|busy|#" + v.domID()
}

// waiting are the task's commits after production, newest first.
func (v *TaskView) waiting() []*release.Standing {
	var out []*release.Standing
	for i := len(v.State.Standings) - 1; i >= 0; i-- {
		if s := &v.State.Standings[i]; slices.Contains(s.Tasks, v.TaskKey) {
			out = append(out, s)
		}
	}
	return out
}

// live are the task's commits that production has, newest first: those of the
// released repo that were on the default branch before the last deploy. While the
// commits after production are not known it names none, for one of them could be
// there.
func (v *TaskView) live() []*deliverymodel.Commit {
	l := v.State.Line
	if v.Record == nil || l == nil || l.Production == "" || l.OffBranch || l.Base != l.Production || l.Problem != "" || l.Total > model.MaxCommits {
		return nil
	}
	var out []*deliverymodel.Commit
	for i := len(v.Record.Commits) - 1; i >= 0; i-- {
		c := &v.Record.Commits[i]
		if c.OnDefault && strings.EqualFold(c.Repo, l.Repo) && c.At.Before(l.ProductionAt) && l.Find(c.SHA) < 0 {
			out = append(out, c)
		}
	}
	return out
}

// asked is a commit of a question; Standing is nil when it is not after
// production any more.
type asked struct {
	SHA string
	*release.Standing
}

// Pending are the commits of the question that one yes approves.
func (v *TaskView) Pending() []string {
	var out []string
	for _, a := range v.asked() {
		if a.Standing != nil && a.Bulk() {
			out = append(out, a.SHA)
		}
	}
	return out
}

// Apart is how many commits of the question need a decision of their own.
func (v *TaskView) Apart() (n int) {
	for _, a := range v.asked() {
		if a.Standing != nil && !a.Approved() && !a.Bulk() && !a.Ready() {
			n++
		}
	}
	return n
}

// Ready is how many commits of the question need no approval.
func (v *TaskView) Ready() (n int) {
	for _, a := range v.asked() {
		if a.Standing != nil && a.Ready() {
			n++
		}
	}
	return n
}

func (v *TaskView) asked() []asked {
	out := make([]asked, 0, len(v.Asked))
	for _, sha := range v.Asked {
		out = append(out, asked{SHA: sha, Standing: v.State.Standing(sha)})
	}
	return out
}

// standChip is the state of a commit in one or two words.
func standChip(s *release.Standing) (text, class string) {
	switch {
	case s.MayShip:
		return "MAY SHIP", "t-s-green"
	case s.Block != nil:
		return reasonChip(s.Block.Reason), chipAmber
	case s.After != nil, s.Green:
		return "WAITS", chipPlain
	}
	return "CHECKS", chipPlain
}

// standDetail says why, "" when the chip says it all.
func standDetail(s *release.Standing) string {
	switch {
	case s.MayShip:
		return ""
	case s.Block != nil:
		return s.Block.Detail
	case s.After != nil:
		return "nothing holds this commit, but the earlier " + s.After.ShortSHA() + " is not cleared to ship"
	case s.Green && s.Unchecked != nil:
		return "its checks passed, but the earlier " + s.Unchecked.ShortSHA() + " has no green checks yet"
	case s.Green:
		return "waits for a later commit that may ship with it"
	}
	return "waits for green checks"
}

// shownCommits is how many commits are in sight; the rest is folded.
const shownCommits = 3

func (v *TaskView) askedFold() (first, rest []asked) {
	all := v.asked()
	n := min(shownCommits, len(all))
	return all[:n], all[n:]
}

// moreCommits is the line of the folded ones: how many of them need the owner.
func moreCommits(rest []*release.Standing) string {
	blocked := 0
	for _, s := range rest {
		if s.Block != nil {
			blocked++
		}
	}
	line := strconv.Itoa(len(rest)) + " more commits"
	if blocked > 0 {
		line += ", " + strconv.Itoa(blocked) + " of them not cleared to ship"
	}
	return line
}

func liveLine(n int) string {
	if n == 1 {
		return "1 commit, "
	}
	return strconv.Itoa(n) + " commits, the newest "
}
