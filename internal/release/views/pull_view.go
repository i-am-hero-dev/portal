package views

import (
	"strconv"
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
)

// Classes of the chips.
const (
	chipAmber = "t-s-amber"
	chipPlain = "t-s-out"
)

// pullChip is the state of an open pull request in one or two words.
func pullChip(p *release.Pull) (text, class string) {
	switch {
	case p.Hold() != nil:
		return "ON HOLD", chipAmber
	case len(p.FailedChecks()) > 0:
		return "CHECKS FAILED", chipAmber
	case p.Reviewed == release.ReviewBack:
		return "SENT BACK", chipAmber
	}
	return "PR OPEN", chipPlain
}

func pullName(p *release.Pull) string {
	_, repo, _ := strings.Cut(p.Repo, "/")
	return repo + " #" + strconv.Itoa(p.Number)
}

// pullRef names the pull request with the owner of its repo: two repos of one
// name have to sound different.
func pullRef(p *release.Pull) string { return p.Repo + " #" + strconv.Itoa(p.Number) }

// pullID is part of an element id. The name of the repo stays as it is, so that
// web.app and web-app are not one element.
func pullID(p *release.Pull) string {
	return strings.ToLower(p.Repo) + "-" + strconv.Itoa(p.Number)
}

// heldBy says who set the hold and when.
func heldBy(h *deliverymodel.PRHold) string {
	by := "by " + h.ByName
	if h.ByName == "" { // a browser session has no name
		by = "on the site"
	}
	return "held " + by + ", " + h.At.UTC().Format("2 Jan 15:04") + " UTC"
}

// pullFacts is what is known of the head, "" when nothing is.
func pullFacts(p *release.Pull) string {
	var out []string
	switch p.Reviewed {
	case release.ReviewOK:
		out = append(out, "review ok")
	case release.ReviewBack:
		out = append(out, "sent back by a review")
	}
	if n := len(p.Checks); n > 0 {
		out = append(out, strconv.Itoa(n-len(p.FailedChecks()))+" of "+strconv.Itoa(n)+" finished checks passed")
	}
	return strings.Join(out, " · ")
}

func clearPullQuestion(p *release.Pull, h *deliverymodel.PRHold) string {
	return "Clear the hold of " + pullRef(p) + "? iamhero may then merge it. The reason was: " + h.Reason
}

// canHold: only what iamhero merges can be held from it, and only in the project of
// the task it merges it for. For a branch of no task the line that says why it waits
// also says that a person merges it; for one of another project see holdElsewhere.
func canHold(p *release.Pull) bool {
	key, agents := p.AgentTask()
	return agents && projectOf(key) == projectOf(p.TaskKey)
}

// holdElsewhere is the task of another project whose page can hold the pull
// request, "" when there is none.
func holdElsewhere(p *release.Pull) string {
	if key, agents := p.AgentTask(); agents && !canHold(p) {
		return key
	}
	return ""
}

func projectOf(key string) string { return key[:max(0, strings.LastIndex(key, "-"))] }
