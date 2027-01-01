package views

import (
	"strings"

	"iamhero.dev/internal/task/model"
)

// headsUnread: the page could not read the commits that a verdict on a @ci scenario is about.
func (d *ScenarioPageData) headsUnread() bool { return d.Revs.Heads == model.HeadsUnknown }

// judgedHeads says which commits an accept of a @ci scenario is about, "" when there is
// nothing to say: a task that is done has no open pull request.
func (d *ScenarioPageData) judgedHeads() string {
	switch {
	case d.headsUnread():
		return "The pull requests could not be read: reload the page before you judge."
	case d.Revs.Heads == "" && d.InReview:
		return "No pull request is open, so an ACCEPT covers no commit of a later one."
	case d.Revs.Heads == "":
		return ""
	}
	var commits []string
	for _, h := range strings.Fields(d.Revs.Heads) {
		repo, sha, _ := strings.Cut(h, "@")
		commits = append(commits, sha[:min(8, len(sha))]+" of "+repo)
	}
	return "An ACCEPT covers only commit " + strings.Join(commits, " and ") + ". After a new push, judge again."
}

// headsID names the line with judgedHeads, for the form that it describes.
func (c *ScenarioCard) headsID() string { return "scen-heads-" + c.ID }
